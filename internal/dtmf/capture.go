// Package dtmf implements keypad digit capture (upstream intakes/dtmf_capture.py).
package dtmf

// Status is the result of feeding a key.
type Status string

const (
	Collecting Status = "collecting"
	Complete   Status = "complete"
	Cleared    Status = "cleared"
)

// Buffer accumulates keypad digits.
type Buffer struct {
	ExpectedLength int // 0 = no auto-complete
	digits         string
	complete       bool
}

// Digits returns the collected digits.
func (b *Buffer) Digits() string { return b.digits }

// AddKey feeds one key.
func (b *Buffer) AddKey(key string) Status {
	if b.complete {
		return Complete
	}
	if key == "#" {
		b.complete = true
		return Complete
	}
	if key == "*" {
		b.digits = ""
		return Cleared
	}
	if len(key) != 1 || key[0] < '0' || key[0] > '9' {
		return Collecting
	}
	b.digits += key
	if b.ExpectedLength > 0 && len(b.digits) >= b.ExpectedLength {
		b.complete = true
		return Complete
	}
	return Collecting
}
