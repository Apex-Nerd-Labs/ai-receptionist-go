// Package retention deletes old call artifacts.
package retention

import (
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
)

// SweepDirectory deletes files under dir older than days. days <= 0 keeps all.
func SweepDirectory(dir string, days int, dryRun bool, now time.Time) ([]string, error) {
	var removed []string
	if days <= 0 {
		return removed, nil
	}
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return removed, nil
	}
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if info.ModTime().Before(cutoff) {
			removed = append(removed, p)
			if !dryRun {
				_ = os.Remove(p)
			}
		}
		return nil
	})
	return removed, err
}

// SweepBusiness sweeps messages, recordings and transcripts for a business.
func SweepBusiness(c *config.BusinessConfig, dryRun bool, now time.Time) (map[string][]string, error) {
	out := map[string][]string{}
	for _, ch := range c.Messages.Channels {
		if ch.Type == "file" {
			r, err := SweepDirectory(ch.FilePath, c.Retention.MessagesDays, dryRun, now)
			if err != nil {
				return out, err
			}
			out["messages"] = append(out["messages"], r...)
		}
	}
	if c.Recording != nil && c.Recording.Enabled && c.Recording.Storage.Local != nil {
		r, err := SweepDirectory(c.Recording.Storage.Local.Path, c.Retention.RecordingsDays, dryRun, now)
		if err != nil {
			return out, err
		}
		out["recordings"] = r
	}
	if c.Transcripts != nil && c.Transcripts.Enabled {
		r, err := SweepDirectory(c.Transcripts.Storage.Path, c.Retention.TranscriptsDays, dryRun, now)
		if err != nil {
			return out, err
		}
		out["transcripts"] = r
	}
	if c.Intakes != nil && c.Intakes.Enabled {
		r, err := SweepDirectory(c.Intakes.Submission.FilePath, c.Retention.MessagesDays, dryRun, now)
		if err != nil {
			return out, err
		}
		out["intakes"] = r
	}
	return out, nil
}
