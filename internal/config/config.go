// Package config loads per-business YAML configuration compatible with the
// upstream Python AIReceptionist config schema (receptionist/config.py).
package config

import (
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata"

	"gopkg.in/yaml.v3"
)

// ConfigError is returned for parse, interpolation or validation failures.
type ConfigError struct{ Msg string }

func (e *ConfigError) Error() string { return e.Msg }

func cerr(format string, a ...any) error { return &ConfigError{Msg: fmt.Sprintf(format, a...)} }

type BusinessInfo struct {
	Name     string `yaml:"name"`
	Type     string `yaml:"type"`
	Timezone string `yaml:"timezone"`
}

// Location returns the business time zone.
func (b BusinessInfo) Location() *time.Location {
	loc, err := time.LoadLocation(b.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// VoiceAuth is one of api_key, oauth_static, oauth_codex (deprecated).
type VoiceAuth struct {
	Type     string `yaml:"type"`
	Env      string `yaml:"env"`
	Path     string `yaml:"path"`
	Token    string `yaml:"token"`
	TokenEnv string `yaml:"token_env"`
}

type VoiceIdleConfig struct {
	SilenceHangupEnabled      *bool    `yaml:"silence_hangup_enabled"`
	AwaySeconds               float64  `yaml:"away_seconds"`
	SilenceGraceSeconds       float64  `yaml:"silence_grace_seconds"`
	MaxCallDurationSeconds    *int     `yaml:"max_call_duration_seconds"`
	AbsoluteSilenceSeconds    *int     `yaml:"absolute_silence_seconds"`
	UnproductiveHangupEnabled *bool    `yaml:"unproductive_hangup_enabled"`
	UnproductiveTurnThreshold int      `yaml:"unproductive_turn_threshold"`
	UnproductivePhrases       []string `yaml:"unproductive_phrases"`
}

func (v VoiceIdleConfig) SilenceEnabled() bool {
	return v.SilenceHangupEnabled == nil || *v.SilenceHangupEnabled
}

func (v VoiceIdleConfig) UnproductiveEnabled() bool {
	return v.UnproductiveHangupEnabled == nil || *v.UnproductiveHangupEnabled
}

type VoiceConfig struct {
	VoiceID                 string          `yaml:"voice_id"`
	Model                   string          `yaml:"model"`
	Auth                    *VoiceAuth      `yaml:"auth"`
	Idle                    VoiceIdleConfig `yaml:"idle"`
	ReasoningEffort         *string         `yaml:"reasoning_effort"`
	MaxResponseOutputTokens *int            `yaml:"max_response_output_tokens"`
}

type DayHours struct {
	Open  string `yaml:"open"`
	Close string `yaml:"close"`
}

// WeeklyHours maps weekday name -> hours; nil means closed.
type WeeklyHours struct {
	Monday    *DayHours
	Tuesday   *DayHours
	Wednesday *DayHours
	Thursday  *DayHours
	Friday    *DayHours
	Saturday  *DayHours
	Sunday    *DayHours
}

var dayNames = []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}

// DayNames returns weekday names Monday..Sunday.
func DayNames() []string { return append([]string(nil), dayNames...) }

// For returns the hours for a weekday (time.Weekday), or nil if closed.
func (w WeeklyHours) For(d time.Weekday) *DayHours {
	switch d {
	case time.Monday:
		return w.Monday
	case time.Tuesday:
		return w.Tuesday
	case time.Wednesday:
		return w.Wednesday
	case time.Thursday:
		return w.Thursday
	case time.Friday:
		return w.Friday
	case time.Saturday:
		return w.Saturday
	default:
		return w.Sunday
	}
}

func (w *WeeklyHours) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return cerr("hours must be a mapping")
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key := strings.ToLower(n.Content[i].Value)
		val := n.Content[i+1]
		var dh *DayHours
		if !(val.Kind == yaml.ScalarNode && (val.Tag == "!!null" || strings.EqualFold(val.Value, "closed"))) {
			var d DayHours
			if err := val.Decode(&d); err != nil {
				return cerr("hours.%s: %v", key, err)
			}
			dh = &d
		}
		switch key {
		case "monday":
			w.Monday = dh
		case "tuesday":
			w.Tuesday = dh
		case "wednesday":
			w.Wednesday = dh
		case "thursday":
			w.Thursday = dh
		case "friday":
			w.Friday = dh
		case "saturday":
			w.Saturday = dh
		case "sunday":
			w.Sunday = dh
		default:
			return cerr("hours: unknown day %q", key)
		}
	}
	return nil
}

type RoutingEntry struct {
	Name        string `yaml:"name"`
	Number      string `yaml:"number"`
	Description string `yaml:"description"`
}

type DtmfActionConfig struct {
	Action           string  `yaml:"action"`
	Routing          *string `yaml:"routing"`
	AcknowledgmentEn string  `yaml:"acknowledgment_en"`
	AcknowledgmentEs *string `yaml:"acknowledgment_es"`
}

type DtmfConfig struct {
	Enabled            bool                        `yaml:"enabled"`
	MenuAnnouncementEn *string                     `yaml:"menu_announcement_en"`
	MenuAnnouncementEs *string                     `yaml:"menu_announcement_es"`
	Digits             map[string]DtmfActionConfig `yaml:"digits"`
}

type FAQEntry struct {
	Question string `yaml:"question"`
	Answer   string `yaml:"answer"`
}

type LanguagesConfig struct {
	Primary string   `yaml:"primary"`
	Allowed []string `yaml:"allowed"`
}

// MessageChannel is a file, email or webhook delivery channel.
type MessageChannel struct {
	Type                 string            `yaml:"type"`
	FilePath             string            `yaml:"file_path"`
	To                   []string          `yaml:"to"`
	IncludeTranscript    *bool             `yaml:"include_transcript"`
	IncludeRecordingLink *bool             `yaml:"include_recording_link"`
	URL                  string            `yaml:"url"`
	Headers              map[string]string `yaml:"headers"`
}

type MessagesConfig struct {
	Channels []MessageChannel `yaml:"channels"`
}

type LocalStorageConfig struct {
	Path string `yaml:"path"`
}

type S3StorageConfig struct {
	Bucket      string  `yaml:"bucket"`
	Region      string  `yaml:"region"`
	Prefix      string  `yaml:"prefix"`
	EndpointURL *string `yaml:"endpoint_url"`
}

type RecordingStorageConfig struct {
	Type  string              `yaml:"type"`
	Local *LocalStorageConfig `yaml:"local"`
	S3    *S3StorageConfig    `yaml:"s3"`
}

type ConsentPreambleConfig struct {
	Enabled *bool  `yaml:"enabled"`
	Text    string `yaml:"text"`
}

func (c ConsentPreambleConfig) IsEnabled() bool { return c.Enabled == nil || *c.Enabled }

type RecordingConfig struct {
	Enabled         bool                   `yaml:"enabled"`
	Storage         RecordingStorageConfig `yaml:"storage"`
	ConsentPreamble ConsentPreambleConfig  `yaml:"consent_preamble"`
}

type TranscriptStorageConfig struct {
	Type string `yaml:"type"`
	Path string `yaml:"path"`
}

type TranscriptsConfig struct {
	Enabled bool                    `yaml:"enabled"`
	Storage TranscriptStorageConfig `yaml:"storage"`
	Formats []string                `yaml:"formats"`
}

type SMTPConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	UseTLS   *bool  `yaml:"use_tls"`
}

func (s SMTPConfig) TLSEnabled() bool { return s.UseTLS == nil || *s.UseTLS }

type ResendConfig struct {
	APIKey string `yaml:"api_key"`
}

type EmailSenderConfig struct {
	Type   string        `yaml:"type"`
	SMTP   *SMTPConfig   `yaml:"smtp"`
	Resend *ResendConfig `yaml:"resend"`
}

type EmailTriggers struct {
	OnMessage *bool `yaml:"on_message"`
	OnCallEnd bool  `yaml:"on_call_end"`
	OnBooking bool  `yaml:"on_booking"`
}

func (t EmailTriggers) MessageEnabled() bool { return t.OnMessage == nil || *t.OnMessage }

type EmailSummaryConfig struct {
	Enabled            *bool   `yaml:"enabled"`
	Model              string  `yaml:"model"`
	ReasoningEffort    *string `yaml:"reasoning_effort"`
	APIKeyEnv          string  `yaml:"api_key_env"`
	TimeoutSeconds     float64 `yaml:"timeout_seconds"`
	MaxTranscriptChars int     `yaml:"max_transcript_chars"`
}

func (s EmailSummaryConfig) IsEnabled() bool { return s.Enabled == nil || *s.Enabled }

type EmailConfig struct {
	From     string             `yaml:"from"`
	Sender   EmailSenderConfig  `yaml:"sender"`
	Triggers EmailTriggers      `yaml:"triggers"`
	Summary  EmailSummaryConfig `yaml:"summary"`
}

type RetentionConfig struct {
	RecordingsDays  int `yaml:"recordings_days"`
	TranscriptsDays int `yaml:"transcripts_days"`
	MessagesDays    int `yaml:"messages_days"`
}

type SipConfig struct {
	TransferURITemplate string `yaml:"transfer_uri_template"`
}

// TransferURI renders the transfer URI for a number.
func (s SipConfig) TransferURI(number string) string {
	t := s.TransferURITemplate
	if t == "" {
		t = "tel:{number}"
	}
	return strings.ReplaceAll(t, "{number}", number)
}

type CalendarAuth struct {
	Type               string `yaml:"type"`
	ServiceAccountFile string `yaml:"service_account_file"`
	OAuthTokenFile     string `yaml:"oauth_token_file"`
}

type CalendarConfig struct {
	Enabled                    bool         `yaml:"enabled"`
	CalendarID                 string       `yaml:"calendar_id"`
	Auth                       CalendarAuth `yaml:"auth"`
	AppointmentDurationMinutes int          `yaml:"appointment_duration_minutes"`
	BufferMinutes              int          `yaml:"buffer_minutes"`
	BufferPlacement            string       `yaml:"buffer_placement"`
	BookingWindowDays          int          `yaml:"booking_window_days"`
	EarliestBookingHoursAhead  int          `yaml:"earliest_booking_hours_ahead"`
}

type IntakeQuestion struct {
	Key        string  `yaml:"key"`
	PromptEn   string  `yaml:"prompt_en"`
	PromptEs   *string `yaml:"prompt_es"`
	Required   *bool   `yaml:"required"`
	Validation string  `yaml:"validation"`
	Critical   bool    `yaml:"critical"`
	Input      string  `yaml:"input"`
	DtmfLength *int    `yaml:"dtmf_length"`
}

func (q IntakeQuestion) IsRequired() bool { return q.Required == nil || *q.Required }

type IntakeCaseType struct {
	Key           string           `yaml:"key"`
	DisplayName   string           `yaml:"display_name"`
	DisplayNameEs *string          `yaml:"display_name_es"`
	GoogleFormID  *string          `yaml:"google_form_id"`
	Questions     []IntakeQuestion `yaml:"questions"`
}

type IntakeSubmissionConfig struct {
	FilePath string `yaml:"file_path"`
}

type IntakesConfig struct {
	Enabled    bool                   `yaml:"enabled"`
	PreambleEn string                 `yaml:"preamble_en"`
	PreambleEs *string                `yaml:"preamble_es"`
	Submission IntakeSubmissionConfig `yaml:"submission"`
	CaseTypes  []IntakeCaseType       `yaml:"case_types"`
}

// HasDTMFQuestions reports whether any intake question uses keypad entry.
func (i *IntakesConfig) HasDTMFQuestions() bool {
	if i == nil || !i.Enabled {
		return false
	}
	for _, ct := range i.CaseTypes {
		for _, q := range ct.Questions {
			if q.Input == "dtmf" {
				return true
			}
		}
	}
	return false
}

// CaseType finds a case type by key.
func (i *IntakesConfig) CaseType(key string) *IntakeCaseType {
	if i == nil {
		return nil
	}
	for idx := range i.CaseTypes {
		if i.CaseTypes[idx].Key == key {
			return &i.CaseTypes[idx]
		}
	}
	return nil
}

type AgentConfig struct {
	Mode string `yaml:"mode"`
}

type InfoPacketLink struct {
	Label string `yaml:"label"`
	URL   string `yaml:"url"`
}

type InfoPacket struct {
	Key          string           `yaml:"key"`
	DisplayName  string           `yaml:"display_name"`
	EmailSubject string           `yaml:"email_subject"`
	EmailBody    string           `yaml:"email_body"`
	Links        []InfoPacketLink `yaml:"links"`
}

type InfoPacketsConfig struct {
	Enabled       bool         `yaml:"enabled"`
	DefaultPacket *string      `yaml:"default_packet"`
	Packets       []InfoPacket `yaml:"packets"`
}

// Packet finds a packet by key.
func (p *InfoPacketsConfig) Packet(key string) *InfoPacket {
	if p == nil {
		return nil
	}
	for i := range p.Packets {
		if p.Packets[i].Key == key {
			return &p.Packets[i]
		}
	}
	return nil
}

type ModelCheckConfig struct {
	AlertTo     []string `yaml:"alert_to"`
	WarnDays    int      `yaml:"warn_days"`
	AutoReplace *bool    `yaml:"auto_replace"`
}

func (m ModelCheckConfig) AutoReplaceEnabled() bool { return m.AutoReplace == nil || *m.AutoReplace }

type BusinessConfig struct {
	Business          BusinessInfo       `yaml:"business"`
	Voice             VoiceConfig        `yaml:"voice"`
	LLM               *LLMConfig         `yaml:"llm"`
	Languages         LanguagesConfig    `yaml:"languages"`
	Greeting          string             `yaml:"greeting"`
	Personality       string             `yaml:"personality"`
	Hours             WeeklyHours        `yaml:"hours"`
	AfterHoursMessage string             `yaml:"after_hours_message"`
	Routing           []RoutingEntry     `yaml:"routing"`
	FAQs              []FAQEntry         `yaml:"faqs"`
	Messages          MessagesConfig     `yaml:"messages"`
	Recording         *RecordingConfig   `yaml:"recording"`
	Transcripts       *TranscriptsConfig `yaml:"transcripts"`
	Email             *EmailConfig       `yaml:"email"`
	Calendar          *CalendarConfig    `yaml:"calendar"`
	Intakes           *IntakesConfig     `yaml:"intakes"`
	Sip               SipConfig          `yaml:"sip"`
	Retention         RetentionConfig    `yaml:"retention"`
	Agent             AgentConfig        `yaml:"agent"`
	InfoPackets       *InfoPacketsConfig `yaml:"info_packets"`
	Dtmf              *DtmfConfig        `yaml:"dtmf"`
	ModelCheck        ModelCheckConfig   `yaml:"model_check"`

	// Warnings collected during validation (non-fatal).
	Warnings []string `yaml:"-"`
}

// RoutingByName finds a routing entry case-insensitively by exact name.
func (c *BusinessConfig) RoutingByName(name string) *RoutingEntry {
	for i := range c.Routing {
		if strings.EqualFold(strings.TrimSpace(c.Routing[i].Name), strings.TrimSpace(name)) {
			return &c.Routing[i]
		}
	}
	return nil
}

var envPattern = regexp.MustCompile(`\$\{([A-Z_][A-Z0-9_]*)\}`)

func interpolate(n *yaml.Node, missing *[]string) {
	if n.Kind == yaml.ScalarNode && n.Tag == "!!str" {
		n.Value = envPattern.ReplaceAllStringFunc(n.Value, func(m string) string {
			name := envPattern.FindStringSubmatch(m)[1]
			v, ok := os.LookupEnv(name)
			if !ok {
				*missing = append(*missing, name)
				return ""
			}
			return v
		})
	}
	for _, c := range n.Content {
		interpolate(c, missing)
	}
}

// Load reads and validates a business YAML file.
func Load(path string) (*BusinessConfig, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, cerr("read config %s: %v", path, err)
	}
	return loadBytes(path, b)
}

// LoadFS reads and validates a business YAML file from fsys.
func LoadFS(fsys fs.FS, name string) (*BusinessConfig, error) {
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, cerr("read config %s: %v", name, err)
	}
	return loadBytes(name, b)
}

func loadBytes(name string, b []byte) (*BusinessConfig, error) {
	cfg, err := Parse(b)
	if err != nil {
		return nil, cerr("%s: %v", name, err)
	}
	return cfg, nil
}

// Parse parses and validates business YAML bytes.
func Parse(b []byte) (*BusinessConfig, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, cerr("yaml parse error: %v", err)
	}
	if len(doc.Content) == 0 {
		return nil, cerr("config is empty")
	}
	var missing []string
	interpolate(&doc, &missing)
	if len(missing) > 0 {
		return nil, cerr("environment variable(s) referenced in config are not set: %s", strings.Join(missing, ", "))
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, cerr("config root must be a mapping")
	}
	// Legacy messages.delivery support is not needed; channels is required.
	cfg := BusinessConfig{
		Retention: RetentionConfig{RecordingsDays: 90, TranscriptsDays: 90, MessagesDays: 0},
	}
	if err := root.Decode(&cfg); err != nil {
		return nil, cerr("config decode error: %v", err)
	}
	if cfg.Calendar != nil && !mappingHasKey(root, "calendar", "buffer_minutes") {
		cfg.Calendar.BufferMinutes = 15
	}
	if err := cfg.applyDefaults(); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func mappingHasKey(root *yaml.Node, section, key string) bool {
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != section {
			continue
		}
		m := root.Content[i+1]
		for j := 0; j+1 < len(m.Content); j += 2 {
			if m.Content[j].Value == key {
				return true
			}
		}
	}
	return false
}
