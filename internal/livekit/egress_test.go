//go:build cgo

package livekit

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/livekit/protocol/livekit"
	"google.golang.org/protobuf/proto"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
)

type twirpCall struct {
	path string
	body []byte
	auth string
}

func fakeTwirp(t *testing.T, respond func(path string) proto.Message) (*httptest.Server, func() []twirpCall) {
	var mu sync.Mutex
	var calls []twirpCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, twirpCall{r.URL.Path, b, r.Header.Get("Authorization")})
		mu.Unlock()
		out, _ := proto.Marshal(respond(r.URL.Path))
		w.Header().Set("Content-Type", "application/protobuf")
		_, _ = w.Write(out)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []twirpCall { mu.Lock(); defer mu.Unlock(); return append([]twirpCall(nil), calls...) }
}

func TestEgressRecorderLocalAndS3(t *testing.T) {
	srv, calls := fakeTwirp(t, func(string) proto.Message { return &livekit.EgressInfo{EgressId: "eg1"} })
	rec := &EgressRecorder{URL: srv.URL, APIKey: "k", APISecret: "secretsecretsecretsecretsecret12", RoomName: "room1",
		Config: config.RecordingConfig{Enabled: true, Storage: config.RecordingStorageConfig{Type: "local", Local: &config.LocalStorageConfig{Path: "./recordings"}}}}
	if err := rec.Start(context.Background(), "call/1"); err != nil {
		t.Fatal(err)
	}
	loc, err := rec.Stop(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(loc, "./recordings/recording_") || !strings.HasSuffix(loc, "_call-1.mp4") {
		t.Errorf("artifact %q", loc)
	}
	cs := calls()
	if len(cs) != 2 || !strings.HasSuffix(cs[0].path, "/StartRoomCompositeEgress") || !strings.HasSuffix(cs[1].path, "/StopEgress") {
		t.Fatalf("calls: %+v", cs)
	}
	var req livekit.RoomCompositeEgressRequest
	_ = proto.Unmarshal(cs[0].body, &req)
	if req.GetRoomName() != "room1" || !req.GetAudioOnly() || len(req.GetFileOutputs()) != 1 {
		t.Errorf("start request: %v", &req)
	}
	if !strings.HasPrefix(cs[0].auth, "Bearer ") {
		t.Errorf("missing auth")
	}

	s3 := &config.S3StorageConfig{Bucket: "bkt", Region: "us-east-1", Prefix: "calls"}
	rec2 := &EgressRecorder{URL: srv.URL, APIKey: "k", APISecret: "secretsecretsecretsecretsecret12", RoomName: "room1",
		Config: config.RecordingConfig{Enabled: true, Storage: config.RecordingStorageConfig{Type: "s3", S3: s3}}}
	if err := rec2.Start(context.Background(), "c2"); err != nil {
		t.Fatal(err)
	}
	loc2, _ := rec2.Stop(context.Background())
	if !strings.HasPrefix(loc2, "s3://bkt/calls/recording_") {
		t.Errorf("s3 artifact %q", loc2)
	}
}

func TestTransferAndHangup(t *testing.T) {
	srv, calls := fakeTwirp(t, func(string) proto.Message { return &livekit.SIPParticipantInfo{} })
	tr := &RoomTransport{URL: srv.URL, APIKey: "k", APISecret: "secretsecretsecretsecretsecret12", RoomName: "room1"}
	tr.identity = "sip_15551230000"
	if err := tr.Transfer(context.Background(), "tel:+15551234569"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Hangup(context.Background()); err != nil {
		t.Fatal(err)
	}
	cs := calls()
	if len(cs) != 2 || !strings.HasSuffix(cs[0].path, "/TransferSIPParticipant") || !strings.HasSuffix(cs[1].path, "/RemoveParticipant") {
		t.Fatalf("calls: %+v", cs)
	}
	var req livekit.TransferSIPParticipantRequest
	_ = proto.Unmarshal(cs[0].body, &req)
	if req.GetTransferTo() != "tel:+15551234569" || req.GetParticipantIdentity() != "sip_15551230000" {
		t.Errorf("transfer request: %v", &req)
	}
}

func TestPhoneFromParticipant(t *testing.T) {
	cases := []struct {
		id    string
		attrs map[string]string
		want  string
	}{
		{"x", map[string]string{"sip.phoneNumber": "+15551230000"}, "+15551230000"},
		{"sip_+15551230001", nil, "+15551230001"},
		{"unknown", nil, ""},
	}
	for _, c := range cases {
		if got := PhoneFromParticipant(c.id, c.attrs); got != c.want {
			t.Errorf("PhoneFromParticipant(%q,%v)=%q want %q", c.id, c.attrs, got, c.want)
		}
	}
}
