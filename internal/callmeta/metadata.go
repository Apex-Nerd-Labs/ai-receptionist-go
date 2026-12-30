// Package callmeta holds per-call metadata, mirroring upstream
// receptionist/transcript/metadata.py.
package callmeta

import (
	"sort"
	"sync"
	"time"
)

// ValidOutcomes are the outcomes a call may record.
var ValidOutcomes = map[string]bool{
	"transferred": true, "message_taken": true, "intake_submitted": true,
	"appointment_booked": true, "agent_ended": true, "hung_up": true,
}

// InfoPacketSendRecord records one packet send attempt.
type InfoPacketSendRecord struct {
	PacketKey         string  `json:"packet_key"`
	PacketDisplayName string  `json:"packet_display_name"`
	Channel           string  `json:"channel"`
	Destination       string  `json:"destination"`
	Status            string  `json:"status"`
	Error             *string `json:"error"`
	SentAt            string  `json:"sent_at"`
}

// DtmfEventRecord records one keypad press.
type DtmfEventRecord struct {
	Digit     string  `json:"digit"`
	Action    *string `json:"action"`
	Target    *string `json:"target"`
	Status    string  `json:"status"`
	Error     *string `json:"error"`
	Timestamp string  `json:"timestamp"`
}

// AppointmentDetails describes a booked appointment.
type AppointmentDetails struct {
	EventID  string `json:"event_id"`
	StartISO string `json:"start_iso"`
	EndISO   string `json:"end_iso"`
	HTMLLink string `json:"html_link"`
}

// CallMetadata is the per-call record written into transcripts and emails.
type CallMetadata struct {
	mu sync.Mutex

	CallID             string                 `json:"call_id"`
	BusinessName       string                 `json:"business_name"`
	CallerPhone        *string                `json:"caller_phone"`
	StartTS            string                 `json:"start_ts"`
	EndTS              *string                `json:"end_ts"`
	DurationSeconds    *float64               `json:"duration_seconds"`
	Outcomes           []string               `json:"outcomes"`
	TransferTarget     *string                `json:"transfer_target"`
	MessageTaken       bool                   `json:"message_taken"`
	AppointmentBooked  bool                   `json:"appointment_booked"`
	AppointmentDetails *AppointmentDetails    `json:"appointment_details"`
	FAQsAnswered       []string               `json:"faqs_answered"`
	LanguagesDetected  []string               `json:"languages_detected"`
	RecordingFailed    bool                   `json:"recording_failed"`
	RecordingArtifact  *string                `json:"recording_artifact"`
	AgentEndReason     *string                `json:"agent_end_reason"`
	InfoPacketSends    []InfoPacketSendRecord `json:"info_packet_sends"`
	DtmfEvents         []DtmfEventRecord      `json:"dtmf_events"`

	start time.Time
}

// New creates metadata for a call.
func New(callID, business string, callerPhone string, now time.Time) *CallMetadata {
	m := &CallMetadata{
		CallID: callID, BusinessName: business,
		StartTS:  now.UTC().Format(time.RFC3339Nano),
		Outcomes: []string{}, FAQsAnswered: []string{}, LanguagesDetected: []string{},
		InfoPacketSends: []InfoPacketSendRecord{}, DtmfEvents: []DtmfEventRecord{},
		start: now,
	}
	if callerPhone != "" {
		p := callerPhone
		m.CallerPhone = &p
	}
	return m
}

// SetCallerPhone sets the phone if not already known.
func (m *CallMetadata) SetCallerPhone(p string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.CallerPhone == nil && p != "" {
		m.CallerPhone = &p
	}
}

// Phone returns the caller phone or "".
func (m *CallMetadata) Phone() string {
	if m.CallerPhone == nil {
		return ""
	}
	return *m.CallerPhone
}

// AddOutcome records an outcome once.
func (m *CallMetadata) AddOutcome(o string) {
	if !ValidOutcomes[o] {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.Outcomes {
		if x == o {
			return
		}
	}
	m.Outcomes = append(m.Outcomes, o)
	sort.Strings(m.Outcomes)
}

// HasOutcome reports whether an outcome was recorded.
func (m *CallMetadata) HasOutcome(o string) bool {
	for _, x := range m.Outcomes {
		if x == o {
			return true
		}
	}
	return false
}

// AddFAQ records an answered FAQ.
func (m *CallMetadata) AddFAQ(q string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.FAQsAnswered = append(m.FAQsAnswered, q)
}

// AddLanguage records a detected language.
func (m *CallMetadata) AddLanguage(l string) {
	if l == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.LanguagesDetected {
		if x == l {
			return
		}
	}
	m.LanguagesDetected = append(m.LanguagesDetected, l)
	sort.Strings(m.LanguagesDetected)
}

// Finalize marks the call ended.
func (m *CallMetadata) Finalize(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.EndTS != nil {
		return
	}
	e := now.UTC().Format(time.RFC3339Nano)
	m.EndTS = &e
	d := now.Sub(m.start).Seconds()
	m.DurationSeconds = &d
	if len(m.Outcomes) == 0 {
		m.Outcomes = []string{"hung_up"}
	}
}
