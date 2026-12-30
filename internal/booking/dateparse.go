package booking

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var weekdays = map[string]time.Weekday{
	"monday": time.Monday, "tuesday": time.Tuesday, "wednesday": time.Wednesday, "thursday": time.Thursday,
	"friday": time.Friday, "saturday": time.Saturday, "sunday": time.Sunday,
	"mon": time.Monday, "tue": time.Tuesday, "tues": time.Tuesday, "wed": time.Wednesday, "thu": time.Thursday,
	"thur": time.Thursday, "thurs": time.Thursday, "fri": time.Friday, "sat": time.Saturday, "sun": time.Sunday,
}

var months = map[string]time.Month{
	"january": 1, "february": 2, "march": 3, "april": 4, "may": 5, "june": 6, "july": 7, "august": 8,
	"september": 9, "october": 10, "november": 11, "december": 12,
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "sept": 9, "oct": 10, "nov": 11, "dec": 12,
}

var (
	monthDayRe = regexp.MustCompile(`\b([a-z]+)\.?\s+(\d{1,2})(?:st|nd|rd|th)?\b(?:,?\s*(\d{4}))?`)
	dayMonthRe = regexp.MustCompile(`\b(\d{1,2})(?:st|nd|rd|th)?\s+(?:of\s+)?([a-z]+)\b(?:,?\s*(\d{4}))?`)
	numericRe  = regexp.MustCompile(`\b(\d{4})-(\d{1,2})-(\d{1,2})\b|\b(\d{1,2})/(\d{1,2})(?:/(\d{2,4}))?\b`)
	weekdayRe  = regexp.MustCompile(`\b(?:(next|this)\s+)?(monday|tuesday|wednesday|thursday|friday|saturday|sunday|mon|tues|tue|wed|thurs|thur|thu|fri|sat|sun)\b`)
	inDaysRe   = regexp.MustCompile(`\bin\s+(\d+|a|one|two|three)\s+(day|days|week|weeks)\b`)
	timeRe     = regexp.MustCompile(`\b(\d{1,2})(?::(\d{2}))?\s*(a\.?m\.?|p\.?m\.?)?`)
)

func wordNum(s string) int {
	switch s {
	case "a", "one":
		return 1
	case "two":
		return 2
	case "three":
		return 3
	}
	n, _ := strconv.Atoi(s)
	return n
}

// parseDate resolves the date part. Returns y, m, d.
func parseDate(s string, now time.Time) (time.Time, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	day := func(t time.Time) time.Time {
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, now.Location())
	}
	switch {
	case s == "":
		return time.Time{}, false
	case strings.Contains(s, "day after tomorrow"):
		return day(now.AddDate(0, 0, 2)), true
	case strings.Contains(s, "today") || strings.Contains(s, "tonight"):
		return day(now), true
	case strings.Contains(s, "tomorrow"):
		return day(now.AddDate(0, 0, 1)), true
	}
	if m := inDaysRe.FindStringSubmatch(s); m != nil {
		n := wordNum(m[1])
		if strings.HasPrefix(m[2], "week") {
			n *= 7
		}
		return day(now.AddDate(0, 0, n)), true
	}
	if m := numericRe.FindStringSubmatch(s); m != nil {
		if m[1] != "" {
			y, _ := strconv.Atoi(m[1])
			mo, _ := strconv.Atoi(m[2])
			d, _ := strconv.Atoi(m[3])
			return time.Date(y, time.Month(mo), d, 0, 0, 0, 0, now.Location()), true
		}
		mo, _ := strconv.Atoi(m[4])
		d, _ := strconv.Atoi(m[5])
		y := now.Year()
		if m[6] != "" {
			y, _ = strconv.Atoi(m[6])
			if y < 100 {
				y += 2000
			}
		}
		return time.Date(y, time.Month(mo), d, 0, 0, 0, 0, now.Location()), true
	}
	if m := monthDayRe.FindStringSubmatch(s); m != nil {
		if mo, ok := months[m[1]]; ok {
			d, _ := strconv.Atoi(m[2])
			y := now.Year()
			if m[3] != "" {
				y, _ = strconv.Atoi(m[3])
			}
			t := time.Date(y, mo, d, 0, 0, 0, 0, now.Location())
			if m[3] == "" && t.Before(day(now)) {
				t = t.AddDate(1, 0, 0)
			}
			return t, true
		}
	}
	if m := dayMonthRe.FindStringSubmatch(s); m != nil {
		if mo, ok := months[m[2]]; ok {
			d, _ := strconv.Atoi(m[1])
			y := now.Year()
			if m[3] != "" {
				y, _ = strconv.Atoi(m[3])
			}
			t := time.Date(y, mo, d, 0, 0, 0, 0, now.Location())
			if m[3] == "" && t.Before(day(now)) {
				t = t.AddDate(1, 0, 0)
			}
			return t, true
		}
	}
	if m := weekdayRe.FindStringSubmatch(s); m != nil {
		target := weekdays[m[2]]
		ahead := (int(target) - int(now.Weekday()) + 7) % 7
		if m[1] == "next" && ahead < 7 {
			ahead += 7
		}
		if m[1] == "" && ahead == 0 {
			ahead = 7 // bare weekday means the next occurrence, like dateutil
		}
		return day(now.AddDate(0, 0, ahead)), true
	}
	return time.Time{}, false
}

var words = map[string]int{"noon": 12, "midnight": 0}

// parseTime resolves hour/minute. Returns ok=false if nothing parseable.
func parseTime(s string, now time.Time) (int, int, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return now.Hour(), 0, true
	}
	switch {
	case strings.Contains(s, "afternoon"):
		return 14, 0, true
	case strings.Contains(s, "noon"):
		return 12, 0, true
	case strings.Contains(s, "midnight"):
		return 0, 0, true
	case strings.Contains(s, "morning"):
		return 9, 0, true
	case strings.Contains(s, "afternoon"):
		return 14, 0, true
	case strings.Contains(s, "evening"):
		return 17, 0, true
	}
	_ = words
	for _, m := range timeRe.FindAllStringSubmatch(s, -1) {
		h, _ := strconv.Atoi(m[1])
		mi := 0
		if m[2] != "" {
			mi, _ = strconv.Atoi(m[2])
		}
		ap := strings.ReplaceAll(m[3], ".", "")
		if h > 23 || mi > 59 {
			continue
		}
		if ap == "pm" && h < 12 {
			h += 12
		} else if ap == "am" && h == 12 {
			h = 0
		} else if ap == "" && m[2] == "" && h >= 1 && h <= 7 {
			h += 12 // bare "2" or "3" during business talk means afternoon
		}
		return h, mi, true
	}
	return 0, 0, false
}

// ErrUnparsable is returned when date/time cannot be understood.
var ErrUnparsable = errors.New("could not parse date/time")

// ParsePreferred combines a natural-language date and time in tz.
func ParsePreferred(date, tm string, now time.Time, tz *time.Location) (time.Time, error) {
	now = now.In(tz)
	d, ok := parseDate(date, now)
	if !ok {
		// maybe the date is inside the time string or vice versa
		d, ok = parseDate(date+" "+tm, now)
	}
	if !ok {
		return time.Time{}, ErrUnparsable
	}
	h, mi, ok := parseTime(tm, now)
	if !ok {
		h, mi, ok = parseTime(date, now)
	}
	if !ok {
		return time.Time{}, ErrUnparsable
	}
	return time.Date(d.Year(), d.Month(), d.Day(), h, mi, 0, 0, tz), nil
}

// Friendly formats a time like "Tuesday, April 28 at 2:00 PM".
func Friendly(t time.Time, tz *time.Location) string {
	return t.In(tz).Format("Monday, January 2 at 3:04 PM")
}
