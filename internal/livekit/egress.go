package livekit

import (
	"context"
	"regexp"
	"time"

	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
)

var unsafeRe = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// EgressRecorder records a room with LiveKit Egress (room composite, audio only).
type EgressRecorder struct {
	URL       string
	APIKey    string
	APISecret string
	RoomName  string
	Config    config.RecordingConfig

	egressID string
	artifact string
}

func (r *EgressRecorder) destination(callID string) (filepath, artifact string, s3 *livekit.S3Upload) {
	id := unsafeRe.ReplaceAllString(callID, "-")
	if id == "" {
		id = "unknown"
	}
	name := "recording_" + time.Now().UTC().Format("20060102_150405") + "_" + id + ".mp4"
	st := r.Config.Storage
	if st.Type == "s3" && st.S3 != nil {
		prefix := st.S3.Prefix
		if prefix != "" && prefix[len(prefix)-1] != '/' {
			prefix += "/"
		}
		key := prefix + name
		up := &livekit.S3Upload{Region: st.S3.Region, Bucket: st.S3.Bucket}
		if st.S3.EndpointURL != nil {
			up.Endpoint = *st.S3.EndpointURL
		}
		return key, "s3://" + st.S3.Bucket + "/" + key, up
	}
	dir := ""
	if st.Local != nil {
		dir = st.Local.Path
	}
	if dir != "" && dir[len(dir)-1] != '/' {
		dir += "/"
	}
	return dir + name, dir + name, nil
}

// Start begins recording.
func (r *EgressRecorder) Start(ctx context.Context, callID string) error {
	fp, artifact, s3 := r.destination(callID)
	out := &livekit.EncodedFileOutput{FileType: livekit.EncodedFileType_MP4, Filepath: fp}
	if s3 != nil {
		out.Output = &livekit.EncodedFileOutput_S3{S3: s3}
	}
	c := lksdk.NewEgressClient(r.URL, r.APIKey, r.APISecret)
	info, err := c.StartRoomCompositeEgress(ctx, &livekit.RoomCompositeEgressRequest{
		RoomName: r.RoomName, AudioOnly: true, FileOutputs: []*livekit.EncodedFileOutput{out},
	})
	if err != nil {
		return err
	}
	r.egressID = info.GetEgressId()
	r.artifact = artifact
	return nil
}

// Stop ends recording and returns the artifact location.
func (r *EgressRecorder) Stop(ctx context.Context) (string, error) {
	if r.egressID == "" {
		return "", nil
	}
	c := lksdk.NewEgressClient(r.URL, r.APIKey, r.APISecret)
	_, err := c.StopEgress(ctx, &livekit.StopEgressRequest{EgressId: r.egressID})
	return r.artifact, err
}
