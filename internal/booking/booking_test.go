package booking

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
)

func TestParsePreferred(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, ny) // Monday
	cases := []struct {
		d, t string
		want string
	}{
		{"tomorrow", "2pm", "2026-12-29 14:00"},
		{"today", "3:30 PM", "2026-12-28 15:30"},
		{"Tuesday", "10am", "2026-12-29 10:00"},
		{"next Monday", "9:00", "2027-01-04 09:00"},
		{"April 28", "2 PM", "2027-04-28 14:00"},
		{"2027-01-05", "14:00", "2027-01-05 14:00"},
		{"tomorrow", "afternoon", "2026-12-29 14:00"},
		{"tomorrow", "2", "2026-12-29 14:00"},
	}
	for _, c := range cases {
		got, err := ParsePreferred(c.d, c.t, now, ny)
		if err != nil {
			t.Errorf("%s %s: %v", c.d, c.t, err)
			continue
		}
		if got.Format("2006-01-02 15:04") != c.want {
			t.Errorf("%s %s: got %s want %s", c.d, c.t, got.Format("2006-01-02 15:04"), c.want)
		}
	}
	if _, err := ParsePreferred("whenever", "sometime", now, ny); err == nil {
		t.Error("expected parse error")
	}
}

func TestFindSlotsAndBook(t *testing.T) {
	cfg, err := config.Load(filepath.Join("..", "..", "configs", "businesses", "example-dental.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	ny := cfg.Business.Location()
	cal := config.CalendarConfig{AppointmentDurationMinutes: 30, BufferMinutes: 15, BufferPlacement: "after"}
	now := time.Date(2026, 12, 28, 8, 0, 0, 0, ny)
	pref := time.Date(2026, 12, 29, 14, 0, 0, 0, ny)
	busy := []Interval{{time.Date(2026, 12, 29, 14, 0, 0, 0, ny), time.Date(2026, 12, 29, 14, 30, 0, 0, ny)}}
	slots := FindSlots(cfg.Hours, ny, cal, pref, busy, now.Add(2*time.Hour), now.AddDate(0, 0, 30))
	if len(slots) != 3 {
		t.Fatalf("want 3 slots, got %d", len(slots))
	}
	for _, s := range slots {
		if s.Start.Equal(pref) || (s.Start.After(busy[0].Start.Add(-30*time.Minute)) && s.Start.Before(busy[0].End.Add(15*time.Minute))) {
			t.Errorf("slot %s conflicts with busy/buffer", s.Start)
		}
		if s.Start.Minute()%15 != 0 {
			t.Errorf("slot not on grid: %s", s.Start)
		}
		l := s.Start.In(ny)
		if l.Weekday() == time.Saturday || l.Weekday() == time.Sunday {
			t.Errorf("slot on closed day")
		}
	}
	mc := &MockCalendar{}
	res, err := Book(context.Background(), mc, slots[0], "Jane", "555", "call1", "America/New_York", "", "", now)
	if err != nil || res.EventID == "" {
		t.Fatalf("book: %v", err)
	}
	if _, err := Book(context.Background(), mc, slots[0], "Bob", "555", "call2", "America/New_York", "", "", now); err != ErrSlotTaken {
		t.Fatalf("expected race detection, got %v", err)
	}
}
