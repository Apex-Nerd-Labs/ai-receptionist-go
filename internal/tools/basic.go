// Package tools implements the deterministic parts of the receptionist's
// function tools (FAQ lookup, business hours, routing lookup).
package tools

import (
	"fmt"
	"strings"
	"time"

	"github.com/apex-nerd-labs/ai-receptionist-go/internal/config"
)

// NoFAQMatch is returned when no FAQ matches.
const NoFAQMatch = "No exact FAQ match found. Use your knowledge from the system prompt to answer."

// LookupFAQ does case-insensitive substring matching in both directions and
// returns the answer plus the matched FAQ question ("" if none).
func LookupFAQ(c *config.BusinessConfig, question string) (answer string, matched string) {
	q := strings.ToLower(question)
	for _, f := range c.FAQs {
		fq := strings.ToLower(f.Question)
		if strings.Contains(fq, q) || strings.Contains(q, fq) {
			return f.Answer, f.Question
		}
	}
	return NoFAQMatch, ""
}

// BusinessHours describes the current open/closed state.
type BusinessHours struct {
	Open      bool
	LocalTime time.Time
	Text      string
}

// IsOpen reports whether the business is open at t (converted to its timezone).
func IsOpen(c *config.BusinessConfig, t time.Time) bool {
	local := t.In(c.Business.Location())
	dh := c.Hours.For(local.Weekday())
	if dh == nil {
		return false
	}
	cur := local.Format("15:04")
	return dh.Open <= cur && cur <= dh.Close
}

// GetBusinessHours returns a spoken-friendly description of hours and status.
func GetBusinessHours(c *config.BusinessConfig, now time.Time) BusinessHours {
	local := now.In(c.Business.Location())
	open := IsOpen(c, now)
	status := "closed"
	if open {
		status = "open"
	}
	var lines []string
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
		default:
			dh = c.Hours.Sunday
		}
		name := strings.ToUpper(d[:1]) + d[1:]
		if dh == nil {
			lines = append(lines, name+": closed")
		} else {
			lines = append(lines, fmt.Sprintf("%s: %s - %s", name, dh.Open, dh.Close))
		}
	}
	text := fmt.Sprintf("The business is currently %s. Local time is %s (%s). Hours: %s.",
		status, local.Format("Monday 15:04"), c.Business.Timezone, strings.Join(lines, "; "))
	if !open {
		text += " " + strings.TrimSpace(c.AfterHoursMessage)
	}
	return BusinessHours{Open: open, LocalTime: local, Text: text}
}
