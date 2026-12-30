package dtmf

import "testing"

func TestCapture(t *testing.T) {
	b := &Buffer{}
	for _, k := range []string{"1", "2", "x", "3"} {
		if s := b.AddKey(k); s != Collecting {
			t.Fatalf("%s: %s", k, s)
		}
	}
	if b.Digits() != "123" {
		t.Fatalf("digits %q", b.Digits())
	}
	if s := b.AddKey("*"); s != Cleared || b.Digits() != "" {
		t.Fatalf("clear: %s %q", s, b.Digits())
	}
	b.AddKey("9")
	if s := b.AddKey("#"); s != Complete || b.Digits() != "9" {
		t.Fatalf("submit: %s %q", s, b.Digits())
	}

	p := &Buffer{ExpectedLength: 3}
	p.AddKey("5")
	p.AddKey("5")
	if s := p.AddKey("5"); s != Complete || p.Digits() != "555" {
		t.Fatalf("length: %s %q", s, p.Digits())
	}
}
