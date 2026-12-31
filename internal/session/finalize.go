package session

import (
	"context"
	"os"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/email"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/emailtpl"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/messaging"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/transcript"
)

// finalize runs end-of-call work exactly once; other callers wait for it.
func (c *Call) finalize() {
	c.finalOnce.Do(func() {
		defer close(c.finalDone)
		c.mu.Lock()
		for _, t := range []*time.Timer{c.silenceTimer, c.absoluteTimer, c.maxTimer, c.awayTimer} {
			if t != nil {
				t.Stop()
			}
		}
		c.mu.Unlock()
		c.finalizeOnce()
	})
	<-c.finalDone
}

func (c *Call) emailChannels() []configEmailChannel {
	var out []configEmailChannel
	for _, ch := range c.cfg.Messages.Channels {
		if ch.Type == "email" {
			inc := ch.IncludeTranscript == nil || *ch.IncludeTranscript
			rec := ch.IncludeRecordingLink == nil || *ch.IncludeRecordingLink
			out = append(out, configEmailChannel{To: ch.To, IncludeTranscript: inc, IncludeRecording: rec})
		}
	}
	return out
}

type configEmailChannel struct {
	To                []string
	IncludeTranscript bool
	IncludeRecording  bool
}

func (c *Call) finalizeOnce() {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c.meta.Finalize(c.d.Now())

	recordingURL := ""
	if c.recordingEnabled() {
		loc, err := c.d.Recorder.Stop(ctx)
		if err != nil {
			c.log.Error("recording stop failed", "err", err)
			c.meta.RecordingFailed = true
		} else if loc != "" {
			recordingURL = loc
			c.meta.RecordingArtifact = strp(loc)
		}
	}

	segs := c.capture.Segments()
	wr := transcript.Write(c.cfg.Transcripts, c.meta, segs)
	dctx := messaging.Context{CallID: c.id, BusinessName: c.cfg.Business.Name, RecordingURL: recordingURL}
	if wr.JSONPath != "" {
		dctx.TranscriptJSONPath = wr.JSONPath
	}
	if wr.MarkdownPath != "" {
		dctx.TranscriptMarkdownPath = wr.MarkdownPath
	}
	transcriptText := transcript.PlainText(segs)
	attached := wr.MarkdownPath != "" || wr.JSONPath != ""
	var attachments []email.Attachment
	if attached {
		p := wr.MarkdownPath
		if p == "" {
			p = wr.JSONPath
		}
		if b, err := os.ReadFile(p); err == nil {
			attachments = append(attachments, email.Attachment{Filename: emailtpl.TranscriptFilename(c.id), Content: b, ContentType: "text/plain; charset=utf-8"})
		}
	}

	if c.d.Dispatcher != nil {
		c.d.Dispatcher.Wait()
	}
	if c.cfg.Email == nil || c.d.Sender == nil {
		return
	}
	channels := c.emailChannels()
	if len(channels) == 0 {
		return
	}
	c.mu.Lock()
	msgs := append([]messaging.Message(nil), c.messages...)
	intake := c.intake
	bookingCaller := c.bookingCaller
	c.mu.Unlock()

	send := func(to []string, subject, text, html string, atts []email.Attachment) {
		err := messaging.Retry(ctx, messaging.DefaultRetry, func() error {
			return c.d.Sender.Send(ctx, email.Message{From: c.cfg.Email.From, To: to, Subject: subject, Text: text, HTML: html, Attachments: atts})
		})
		if err != nil {
			c.log.Error("call-end email failed", "err", err)
			_ = messaging.RecordFailure(messaging.FailuresDir(c.cfg.Messages.Channels, c.cfg.Business.Name), "email", messaging.Message{BusinessName: c.cfg.Business.Name}, dctx,
				[]messaging.Attempt{{Attempt: 1, ErrorType: "error", ErrorDetail: err.Error(), At: time.Now().UTC().Format(time.RFC3339Nano)}})
		}
	}

	tr := c.cfg.Email.Triggers
	if tr.OnCallEnd {
		summary := ""
		if c.cfg.Email.Summary.IsEnabled() && c.d.Summarizer != nil && len(segs) > 0 {
			summary = c.d.Summarizer.Summarize(ctx, transcriptText, "Business: "+c.cfg.Business.Name)
		}
		caseDisplay := ""
		if intake != nil {
			if ct := c.cfg.Intakes.CaseType(intake.CaseType); ct != nil {
				caseDisplay = ct.DisplayName
			}
		}
		for _, ch := range channels {
			subject, text, html := emailtpl.BuildCallEndEmail(emailtpl.CallEndInput{
				Metadata: c.meta, Context: dctx, CapturedMessages: msgs, Intake: intake, CaseTypeDisplay: caseDisplay,
				AISummary: summary, IncludeTranscript: ch.IncludeTranscript, IncludeRecordingLink: ch.IncludeRecording,
				TranscriptAttached: attached && ch.IncludeTranscript,
			})
			var atts []email.Attachment
			if ch.IncludeTranscript {
				atts = attachments
			}
			send(ch.To, subject, text, html, atts)
		}
		return
	}
	// Legacy mode: separate emails.
	if tr.MessageEnabled() {
		for _, m := range msgs {
			for _, ch := range channels {
				subject, text, html := emailtpl.BuildMessageEmail(m, dctx, ch.IncludeTranscript, ch.IncludeRecording, attached)
				var atts []email.Attachment
				if ch.IncludeTranscript {
					atts = attachments
				}
				send(ch.To, subject, text, html, atts)
			}
		}
	}
	if tr.OnBooking && c.meta.AppointmentBooked {
		subject, text, html := emailtpl.BuildBookingEmail(c.meta, bookingCaller)
		for _, ch := range channels {
			send(ch.To, subject, text, html, nil)
		}
	}
	if intake != nil {
		caseDisplay := ""
		if ct := c.cfg.Intakes.CaseType(intake.CaseType); ct != nil {
			caseDisplay = ct.DisplayName
		}
		subject, text, html := emailtpl.BuildIntakeEmail(intake, caseDisplay)
		for _, ch := range channels {
			send(ch.To, subject, text, html, nil)
		}
	}
}
