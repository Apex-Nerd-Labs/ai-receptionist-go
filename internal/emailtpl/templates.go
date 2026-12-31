package emailtpl

import (
	"fmt"
	"html"
	"regexp"
	"sort"
	"strings"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/callmeta"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/intakes"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/messaging"
)

var outcomeLabels = map[string]string{
	"transferred": "Transferred", "message_taken": "Message taken", "hung_up": "Hung up",
	"agent_ended": "Agent ended", "intake_submitted": "Intake submitted", "appointment_booked": "Appointment booked",
}

var wsRe = regexp.MustCompile(`\s+`)

func subjectSafe(v string) string {
	v = strings.NewReplacer("\r", " ", "\n", " ", "\x00", " ").Replace(v)
	return strings.TrimSpace(wsRe.ReplaceAllString(v, " "))
}

var nonDigits = regexp.MustCompile(`\D+`)

// PrettyPhone formats NANP numbers as +1 (XXX) XXX-XXXX.
func PrettyPhone(v string) string {
	if v == "" {
		return "Unknown"
	}
	d := nonDigits.ReplaceAllString(v, "")
	if len(d) == 11 && strings.HasPrefix(d, "1") {
		d = d[1:]
	}
	if len(d) == 10 {
		return fmt.Sprintf("+1 (%s) %s-%s", d[0:3], d[3:6], d[6:])
	}
	return v
}

func samePhone(a, b string) bool {
	da, db := nonDigits.ReplaceAllString(a, ""), nonDigits.ReplaceAllString(b, "")
	if da == "" || db == "" {
		return false
	}
	if len(da) > 10 {
		da = da[len(da)-10:]
	}
	if len(db) > 10 {
		db = db[len(db)-10:]
	}
	return da == db
}

var unsafeName = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// TranscriptFilename is the attachment name for a call transcript.
func TranscriptFilename(callID string) string {
	if callID == "" {
		callID = "unknown"
	}
	return "transcript_" + unsafeName.ReplaceAllString(callID, "-") + ".txt"
}

func outcomesDisplay(outcomes []string, transferTarget string) string {
	if len(outcomes) == 0 {
		return "Unknown"
	}
	sorted := append([]string(nil), outcomes...)
	sort.Strings(sorted)
	var labels []string
	for _, o := range sorted {
		if o == "transferred" && transferTarget != "" {
			labels = append(labels, "Transferred to "+transferTarget)
		} else if l, ok := outcomeLabels[o]; ok {
			labels = append(labels, l)
		} else {
			labels = append(labels, o)
		}
	}
	return strings.Join(labels, " + ")
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func e(s string) string { return html.EscapeString(s) }

func callerDisplayName(sub *intakes.Submission, msgs []messaging.Message) string {
	if sub != nil && strings.TrimSpace(sub.CallerName) != "" {
		return strings.TrimSpace(sub.CallerName)
	}
	for _, m := range msgs {
		if strings.TrimSpace(m.CallerName) != "" {
			return strings.TrimSpace(m.CallerName)
		}
	}
	return ""
}

func distinctCallback(md *callmeta.CallMetadata, sub *intakes.Submission, msgs []messaging.Message) string {
	var c []string
	if sub != nil {
		c = append(c, sub.CallbackNumber)
	}
	for _, m := range msgs {
		c = append(c, m.CallbackNumber)
	}
	for _, cand := range c {
		cand = strings.TrimSpace(cand)
		if cand != "" && !samePhone(cand, md.Phone()) {
			return cand
		}
	}
	return ""
}

func intakeMarker(sub *intakes.Submission) string {
	if sub.Status == "final" {
		return ""
	}
	return " [PARTIAL]"
}

func contextLabel(md *callmeta.CallMetadata, sub *intakes.Submission, caseDisplay string, msgs []messaging.Message) string {
	if sub != nil {
		label := caseDisplay
		if label == "" {
			label = sub.CaseType
		}
		return "Intake" + intakeMarker(sub) + ": " + label
	}
	if len(msgs) > 0 {
		return "Message taken"
	}
	return outcomesDisplay(md.Outcomes, deref(md.TransferTarget))
}

func formatDuration(d *float64) string {
	if d == nil {
		return "unknown"
	}
	s := int(*d + 0.5)
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

func intakeAnswersText(sub *intakes.Submission) string {
	if len(sub.Answers) == 0 {
		return "  (no answers captured)"
	}
	var out []string
	for _, a := range sub.Answers {
		spoken := strings.TrimSpace(a.SpokenText)
		if spoken == "" {
			spoken = "(no answer)"
		}
		sum := strings.TrimSpace(a.EnglishSummary)
		if sum != "" && sum != spoken {
			out = append(out, fmt.Sprintf("  %s\n    Answer (%s): %s\n    English: %s", a.Prompt, a.Language, spoken, sum))
		} else {
			out = append(out, fmt.Sprintf("  %s\n    Answer: %s", a.Prompt, spoken))
		}
	}
	return strings.Join(out, "\n\n")
}

const cell = "style='padding:4px;border:1px solid #ccc'"

func intakeAnswersHTML(sub *intakes.Submission) string {
	var rows []string
	for _, a := range sub.Answers {
		spoken := a.SpokenText
		if spoken == "" {
			spoken = "(no answer)"
		}
		sum := ""
		if a.EnglishSummary != "" && a.EnglishSummary != spoken {
			sum = a.EnglishSummary
		}
		rows = append(rows, fmt.Sprintf("<tr><td %s>%s</td><td %s>%s</td><td %s>%s</td></tr>", cell, e(a.Prompt), cell, e(spoken), cell, e(sum)))
	}
	if len(rows) == 0 {
		rows = append(rows, "<tr><td colspan='3' "+cell+">(no answers captured)</td></tr>")
	}
	return "<table cellpadding='0' style='border-collapse:collapse'><thead><tr>" +
		"<th " + cell + ">Question</th><th " + cell + ">Caller answer</th><th " + cell + ">English summary</th>" +
		"</tr></thead><tbody>" + strings.Join(rows, "\n") + "</tbody></table>"
}

func transcriptNote(text *strings.Builder, htmlB *strings.Builder, c messaging.Context, attached bool) {
	if c.TranscriptMarkdownPath == "" && c.TranscriptJSONPath == "" {
		return
	}
	path := c.TranscriptMarkdownPath
	if path == "" {
		path = c.TranscriptJSONPath
	}
	if attached {
		fmt.Fprintf(text, "\nTranscript attached: %s\nTranscript path: %s\n", TranscriptFilename(c.CallID), path)
		fmt.Fprintf(htmlB, "<p><strong>Transcript attached:</strong> %s<br><small>Path: %s</small></p>", e(TranscriptFilename(c.CallID)), e(path))
	} else {
		fmt.Fprintf(text, "\nTranscript unavailable — see path: %s\n", path)
		fmt.Fprintf(htmlB, "<p><strong>Transcript unavailable</strong> — see path: %s</p>", e(path))
	}
}

// BuildMessageEmail builds the per-message email.
func BuildMessageEmail(m messaging.Message, c messaging.Context, includeTranscript, includeRecording, attached bool) (string, string, string) {
	subject := fmt.Sprintf("New message from %s — %s", subjectSafe(m.CallerName), subjectSafe(m.BusinessName))
	text := fmt.Sprintf("A caller left a message for %s.\n\nCaller: %s\nCallback: %s\nReceived: %s\n\nMessage:\n%s\n",
		m.BusinessName, m.CallerName, m.CallbackNumber, m.Timestamp, m.Message)
	h := fmt.Sprintf("<p>A caller left a message for <strong>%s</strong>.</p><table cellpadding='4'>"+
		"<tr><td><strong>Caller</strong></td><td>%s</td></tr><tr><td><strong>Callback</strong></td><td>%s</td></tr>"+
		"<tr><td><strong>Received</strong></td><td>%s</td></tr></table><h3>Message</h3><blockquote>%s</blockquote>",
		e(m.BusinessName), e(m.CallerName), e(m.CallbackNumber), e(m.Timestamp), e(m.Message))
	if includeRecording && c.RecordingURL != "" {
		text += "\nRecording: " + c.RecordingURL + "\n"
		h += fmt.Sprintf("<p><strong>Recording:</strong> <a href='%s'>%s</a></p>", e(c.RecordingURL), e(c.RecordingURL))
	}
	var tb, hb strings.Builder
	tb.WriteString(text)
	hb.WriteString(h)
	if includeTranscript {
		transcriptNote(&tb, &hb, c, attached)
	}
	return subject, tb.String(), hb.String()
}

// BuildInfoPacketEmail builds a caller-facing packet email from config only.
func BuildInfoPacketEmail(p config.InfoPacket, business, callID string) (string, string, string) {
	subject := subjectSafe(p.EmailSubject)
	text := p.EmailBody + "\n"
	h := "<p>" + strings.ReplaceAll(e(p.EmailBody), "\n", "<br>") + "</p>"
	if len(p.Links) > 0 {
		text += "\nLinks:\n"
		h += "<h3>Links</h3><ul>"
		for _, l := range p.Links {
			text += "- " + l.Label + ": " + l.URL + "\n"
			h += fmt.Sprintf("<li><a href='%s'>%s</a></li>", e(l.URL), e(l.Label))
		}
		h += "</ul>"
	}
	text += "\nCall ID: " + callID + "\n"
	h += fmt.Sprintf("<p><small>%s call ID: %s</small></p>", e(business), e(callID))
	return subject, text, h
}

// CallEndInput is the data for the consolidated call-end email.
type CallEndInput struct {
	Metadata             *callmeta.CallMetadata
	Context              messaging.Context
	CapturedMessages     []messaging.Message
	Intake               *intakes.Submission
	CaseTypeDisplay      string
	AISummary            string
	IncludeTranscript    bool
	IncludeRecordingLink bool
	TranscriptAttached   bool
}

// BuildCallEndEmail builds the consolidated call-end email.
func BuildCallEndEmail(in CallEndInput) (string, string, string) {
	md := in.Metadata
	callerPretty := PrettyPhone(md.Phone())
	name := callerDisplayName(in.Intake, in.CapturedMessages)
	callback := distinctCallback(md, in.Intake, in.CapturedMessages)
	label := contextLabel(md, in.Intake, in.CaseTypeDisplay, in.CapturedMessages)
	namePart := ""
	if name != "" {
		namePart = " (" + subjectSafe(name) + ")"
	}
	subject := fmt.Sprintf("Call from %s%s — %s [%s]", subjectSafe(callerPretty), namePart, subjectSafe(label), subjectSafe(md.BusinessName))

	var t, h strings.Builder
	fmt.Fprintf(&t, "Caller: %s\n", callerPretty)
	fmt.Fprintf(&h, "<h2>Call from %s</h2><table cellpadding='4'>", e(callerPretty))
	if name != "" {
		fmt.Fprintf(&t, "Caller name: %s\n", name)
		fmt.Fprintf(&h, "<tr><td><strong>Caller name</strong></td><td>%s</td></tr>", e(name))
	}
	if callback != "" {
		fmt.Fprintf(&t, "Callback number (different from calling number): %s\n", PrettyPhone(callback))
		fmt.Fprintf(&h, "<tr><td><strong>Callback number (different from calling number)</strong></td><td>%s</td></tr>", e(PrettyPhone(callback)))
	}
	outcomes := outcomesDisplay(md.Outcomes, "")
	dur := formatDuration(md.DurationSeconds)
	fmt.Fprintf(&t, "\nBusiness: %s\nStart: %s\nDuration: %s\nOutcomes: %s\n", md.BusinessName, md.StartTS, dur, outcomes)
	fmt.Fprintf(&h, "<tr><td><strong>Business</strong></td><td>%s</td></tr><tr><td><strong>Start</strong></td><td>%s</td></tr>"+
		"<tr><td><strong>Duration</strong></td><td>%s</td></tr><tr><td><strong>Outcomes</strong></td><td>%s</td></tr>",
		e(md.BusinessName), e(md.StartTS), e(dur), e(outcomes))
	if md.TransferTarget != nil {
		fmt.Fprintf(&t, "Transferred to: %s\n", *md.TransferTarget)
		fmt.Fprintf(&h, "<tr><td><strong>Transferred to</strong></td><td>%s</td></tr>", e(*md.TransferTarget))
	}
	if md.AgentEndReason != nil {
		fmt.Fprintf(&t, "Agent end reason: %s\n", *md.AgentEndReason)
		fmt.Fprintf(&h, "<tr><td><strong>Agent end reason</strong></td><td>%s</td></tr>", e(*md.AgentEndReason))
	}
	h.WriteString("</table>")
	if in.AISummary != "" {
		fmt.Fprintf(&t, "\nSummary:\n%s\n", in.AISummary)
		fmt.Fprintf(&h, "<h3>Summary</h3><p>%s</p>", e(in.AISummary))
	}
	if sub := in.Intake; sub != nil {
		il := in.CaseTypeDisplay
		if il == "" {
			il = sub.CaseType
		}
		ic := "(not yet collected)"
		if strings.TrimSpace(sub.CallerName) != "" {
			ic = sub.CallerName
		}
		cb := "(not yet collected)"
		if strings.TrimSpace(sub.CallbackNumber) != "" {
			cb = PrettyPhone(sub.CallbackNumber)
		}
		fmt.Fprintf(&t, "\nIntake%s: %s\nIntake caller: %s\nIntake callback: %s\nLanguage: %s\n", intakeMarker(sub), il, ic, cb, sub.Language)
		fmt.Fprintf(&h, "<h3>Intake%s — %s</h3><table cellpadding='4'><tr><td><strong>Intake caller</strong></td><td>%s</td></tr>"+
			"<tr><td><strong>Intake callback</strong></td><td>%s</td></tr><tr><td><strong>Language</strong></td><td>%s</td></tr></table>",
			intakeMarker(sub), e(il), e(ic), e(cb), e(sub.Language))
		if sub.EnglishOverview != "" {
			fmt.Fprintf(&t, "Overview:\n  %s\n", sub.EnglishOverview)
			fmt.Fprintf(&h, "<p><strong>Overview</strong></p><blockquote>%s</blockquote>", e(sub.EnglishOverview))
		}
		fmt.Fprintf(&t, "Answers:\n%s\n", intakeAnswersText(sub))
		h.WriteString(intakeAnswersHTML(sub))
	}
	if md.AppointmentDetails != nil {
		fmt.Fprintf(&t, "Appointment: %s\n  %s\n", md.AppointmentDetails.StartISO, md.AppointmentDetails.HTMLLink)
		fmt.Fprintf(&h, "<p><strong>Appointment:</strong> %s <a href='%s'>%s</a></p>", e(md.AppointmentDetails.StartISO), e(md.AppointmentDetails.HTMLLink), e(md.AppointmentDetails.HTMLLink))
	}
	if len(md.FAQsAnswered) > 0 {
		fmt.Fprintf(&t, "FAQs answered: %s\n", strings.Join(md.FAQsAnswered, ", "))
		fmt.Fprintf(&h, "<p><strong>FAQs answered:</strong> %s</p>", e(strings.Join(md.FAQsAnswered, ", ")))
	}
	if len(md.LanguagesDetected) > 0 {
		fmt.Fprintf(&t, "Languages: %s\n", strings.Join(md.LanguagesDetected, ", "))
	}
	if len(md.InfoPacketSends) > 0 {
		t.WriteString("Info packets:\n")
		h.WriteString("<h3>Info packets</h3><ul>")
		for _, r := range md.InfoPacketSends {
			st := r.Status
			if r.Error != nil {
				st += " (" + *r.Error + ")"
			}
			fmt.Fprintf(&t, "- %s via %s to %s: %s\n", r.PacketDisplayName, r.Channel, r.Destination, st)
			fmt.Fprintf(&h, "<li>%s via %s to %s: %s</li>", e(r.PacketDisplayName), e(r.Channel), e(r.Destination), e(st))
		}
		h.WriteString("</ul>")
	}
	if len(md.DtmfEvents) > 0 {
		t.WriteString("Keypad actions:\n")
		h.WriteString("<h3>Keypad actions</h3><ul>")
		for _, r := range md.DtmfEvents {
			st := r.Status
			if r.Error != nil {
				st += " (" + *r.Error + ")"
			}
			target := ""
			if r.Target != nil && *r.Target != "" {
				target = " -> " + *r.Target
			}
			action := deref(r.Action)
			if action == "" {
				action = "-"
			}
			fmt.Fprintf(&t, "- %s: %s%s [%s]\n", r.Digit, action, target, st)
			fmt.Fprintf(&h, "<li>%s: %s%s [%s]</li>", e(r.Digit), e(action), e(target), e(st))
		}
		h.WriteString("</ul>")
	}
	if len(in.CapturedMessages) > 0 {
		t.WriteString("\nCaptured Content:\n")
		h.WriteString("<h3>Captured Content</h3><ul>")
		for i, m := range in.CapturedMessages {
			fmt.Fprintf(&t, "\n%d. Message\nCaller: %s\nCallback: %s\nReceived: %s\nMessage:\n%s\n", i+1, m.CallerName, m.CallbackNumber, m.Timestamp, m.Message)
			fmt.Fprintf(&h, "<li><strong>%s</strong> (%s): %s</li>", e(m.CallerName), e(m.CallbackNumber), e(m.Message))
		}
		h.WriteString("</ul>")
	}
	if in.IncludeRecordingLink {
		if md.RecordingFailed {
			t.WriteString("\nRecording: failed\n")
			h.WriteString("<p><strong>Recording:</strong> failed</p>")
		} else if in.Context.RecordingURL != "" {
			fmt.Fprintf(&t, "\nRecording: %s\n", in.Context.RecordingURL)
			fmt.Fprintf(&h, "<p><strong>Recording:</strong> <a href='%s'>%s</a></p>", e(in.Context.RecordingURL), e(in.Context.RecordingURL))
		}
	}
	if in.IncludeTranscript {
		transcriptNote(&t, &h, in.Context, in.TranscriptAttached)
	}
	return subject, t.String(), h.String()
}

// BuildBookingEmail builds the legacy booking email.
func BuildBookingEmail(md *callmeta.CallMetadata, caller string) (string, string, string) {
	start := ""
	link := ""
	if md.AppointmentDetails != nil {
		start = md.AppointmentDetails.StartISO
		link = md.AppointmentDetails.HTMLLink
	}
	subject := fmt.Sprintf("New appointment booked: %s — %s [%s]", subjectSafe(caller), subjectSafe(start), subjectSafe(md.BusinessName))
	text := fmt.Sprintf("An appointment was booked for %s.\n\nCaller: %s\nStart: %s\nCalendar link: %s\n", md.BusinessName, caller, start, link)
	h := fmt.Sprintf("<p>An appointment was booked for <strong>%s</strong>.</p><p>Caller: %s<br>Start: %s<br><a href='%s'>%s</a></p>", e(md.BusinessName), e(caller), e(start), e(link), e(link))
	return subject, text, h
}

// BuildIntakeEmail builds the legacy intake email.
func BuildIntakeEmail(sub *intakes.Submission, caseDisplay string) (string, string, string) {
	label := caseDisplay
	if label == "" {
		label = sub.CaseType
	}
	subject := fmt.Sprintf("Intake%s: %s — %s [%s]", intakeMarker(sub), subjectSafe(label), subjectSafe(sub.CallerName), subjectSafe(sub.BusinessName))
	text := fmt.Sprintf("Intake%s: %s\nCaller: %s\nCallback: %s\nLanguage: %s\n", intakeMarker(sub), label, sub.CallerName, sub.CallbackNumber, sub.Language)
	if sub.EnglishOverview != "" {
		text += "Overview:\n  " + sub.EnglishOverview + "\n"
	}
	text += "Answers:\n" + intakeAnswersText(sub) + "\n"
	h := fmt.Sprintf("<h3>Intake%s: %s</h3><p>Caller: %s<br>Callback: %s</p>%s", intakeMarker(sub), e(label), e(sub.CallerName), e(sub.CallbackNumber), intakeAnswersHTML(sub))
	return subject, text, h
}
