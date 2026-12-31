package session

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/booking"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/callmeta"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/dtmf"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/email"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/emailtpl"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/intakes"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/messaging"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/realtime"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/tools"
	"github.com/apex-nerd-labs/ai-receptionist-go/internal/transcript"
)

func obj(props map[string]any, required ...string) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": required}
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

// ToolDefs returns the function tools enabled for a business.
func ToolDefs(c *config.BusinessConfig) []realtime.Tool {
	t := []realtime.Tool{
		{Name: "lookup_faq", Description: "Look up the answer to a frequently asked question about the business.", Parameters: obj(map[string]any{"question": str("The caller's question")}, "question")},
		{Name: "take_message", Description: "Take a message from the caller.", Parameters: obj(map[string]any{"caller_name": str("Caller name"), "message": str("The message"), "callback_number": str("Callback number")}, "caller_name", "message", "callback_number")},
		{Name: "get_business_hours", Description: "Get the business hours and whether the business is currently open.", Parameters: obj(map[string]any{})},
		{Name: "end_call", Description: "End the call after a brief goodbye. Use only when the caller has clearly finished.", Parameters: obj(map[string]any{"reason": str("caller_goodbye, silence_timeout, unproductive_turns_exhausted, or max_duration_reached")})},
	}
	if c.Agent.Mode != "intake_only" {
		t = append(t, realtime.Tool{Name: "transfer_call", Description: "Transfer the caller to a department or person.", Parameters: obj(map[string]any{"department": str("Routing entry name")}, "department")})
	}
	if c.Intakes != nil && c.Intakes.Enabled {
		t = append(t,
			realtime.Tool{Name: "record_intake_answer", Description: "Record one answer in an in-progress phone intake.", Parameters: obj(map[string]any{
				"case_type": str("Case type key"), "question_key": str("Question key"), "spoken_text": str("Verbatim answer"),
				"language": str("Language code"), "english_summary": str("Concise English rendering")}, "case_type", "question_key", "spoken_text")},
			realtime.Tool{Name: "finalize_intake", Description: "Submit the completed intake.", Parameters: obj(map[string]any{
				"caller_name": str("Caller name"), "callback_number": str("Callback number"), "english_overview": str("1-3 sentence overview")}, "caller_name", "callback_number")},
		)
		if c.Intakes.HasDTMFQuestions() {
			t = append(t, realtime.Tool{Name: "await_keypad_entry", Description: "Wait for the caller to type digits on the keypad for a keypad-entry intake question.", Parameters: obj(map[string]any{"question_key": str("Question key")}, "question_key")})
		}
	}
	if c.InfoPackets != nil && c.InfoPackets.Enabled {
		t = append(t, realtime.Tool{Name: "send_info_packet", Description: "Send a configured information packet by email after caller consent and destination confirmation.", Parameters: obj(map[string]any{
			"packet_key": str("Packet key"), "channel": str("email"), "destination": str("Email address"),
			"consent_confirmed": map[string]any{"type": "boolean"}, "destination_confirmed": map[string]any{"type": "boolean"}}, "packet_key")})
	}
	if c.Calendar != nil && c.Calendar.Enabled {
		t = append(t,
			realtime.Tool{Name: "check_availability", Description: "Check the calendar for available appointment slots near a caller-requested time.", Parameters: obj(map[string]any{
				"preferred_date": str("Natural-language date"), "preferred_time": str("Natural-language time")}, "preferred_date", "preferred_time")},
			realtime.Tool{Name: "book_appointment", Description: "Book an appointment at a previously-offered time.", Parameters: obj(map[string]any{
				"caller_name": str("Caller name"), "callback_number": str("Callback number"), "proposed_start_iso": str("iso= value from check_availability"),
				"notes": str("Notes"), "caller_email": str("Caller email for invite")}, "caller_name", "callback_number", "proposed_start_iso")},
		)
	}
	return t
}

func (c *Call) runTool(ev realtime.Event) {
	out := c.execTool(ev.Name, ev.Arguments)
	c.capture.Add(transcript.Segment{Role: "tool", Text: ev.Name, ToolArguments: ev.Arguments, ToolOutput: out})
	if err := c.model.SendToolResult(c.ctx, ev.CallID, out); err != nil {
		c.log.Warn("send tool result failed", "err", err)
	}
}

func (c *Call) execTool(name, argsJSON string) string {
	args := map[string]any{}
	if strings.TrimSpace(argsJSON) != "" {
		_ = json.Unmarshal([]byte(argsJSON), &args)
	}
	s := func(k string) string { v, _ := args[k].(string); return strings.TrimSpace(v) }
	b := func(k string) bool { v, _ := args[k].(bool); return v }
	switch name {
	case "lookup_faq":
		ans, matched := tools.LookupFAQ(c.cfg, s("question"))
		if matched != "" {
			c.meta.AddFAQ(matched)
		}
		return ans
	case "get_business_hours":
		return tools.GetBusinessHours(c.cfg, c.d.Now()).Text
	case "transfer_call":
		return c.transfer(s("department"))
	case "take_message":
		return c.takeMessage(s("caller_name"), s("message"), s("callback_number"))
	case "record_intake_answer":
		lang := s("language")
		if lang == "" {
			lang = "en"
		}
		return c.recordIntakeAnswer(s("case_type"), s("question_key"), s("spoken_text"), lang, s("english_summary"))
	case "finalize_intake":
		return c.finalizeIntake(s("caller_name"), s("callback_number"), s("english_overview"))
	case "await_keypad_entry":
		return c.awaitKeypad(s("question_key"))
	case "send_info_packet":
		ch := s("channel")
		if ch == "" {
			ch = "email"
		}
		return c.sendInfoPacket(s("packet_key"), ch, s("destination"), b("consent_confirmed"), b("destination_confirmed"))
	case "check_availability":
		return c.checkAvailability(s("preferred_date"), s("preferred_time"))
	case "book_appointment":
		return c.bookAppointment(s("caller_name"), s("callback_number"), s("proposed_start_iso"), s("notes"), s("caller_email"))
	case "end_call":
		reason := s("reason")
		switch reason {
		case "caller_goodbye", "silence_timeout", "unproductive_turns_exhausted", "max_duration_reached":
		default:
			reason = "caller_goodbye"
		}
		c.endByAgent(reason, false)
		return fmt.Sprintf("Agent ending the call (reason=%s).", reason)
	}
	return "Unknown tool: " + name
}

func (c *Call) takeMessage(name, msg, callback string) string {
	if msg == "" {
		return "The message is empty. Ask the caller what message they would like to leave."
	}
	m := messaging.Message{CallerName: name, CallbackNumber: callback, Message: msg, BusinessName: c.cfg.Business.Name, Timestamp: c.d.Now().UTC().Format(time.RFC3339Nano)}
	if c.d.Dispatcher != nil {
		if err := c.d.Dispatcher.Dispatch(c.ctx, m, messaging.Context{CallID: c.id, BusinessName: c.cfg.Business.Name}, true); err != nil {
			c.log.Error("message dispatch failed", "err", err)
			return "I couldn't save the message. Apologize and offer to transfer the caller."
		}
	}
	c.mu.Lock()
	c.messages = append(c.messages, m)
	c.mu.Unlock()
	c.meta.MessageTaken = true
	c.meta.AddOutcome("message_taken")
	return "Message saved. Confirm to the caller that someone will get back to them."
}

func (c *Call) intakesEnabled() bool { return c.cfg.Intakes != nil && c.cfg.Intakes.Enabled }

func (c *Call) recordIntakeAnswer(caseType, qkey, spoken, lang, summary string) string {
	if !c.intakesEnabled() {
		return "Intakes are not enabled for this business."
	}
	ct := c.cfg.Intakes.CaseType(caseType)
	if ct == nil {
		var keys []string
		for _, x := range c.cfg.Intakes.CaseTypes {
			keys = append(keys, x.Key)
		}
		return fmt.Sprintf("Unknown case type %q. Configured case types: %s", caseType, strings.Join(keys, ", "))
	}
	var q *config.IntakeQuestion
	var keys []string
	for i := range ct.Questions {
		keys = append(keys, ct.Questions[i].Key)
		if ct.Questions[i].Key == qkey {
			q = &ct.Questions[i]
		}
	}
	if q == nil {
		return fmt.Sprintf("Unknown question key %q for case type %q. Valid keys: %s", qkey, caseType, strings.Join(keys, ", "))
	}
	if spoken == "" {
		return "No answer text was provided. Ask the question again, or record 'declined', 'unknown', or 'not applicable' if that is the caller's answer."
	}
	c.mu.Lock()
	if c.intake == nil || c.intake.CaseType != caseType {
		c.intake = &intakes.Submission{CaseType: caseType, BusinessName: c.cfg.Business.Name, CallID: c.id, Language: lang, Status: "partial", StartedAt: intakes.Now(), Answers: []intakes.Answer{}}
		c.intakeFinal = false
	}
	c.intake.SetAnswer(intakes.Answer{QuestionKey: qkey, Prompt: q.PromptEn, SpokenText: spoken, Language: lang, EnglishSummary: summary})
	snap := *c.intake
	c.mu.Unlock()
	if _, err := intakes.PersistPartial(&snap, c.cfg.Intakes.Submission.FilePath); err != nil {
		c.log.Error("persist partial intake failed", "err", err)
	}
	return fmt.Sprintf("Answer recorded for %s. Proceed to the next question.", qkey)
}

func (c *Call) finalizeIntake(name, callback, overview string) string {
	if !c.intakesEnabled() {
		return "Intake is not enabled for this business."
	}
	c.mu.Lock()
	if c.intake == nil {
		c.mu.Unlock()
		return "No intake answers have been recorded yet. Ask the intake questions and record each answer with record_intake_answer first."
	}
	ct := c.cfg.Intakes.CaseType(c.intake.CaseType)
	var missing []string
	if ct != nil {
		for _, q := range ct.Questions {
			if q.IsRequired() && c.intake.AnswerFor(q.Key) == nil {
				missing = append(missing, q.Key)
			}
		}
	}
	if len(missing) > 0 {
		c.mu.Unlock()
		return "The intake cannot be finalized yet. Required questions still unanswered: " + strings.Join(missing, ", ") + ". Ask them and record the answers first."
	}
	c.intake.CallerName = name
	c.intake.CallbackNumber = callback
	c.intake.EnglishOverview = overview
	c.intake.Status = "final"
	now := intakes.Now()
	c.intake.CompletedAt = &now
	c.intakeFinal = true
	snap := *c.intake
	c.mu.Unlock()
	if _, err := intakes.PersistFinal(&snap, c.cfg.Intakes.Submission.FilePath); err != nil {
		c.log.Error("persist final intake failed", "err", err)
		return "The intake could not be saved. Apologize and offer to take a callback message."
	}
	c.meta.AddOutcome("intake_submitted")
	out := "Intake submitted. Give a short confirmation that someone from the office will follow up."
	if c.cfg.InfoPackets != nil && c.cfg.InfoPackets.Enabled {
		out += " You may offer to email the caller an information packet."
	}
	return out
}

func (c *Call) findDTMFQuestion(key string) *config.IntakeQuestion {
	if !c.intakesEnabled() {
		return nil
	}
	for i := range c.cfg.Intakes.CaseTypes {
		for j := range c.cfg.Intakes.CaseTypes[i].Questions {
			q := &c.cfg.Intakes.CaseTypes[i].Questions[j]
			if q.Key == key && q.Input == "dtmf" {
				return q
			}
		}
	}
	return nil
}

func (c *Call) awaitKeypad(qkey string) string {
	q := c.findDTMFQuestion(qkey)
	if q == nil {
		return fmt.Sprintf("%q is not a keypad-entry intake question. Ask the caller to say the answer instead.", qkey)
	}
	buf := &dtmf.Buffer{}
	if q.DtmfLength != nil {
		buf.ExpectedLength = *q.DtmfLength
	}
	done := make(chan string, 1)
	c.mu.Lock()
	c.capture_ = buf
	c.captureDone = done
	c.mu.Unlock()
	timer := time.NewTimer(c.d.KeypadTimeout)
	defer timer.Stop()
	select {
	case digits := <-done:
		if digits == "" {
			return "The caller submitted without entering any digits. Ask them to try again or say the number."
		}
		return "Keypad entry received: " + digits + ". Read it back digit by digit to confirm, then call record_intake_answer."
	case <-timer.C:
		c.mu.Lock()
		c.capture_ = nil
		c.captureDone = nil
		partial := buf.Digits()
		c.mu.Unlock()
		return fmt.Sprintf("Keypad entry timed out (received so far: %q). Ask the caller to say the number and read it back digit by digit before recording.", partial)
	case <-c.d.Transport.Done():
		return "The call ended."
	case <-c.ctx.Done():
		return "The call ended."
	}
}

var emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

func (c *Call) sendInfoPacket(key, channel, dest string, consent, destConfirmed bool) string {
	p := c.cfg.InfoPackets
	if p == nil || !p.Enabled {
		return "Information packets are not enabled for this business."
	}
	if channel != "email" {
		return "I can only send information packets by email right now."
	}
	pk := p.Packet(key)
	if pk == nil && key == "" && p.DefaultPacket != nil {
		pk = p.Packet(*p.DefaultPacket)
	}
	if pk == nil {
		var keys []string
		for _, x := range p.Packets {
			keys = append(keys, x.Key)
		}
		return fmt.Sprintf("Unknown packet %q. Configured packets: %s", key, strings.Join(keys, ", "))
	}
	dest = strings.ToLower(strings.ReplaceAll(dest, " ", ""))
	if !emailRe.MatchString(dest) {
		return "That does not look like a valid email address. Ask the caller to spell it again."
	}
	c.mu.Lock()
	pending := c.pendingPacket
	pendingKey := c.pendingKey
	c.mu.Unlock()
	if !(destConfirmed && pending == dest && pendingKey == pk.Key) {
		if !consent {
			return "Ask the caller for permission to email the packet, then call send_info_packet again with consent_confirmed=true."
		}
		c.mu.Lock()
		c.pendingPacket, c.pendingKey = dest, pk.Key
		c.mu.Unlock()
		return "Read this address back to the caller letter by letter: " + dest + ". After an explicit yes, call send_info_packet again with the same destination and destination_confirmed=true."
	}
	c.mu.Lock()
	c.pendingPacket, c.pendingKey = "", ""
	c.mu.Unlock()
	subject, text, html := emailtpl.BuildInfoPacketEmail(*pk, c.cfg.Business.Name, c.id)
	status, errMsg := "sent", ""
	if c.d.Sender == nil {
		status, errMsg = "failed", "no email sender configured"
	} else if err := c.d.Sender.Send(c.ctx, email.Message{From: c.cfg.Email.From, To: []string{dest}, Subject: subject, Text: text, HTML: html}); err != nil {
		status, errMsg = "failed", err.Error()
	}
	rec := callmeta.InfoPacketSendRecord{PacketKey: pk.Key, PacketDisplayName: pk.DisplayName, Channel: "email", Destination: dest, Status: status, SentAt: c.d.Now().UTC().Format(time.RFC3339Nano)}
	if errMsg != "" {
		rec.Error = strp(errMsg)
	}
	c.mu.Lock()
	c.meta.InfoPacketSends = append(c.meta.InfoPacketSends, rec)
	c.mu.Unlock()
	if status == "failed" {
		return "The packet could not be sent. Apologize and offer to have someone follow up."
	}
	return "The " + pk.DisplayName + " packet was sent to " + dest + ". Confirm to the caller."
}

func (c *Call) checkAvailability(date, tm string) string {
	cal := c.cfg.Calendar
	if cal == nil || !cal.Enabled {
		return "I'm sorry, we don't have online booking set up. I can take a message about your preferred time and have someone call you back."
	}
	tz := c.cfg.Business.Location()
	now := c.d.Now().In(tz)
	pref, err := booking.ParsePreferred(date, tm, now, tz)
	if err != nil {
		return "I had trouble understanding that date and time. Could you say it differently — for example, 'Tuesday April 28 at 2 PM'?"
	}
	earliest := now.Add(time.Duration(cal.EarliestBookingHoursAhead) * time.Hour)
	latest := now.AddDate(0, 0, cal.BookingWindowDays)
	if pref.Before(earliest) {
		return fmt.Sprintf("I can only book appointments at least %d hours from now. The earliest I can offer is %s.", cal.EarliestBookingHoursAhead, booking.Friendly(earliest, tz))
	}
	if pref.After(latest) {
		return fmt.Sprintf("I can only book up to %d days out. Would you like a time sooner than %s?", cal.BookingWindowDays, latest.Format("Monday, January 2"))
	}
	if c.d.Calendar == nil {
		return "I'm having trouble accessing our calendar right now. Can I take a message about your preferred time and have someone call you back?"
	}
	busy, err := c.d.Calendar.FreeBusy(c.ctx, earliest, latest)
	if err != nil {
		c.log.Error("free/busy failed", "err", err)
		return "I can't check availability at the moment. Can I take a message about the time you wanted?"
	}
	slots := booking.FindSlots(c.cfg.Hours, tz, *cal, pref, busy, earliest, latest)
	if len(slots) == 0 {
		return fmt.Sprintf("I don't see any openings near %s. Would you like me to take a message so someone can offer alternatives?", booking.Friendly(pref, tz))
	}
	var lines, batch []string
	c.mu.Lock()
	for i, s := range slots {
		iso := s.StartISO()
		c.offered[iso] = s
		batch = append(batch, iso)
		lines = append(lines, fmt.Sprintf("%d. %s  [iso=%s]", i+1, booking.Friendly(s.Start, tz), iso))
	}
	c.offerBatches = append(c.offerBatches, batch)
	if len(c.offerBatches) > 3 {
		for _, old := range c.offerBatches[0] {
			still := false
			for _, b := range c.offerBatches[1:] {
				for _, x := range b {
					if x == old {
						still = true
					}
				}
			}
			if !still {
				delete(c.offered, old)
			}
		}
		c.offerBatches = c.offerBatches[1:]
	}
	c.mu.Unlock()
	return "I found these available times near your preferred slot. Confirm the one the caller chose, then call book_appointment with the exact iso= string shown.\n" + strings.Join(lines, "\n")
}

func (c *Call) bookAppointment(name, callback, iso, notes, callerEmail string) string {
	cal := c.cfg.Calendar
	if cal == nil || !cal.Enabled || c.d.Calendar == nil {
		return "Online booking is not available. Offer to take a message."
	}
	c.mu.Lock()
	slot, ok := c.offered[iso]
	c.mu.Unlock()
	if !ok {
		return "That time was not one of the offered slots. Call check_availability first and use an exact iso= string from its response."
	}
	res, err := booking.Book(c.ctx, c.d.Calendar, slot, name, callback, c.id, c.cfg.Business.Timezone, notes, callerEmail, c.d.Now())
	if err == booking.ErrSlotTaken {
		return "That slot just got taken. Call check_availability again and offer the caller the new alternatives."
	}
	if err != nil {
		c.log.Error("booking failed", "err", err)
		return "I'm having trouble with the calendar — can I take your info and have someone call back to confirm the time?"
	}
	c.meta.AppointmentBooked = true
	c.meta.AppointmentDetails = &callmeta.AppointmentDetails{EventID: res.EventID, StartISO: res.StartISO, EndISO: res.EndISO, HTMLLink: res.HTMLLink}
	c.meta.AddOutcome("appointment_booked")
	c.mu.Lock()
	c.bookingCaller = name
	c.mu.Unlock()
	return "Appointment booked for " + booking.Friendly(slot.Start, c.cfg.Business.Location()) + ". Confirm the time to the caller."
}

var _ = context.Background
