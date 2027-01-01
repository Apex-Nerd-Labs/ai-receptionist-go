package config

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var hhmm = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

func oneOf(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

func (c *BusinessConfig) applyDefaults() error {
	if c.Voice.VoiceID == "" {
		c.Voice.VoiceID = "marin"
	}
	if c.Voice.Model == "" {
		c.Voice.Model = "gpt-realtime-2.1"
	}
	idle := &c.Voice.Idle
	if idle.AwaySeconds == 0 {
		idle.AwaySeconds = 15
	}
	// silence_grace_seconds default 30; zero is valid only if explicitly set,
	// which we cannot distinguish, so treat missing as default 30.
	if idle.SilenceGraceSeconds == 0 {
		idle.SilenceGraceSeconds = 30
	}
	if idle.UnproductiveTurnThreshold == 0 {
		idle.UnproductiveTurnThreshold = 5
	}
	if idle.UnproductivePhrases == nil {
		idle.UnproductivePhrases = []string{
			"i'm here to help", "i'm here to assist", "could you rephrase", "could you clarify",
			"i didn't quite catch", "i don't have specific information", "i'm not able to help with that",
			"i'm not sure i understand", "if you have a specific question",
		}
	}
	if c.Languages.Primary == "" {
		c.Languages.Primary = "en"
	}
	if len(c.Languages.Allowed) == 0 {
		c.Languages.Allowed = []string{"en"}
	}
	for i := range c.Messages.Channels {
		ch := &c.Messages.Channels[i]
		if ch.Type == "email" {
			if ch.IncludeTranscript == nil {
				t := true
				ch.IncludeTranscript = &t
			}
			if ch.IncludeRecordingLink == nil {
				t := true
				ch.IncludeRecordingLink = &t
			}
		}
	}
	if c.Recording != nil && c.Recording.ConsentPreamble.Text == "" {
		c.Recording.ConsentPreamble.Text = "This call may be recorded for quality purposes."
	}
	if c.Transcripts != nil && len(c.Transcripts.Formats) == 0 {
		c.Transcripts.Formats = []string{"json", "markdown"}
	}
	if c.Email != nil {
		if c.Email.Sender.SMTP != nil && c.Email.Sender.SMTP.Port == 0 {
			c.Email.Sender.SMTP.Port = 587
		}
		s := &c.Email.Summary
		if s.Model == "" {
			s.Model = "gpt-6-luna"
		}
		if s.ReasoningEffort == nil {
			m := "medium"
			s.ReasoningEffort = &m
		}
		if s.APIKeyEnv == "" {
			s.APIKeyEnv = "OPENAI_API_KEY"
		}
		if s.TimeoutSeconds == 0 {
			s.TimeoutSeconds = 20
		}
		if s.MaxTranscriptChars == 0 {
			s.MaxTranscriptChars = 24000
		}
	}
	if c.Sip.TransferURITemplate == "" {
		c.Sip.TransferURITemplate = "tel:{number}"
	}
	if c.Calendar != nil {
		cal := c.Calendar
		if cal.CalendarID == "" {
			cal.CalendarID = "primary"
		}
		if cal.AppointmentDurationMinutes == 0 {
			cal.AppointmentDurationMinutes = 30
		}
		if cal.BufferPlacement == "" {
			cal.BufferPlacement = "after"
		}
		if cal.BookingWindowDays == 0 {
			cal.BookingWindowDays = 30
		}
		if cal.EarliestBookingHoursAhead == 0 {
			cal.EarliestBookingHoursAhead = 2
		}
	}
	if c.Intakes != nil {
		for i := range c.Intakes.CaseTypes {
			for j := range c.Intakes.CaseTypes[i].Questions {
				q := &c.Intakes.CaseTypes[i].Questions[j]
				if q.Validation == "" {
					q.Validation = "text"
				}
				if q.Input == "" {
					q.Input = "voice"
				}
			}
		}
	}
	if c.Agent.Mode == "" {
		c.Agent.Mode = "receptionist"
	}
	if c.ModelCheck.WarnDays == 0 {
		c.ModelCheck.WarnDays = 90
	}
	return nil
}

// Validate checks the config and returns a *ConfigError on failure.
func (c *BusinessConfig) Validate() error {
	if c.Business.Name == "" || c.Business.Type == "" || c.Business.Timezone == "" {
		return cerr("business.name, business.type and business.timezone are required")
	}
	if _, err := time.LoadLocation(c.Business.Timezone); err != nil {
		return cerr("Invalid IANA timezone: %q", c.Business.Timezone)
	}
	if c.Greeting == "" {
		return cerr("greeting is required")
	}
	if c.Personality == "" {
		return cerr("personality is required")
	}
	if strings.TrimSpace(c.AfterHoursMessage) == "" {
		return cerr("after_hours_message is required")
	}
	for _, d := range dayNames {
		var dh *DayHours
		switch d {
		case "monday":
			dh = c.Hours.Monday
		case "tuesday":
			dh = c.Hours.Tuesday
		case "wednesday":
			dh = c.Hours.Wednesday
		case "thursday":
			dh = c.Hours.Thursday
		case "friday":
			dh = c.Hours.Friday
		case "saturday":
			dh = c.Hours.Saturday
		case "sunday":
			dh = c.Hours.Sunday
		}
		if dh != nil {
			if !hhmm.MatchString(dh.Open) || !hhmm.MatchString(dh.Close) {
				return cerr("hours.%s: Time must be in HH:MM 24-hour format, got %q-%q", d, dh.Open, dh.Close)
			}
		}
	}
	if v := c.Voice.ReasoningEffort; v != nil && !oneOf(*v, "minimal", "low", "medium", "high") {
		return cerr("voice.reasoning_effort must be one of [high low medium minimal], got %q", *v)
	}
	if v := c.Voice.MaxResponseOutputTokens; v != nil && *v <= 0 {
		return cerr("voice.max_response_output_tokens must be a positive integer")
	}
	if c.Voice.Idle.AwaySeconds <= 0 || c.Voice.Idle.SilenceGraceSeconds < 0 || c.Voice.Idle.UnproductiveTurnThreshold <= 0 {
		return cerr("voice.idle values out of range")
	}
	if a := c.Voice.Auth; a != nil {
		switch a.Type {
		case "api_key":
		case "oauth_codex":
			c.Warnings = append(c.Warnings, "voice.auth.type oauth_codex is deprecated and no longer authenticates the GA Realtime API; use api_key")
		case "oauth_static":
			if (a.Token == "") == (a.TokenEnv == "") {
				return cerr("oauth_static auth requires exactly one of token or token_env")
			}
		default:
			return cerr("voice.auth.type must be api_key, oauth_static or oauth_codex, got %q", a.Type)
		}
	}
	found := false
	for _, l := range c.Languages.Allowed {
		if strings.EqualFold(l, c.Languages.Primary) {
			found = true
		}
	}
	if !found {
		return cerr("languages.primary %q must be in languages.allowed", c.Languages.Primary)
	}
	if !oneOf(c.Agent.Mode, "receptionist", "intake_only") {
		return cerr("agent.mode must be receptionist or intake_only")
	}
	for i, r := range c.Routing {
		if r.Name == "" || r.Number == "" {
			return cerr("routing[%d]: name and number are required", i)
		}
	}
	if len(c.Messages.Channels) == 0 {
		return cerr("messages.channels must contain at least one channel")
	}
	for i, ch := range c.Messages.Channels {
		switch ch.Type {
		case "file":
			if ch.FilePath == "" {
				return cerr("messages.channels[%d]: file_path required for file channel", i)
			}
		case "email":
			if len(ch.To) == 0 {
				return cerr("messages.channels[%d]: to required for email channel", i)
			}
		case "webhook":
			u, err := url.Parse(ch.URL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
				return cerr("messages.channels[%d]: Webhook URL scheme must be http or https", i)
			}
			if u.Hostname() == "" {
				return cerr("messages.channels[%d]: Webhook URL has no host", i)
			}
			if ip := net.ParseIP(u.Hostname()); ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
				c.Warnings = append(c.Warnings, fmt.Sprintf("messages.channels[%d]: webhook host %s is a private/loopback address", i, u.Hostname()))
			}
		default:
			return cerr("messages.channels[%d]: unknown channel type %q", i, ch.Type)
		}
	}
	if r := c.Recording; r != nil {
		switch r.Storage.Type {
		case "local":
			if r.Storage.Local == nil || r.Storage.Local.Path == "" {
				return cerr("recording.storage.local required when type is 'local'")
			}
		case "s3":
			if r.Storage.S3 == nil || r.Storage.S3.Bucket == "" {
				return cerr("recording.storage.s3 required when type is 's3'")
			}
		default:
			return cerr("recording.storage.type must be local or s3")
		}
	}
	if t := c.Transcripts; t != nil {
		if t.Storage.Type != "" && t.Storage.Type != "local" {
			return cerr("transcripts.storage.type must be local")
		}
		if t.Enabled && t.Storage.Path == "" {
			return cerr("transcripts.storage.path is required")
		}
		for _, f := range t.Formats {
			if !oneOf(f, "json", "markdown") {
				return cerr("transcripts.formats entries must be json or markdown")
			}
		}
	}
	if e := c.Email; e != nil {
		if e.From == "" {
			return cerr("email.from is required")
		}
		switch e.Sender.Type {
		case "smtp":
			if e.Sender.SMTP == nil || e.Sender.SMTP.Host == "" {
				return cerr("email.sender.smtp required when type is 'smtp'")
			}
		case "resend":
			if e.Sender.Resend == nil || e.Sender.Resend.APIKey == "" {
				return cerr("email.sender.resend required when type is 'resend'")
			}
		default:
			return cerr("email.sender.type must be smtp or resend")
		}
	}
	if cal := c.Calendar; cal != nil {
		switch cal.Auth.Type {
		case "service_account":
			if cal.Auth.ServiceAccountFile == "" {
				return cerr("calendar.auth.service_account_file is required")
			}
		case "oauth":
			if cal.Auth.OAuthTokenFile == "" {
				return cerr("calendar.auth.oauth_token_file is required")
			}
		default:
			return cerr("calendar.auth.type must be service_account or oauth")
		}
		if !oneOf(cal.BufferPlacement, "before", "after", "both") {
			return cerr("calendar.buffer_placement must be before, after or both")
		}
		if cal.AppointmentDurationMinutes <= 0 || cal.BufferMinutes < 0 || cal.BookingWindowDays <= 0 || cal.BookingWindowDays > 90 || cal.EarliestBookingHoursAhead < 0 {
			return cerr("calendar numeric values out of range")
		}
	}
	if in := c.Intakes; in != nil {
		if in.Enabled && in.Submission.FilePath == "" {
			return cerr("intakes.submission.file_path is required")
		}
		seenCT := map[string]bool{}
		for _, ct := range in.CaseTypes {
			if ct.Key == "" || ct.DisplayName == "" {
				return cerr("intake case types need key and display_name")
			}
			if seenCT[ct.Key] {
				return cerr("duplicate intake case type key %q", ct.Key)
			}
			seenCT[ct.Key] = true
			seenQ := map[string]bool{}
			for _, q := range ct.Questions {
				if q.Key == "" || q.PromptEn == "" {
					return cerr("intake questions need key and prompt_en")
				}
				if seenQ[q.Key] {
					return cerr("duplicate intake question key %q in case type %q", q.Key, ct.Key)
				}
				seenQ[q.Key] = true
				if !oneOf(q.Validation, "text", "phone", "email", "date", "yes_no") {
					return cerr("intake question validation must be text, phone, email, date or yes_no")
				}
				if !oneOf(q.Input, "voice", "dtmf") {
					return cerr("intake question input must be voice or dtmf")
				}
				if q.DtmfLength != nil {
					if q.Input != "dtmf" {
						return cerr("intake question dtmf_length requires input: dtmf")
					}
					if *q.DtmfLength <= 0 {
						return cerr("intake question dtmf_length must be a positive integer")
					}
				}
			}
		}
	}
	if p := c.InfoPackets; p != nil {
		seen := map[string]bool{}
		for _, pk := range p.Packets {
			if seen[pk.Key] {
				return cerr("duplicate info packet key")
			}
			seen[pk.Key] = true
		}
		if p.Enabled && len(p.Packets) == 0 {
			return cerr("info_packets.enabled requires at least one packet")
		}
		if p.DefaultPacket != nil && !seen[*p.DefaultPacket] {
			return cerr("info_packets.default_packet %q is not a configured packet", *p.DefaultPacket)
		}
		if p.Enabled && c.Email == nil {
			return cerr("info_packets.enabled requires top-level email config")
		}
	}
	if d := c.Dtmf; d != nil {
		for digit, a := range d.Digits {
			if len(digit) != 1 || !strings.ContainsAny(digit, "0123456789*#") {
				return cerr("dtmf.digits key %q must be a single keypad digit", digit)
			}
			if !oneOf(a.Action, "transfer", "take_message", "end_call", "repeat_menu") {
				return cerr("dtmf.digits[%s].action invalid: %q", digit, a.Action)
			}
			if a.Action == "transfer" {
				if a.Routing == nil || c.RoutingByName(*a.Routing) == nil {
					return cerr("dtmf.digits[%s]: transfer routing target missing or unknown", digit)
				}
			}
			if a.Action == "repeat_menu" && (d.MenuAnnouncementEn == nil || *d.MenuAnnouncementEn == "") {
				return cerr("dtmf repeat_menu requires menu_announcement_en")
			}
		}
	}
	if len(c.ModelCheck.AlertTo) > 0 && c.Email == nil {
		return cerr("model_check.alert_to requires top-level email config")
	}
	needsEmail := false
	for _, ch := range c.Messages.Channels {
		if ch.Type == "email" {
			needsEmail = true
		}
	}
	if c.Email != nil && (c.Email.Triggers.OnCallEnd || c.Email.Triggers.OnBooking) {
		needsEmail = true
	}
	if needsEmail && c.Email == nil {
		return cerr("email channel or on_call_end/on_booking trigger is configured but no top-level email section is present")
	}
	if c.Email != nil && c.Email.Triggers.OnBooking && (c.Calendar == nil || !c.Calendar.Enabled) {
		return cerr("email.triggers.on_booking is true but calendar is not enabled. Enable calendar or disable the on_booking trigger.")
	}
	if err := c.validateLLM(); err != nil {
		return err
	}
	if !strings.Contains(c.Sip.TransferURITemplate, "{number}") {
		return cerr("sip.transfer_uri_template must contain {number}")
	}
	return nil
}
