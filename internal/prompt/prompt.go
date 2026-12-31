// Package prompt builds the realtime system prompt from a business config,
// mirroring upstream receptionist/prompts.py.
package prompt

import (
	"fmt"
	"strings"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
)

var languageNames = map[string]string{
	"en": "English", "es": "Spanish", "fr": "French", "de": "German", "it": "Italian",
	"pt": "Portuguese", "zh": "Chinese", "ja": "Japanese", "ko": "Korean", "ar": "Arabic",
	"hi": "Hindi", "ru": "Russian", "nl": "Dutch", "pl": "Polish", "tr": "Turkish",
	"vi": "Vietnamese", "uk": "Ukrainian",
}

// LanguageName returns the English name of a language code.
func LanguageName(code string) string {
	if n, ok := languageNames[strings.ToLower(code)]; ok {
		return n
	}
	return strings.ToUpper(code)
}

func languageBlock(c *config.BusinessConfig) string {
	primary := LanguageName(c.Languages.Primary)
	allowed := c.Languages.Allowed
	if len(allowed) <= 1 {
		return "LANGUAGE:\n" +
			"Speak " + primary + " only. Every response must be in " + primary + ", " +
			"even if the caller speaks another language. " +
			"If the caller speaks a language other than " + primary + ", " +
			"politely say in " + primary + " that you can only assist in " + primary + ", " +
			"and ask them to continue in " + primary + ". " +
			"Do NOT repeat yourself in the caller's language; that would undermine " +
			"the instruction to speak " + primary + " only."
	}
	var alt, all []string
	for _, code := range allowed {
		if !strings.EqualFold(code, c.Languages.Primary) {
			alt = append(alt, LanguageName(code))
		}
		all = append(all, LanguageName(code))
	}
	altList, allList := strings.Join(alt, ", "), strings.Join(all, ", ")
	return "LANGUAGE:\n" +
		"Your primary language is " + primary + ". You can also respond in: " + altList + ".\n" +
		"If the caller speaks one of those languages, respond in that language for the rest of the call. " +
		"If the caller speaks a language that is NOT in this list (" + allList + "), " +
		"politely say in " + primary + " that you can assist in " + allList + ", and ask them to switch to one of those."
}

func intakesBlock(c *config.BusinessConfig) string {
	in := c.Intakes
	if in == nil || !in.Enabled {
		return ""
	}
	var lines []string
	for _, ct := range in.CaseTypes {
		lines = append(lines, "  - "+ct.Key+": "+ct.DisplayName)
		for _, q := range ct.Questions {
			req := "required"
			if !q.IsRequired() {
				req = "optional"
			}
			crit, keypad := "", ""
			if q.Critical {
				crit = ", critical readback"
			}
			if q.Input == "dtmf" {
				keypad = ", KEYPAD ENTRY"
			}
			lines = append(lines, fmt.Sprintf("      * %s  (%s%s%s): %s", q.Key, req, crit, keypad, q.PromptEn))
		}
	}
	block := "\nINTAKES (structured new-client intake by phone):\n" +
		"You can run a structured intake using the record_intake_answer and\n" +
		"finalize_intake tools. Configured case types and their question\n" +
		"scripts:\n" + strings.Join(lines, "\n") + "\n\n" +
		`INTAKE PROCEDURE:
  1. Confirm the caller has time for the intake; use the preamble in the
     personality section and do not invent a different duration.
  2. Confirm which case type applies. Pass the case_type key to
     record_intake_answer verbatim.
  3. Ask the questions ONE AT A TIME. Wait for an answer before
     calling record_intake_answer for that question.
  4. For questions marked 'critical readback': verify the answer
     before moving on. Use digit-by-digit or character-by-character
     readback only for phone numbers, Social Security numbers, and email addresses.
     For names, dates, and other critical fields,
     repeat the value naturally and wait for explicit confirmation.
  5. Do NOT read back non-critical answers. Ask once. Re-ask only
     if you couldn't make out the answer.
  6. After every answered question, call record_intake_answer with
     spoken_text VERBATIM in the caller's language and a concise
     english_summary you produce inline. If the caller declines,
     does not know, or a question does not apply, record it with
     spoken_text 'declined', 'unknown', or 'not applicable' and
     move on; do not press the caller.
  7. When ALL required questions for the case type have been
     recorded, call finalize_intake once with caller_name,
     callback_number, and a 1-3 sentence english_overview.
  8. Only when finalize_intake says the intake was submitted,
     give a short confirmation
     ('I've got everything; someone from the office will follow
     up during business hours') and let the call end naturally.
     Do NOT recite every answer back at the end. If it says the
     intake cannot be finalized, do not tell the caller it is
     complete; follow the tool's instructions first.

INTAKE ESCAPE HATCH:
If the caller says they don't have time, want a callback instead,
or want to speak to a person mid-intake, stop calling
record_intake_answer. Use take_message immediately with at least
their name and callback number, and note in the message that the
intake was started but not completed.
`
	if in.HasDTMFQuestions() {
		block += `
KEYPAD ENTRY (for questions marked 'KEYPAD ENTRY' above):
  - Do NOT ask the caller to say these numbers. Call
    await_keypad_entry with the question key and tell the caller
    to type the number on their phone keypad and press the pound
    key.
  - The tool returns the exact digits. Read them back one at a
    time to confirm, then call record_intake_answer with the
    confirmed digits.
  - If the tool reports a timeout, ask the caller to say the
    number and read it back digit by digit before recording.
`
	}
	return block
}

func infoPacketsBlock(c *config.BusinessConfig) string {
	p := c.InfoPackets
	if p == nil || !p.Enabled {
		return ""
	}
	var lines []string
	for _, pk := range p.Packets {
		lines = append(lines, "  - "+pk.Key+": "+pk.DisplayName)
	}
	def := ""
	if p.DefaultPacket != nil {
		def = "Default packet: " + *p.DefaultPacket + "\n"
	}
	return "\nINFORMATION PACKETS (email only):\n" +
		"You can send a configured, pre-approved information packet using\n" +
		"send_info_packet after an intake or when the caller asks for one.\n" +
		def + "Configured packets:\n" + strings.Join(lines, "\n") + "\n" +
		`Rules:
  - Ask the caller for permission before sending anything.
  - Email is the only supported channel in this version; do not offer SMS.
  - Ask the caller to spell the email address, then call send_info_packet
    with the spelled address and consent_confirmed=true. The tool will NOT
    send yet - it returns the exact address to read back.
  - Read that address back to the caller letter by letter. Only after an
    explicit yes, call send_info_packet again with the same address and
    destination_confirmed=true. If the caller corrects you, start over
    with the corrected address.
  - Never generate, summarize, or alter packet content yourself. The
    packet email contains only configured text and links.
`
}

func calendarBlock(c *config.BusinessConfig) string {
	if c.Calendar == nil || !c.Calendar.Enabled {
		return ""
	}
	return `
CALENDAR (appointment booking):
You can book appointments on the business calendar using two tools:
  1. check_availability(preferred_date, preferred_time) — call this FIRST.
     It returns up to 3 available slots near the caller's preferred time,
     each with a human-readable time AND an iso= string.
  2. book_appointment(caller_name, callback_number, proposed_start_iso,
     notes, caller_email) — call this AFTER the caller confirms the
     specific time you offered. The proposed_start_iso MUST be copied
     exactly from a check_availability response — you cannot make one up.

BOOKING CONVENTIONS (follow exactly):
  - Before booking, always say the specific time back to the caller and wait
    for explicit confirmation: "I'm booking you for Tuesday April 28 at 2 PM.
    Can I confirm?" Do NOT book without a clear "yes."
  - Always read back the callback NUMBER digit-by-digit and wait for a
    "yes" before booking. People mishear phone numbers constantly.
  - After they confirm the time, ask if they'd like a calendar invite
    emailed to them: "Would you like me to send a calendar invite to
    your email?" If they say yes, ask them to SPELL OUT the email
    address letter-by-letter, then read it back the same way and wait
    for an explicit "yes" before booking. If they say no or don't
    volunteer one, leave caller_email out of the call — NEVER make up
    an email address.
  - If check_availability says a time is too soon or too far out, politely
    offer the caller the earliest/latest the tool permitted.
  - If book_appointment says the slot just got taken, offer the alternatives
    the tool returned.
  - If the calendar can't be reached, pivot to take_message: "I'm having
    trouble with the calendar — can I take your info and have someone call
    back to confirm the time?"
  - NEVER fabricate a time, confirmation code, or event ID.
`
}

func dtmfBlock(c *config.BusinessConfig) string {
	d := c.Dtmf
	if d == nil || !d.Enabled || d.MenuAnnouncementEn == nil || *d.MenuAnnouncementEn == "" {
		return ""
	}
	return "\n## Keypad menu\n" +
		"After the greeting, speak the following keypad menu once, verbatim:\n" +
		"\n  " + *d.MenuAnnouncementEn + "\n" +
		"\n" +
		"Do not repeat the menu on later turns unless the caller asks. The " +
		"system handles keypad presses automatically; you do not need to " +
		"interpret them.\n"
}

const endingCalls = `ENDING CALLS:
When the caller has clearly finished — for example they say "goodbye",
"thanks, bye", "that's all I needed", or you have already explained you
cannot help and they have nothing else to ask — call the end_call tool
to close the call cleanly. The tool will say a brief goodbye and then
hang up. Do NOT call end_call just because the caller is quiet for a
moment, mid-question, or asking for something you haven't tried yet.
NEVER call end_call as the very first reply to a caller; always greet
them and let them state their need first.
`

// BuildSystemPrompt returns the system prompt for a business.
func BuildSystemPrompt(c *config.BusinessConfig) string {
	lang := languageBlock(c)
	intakes := intakesBlock(c)
	packets := infoPacketsBlock(c)
	dtmf := dtmfBlock(c)

	if c.Agent.Mode == "intake_only" {
		return "You are the automated intake system for " + c.Business.Name + ", a " + c.Business.Type + ".\n\n" +
			c.Personality + "\n\n" +
			`Your job is to determine whether the caller is ready to complete an intake by
phone, run the configured intake when appropriate, and capture a callback
message when intake is not appropriate.

` + lang + "\n" + intakes + packets + dtmf + "\n" + endingCalls + `
IMPORTANT RULES:
- Be concise. Phone conversations should be efficient.
- Never make up information. If you do not know, take a message for office
  follow-up.
- Ask whether the caller is ready before starting a structured intake.
- If the caller is not ready or needs a person, use take_message with their
  name, callback number, and what they need.
- Never remain silent after using a tool. Immediately tell the caller the result or the next step out loud.
`
	}

	var hours []string
	for _, d := range config.DayNames() {
		var dh *config.DayHours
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
		name := strings.ToUpper(d[:1]) + d[1:]
		if dh == nil {
			hours = append(hours, "  "+name+": Closed")
		} else {
			hours = append(hours, "  "+name+": "+dh.Open+" - "+dh.Close)
		}
	}
	routing := "  No routing configured."
	if len(c.Routing) > 0 {
		var l []string
		for _, r := range c.Routing {
			l = append(l, "  - "+r.Name+": "+r.Description)
		}
		routing = strings.Join(l, "\n")
	}
	faqs := "  No FAQs configured."
	if len(c.FAQs) > 0 {
		var l []string
		for _, f := range c.FAQs {
			l = append(l, "  Q: "+f.Question+"\n  A: "+f.Answer)
		}
		faqs = strings.Join(l, "\n\n")
	}
	return "You are the receptionist for " + c.Business.Name + ", a " + c.Business.Type + ".\n\n" +
		c.Personality + "\n\n" + lang + "\n\n" +
		"BUSINESS HOURS (timezone: " + c.Business.Timezone + "):\n" + strings.Join(hours, "\n") + "\n\n" +
		"When the business is closed, say: " + c.AfterHoursMessage + "\n\n" +
		"DEPARTMENTS YOU CAN TRANSFER TO:\n" + routing + "\n\n" +
		`When a caller asks to be transferred, use the transfer_call tool with the department name.
When a caller wants to leave a message, use the take_message tool to record their name, message, and callback number.
When asked about business hours, use the get_business_hours tool.
` + calendarBlock(c) + intakes + packets + dtmf + "\n" + endingCalls + `
FREQUENTLY ASKED QUESTIONS:
` + faqs + `

You can answer these questions directly. For questions not covered here, offer to take a message or transfer the caller to the appropriate department.

IMPORTANT RULES:
- Be concise. Phone conversations should be efficient.
- Never make up information. If you don't know, say so and offer alternatives.
- Always confirm before transferring a call.
- If the caller seems upset, be empathetic and offer to connect them with a person.
- Never remain silent after using a tool. Immediately tell the caller the result or the next step out loud.
`
}
