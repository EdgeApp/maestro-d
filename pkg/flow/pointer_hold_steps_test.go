package flow

import (
	"strings"
	"testing"
)

func TestParsePointerHoldSteps(t *testing.T) {
	s, err := ParseStep([]byte("pointerDown: 10, 20"), "t")
	if d, ok := s.(*PointerDownStep); err != nil || !ok || d.Point != "10, 20" || d.Type() != StepPointerDown || d.Describe() != "pointerDown: 10, 20" {
		t.Fatalf("pointerDown scalar: %#v %v", s, err)
	}
	s, err = ParseStep([]byte("pointerDown:\n  x: 5\n  y: 7\n  pointerType: touch"), "t")
	if d := s.(*PointerDownStep); err != nil || *d.X != 5 || *d.Y != 7 || d.Describe() != "pointerDown: 5, 7 (touch)" {
		t.Fatalf("pointerDown x/y: %#v %v", s, err)
	}
	s, err = ParseStep([]byte("pointerMove:\n  point: 50%, 40%\n  steps: 8"), "t")
	if m := s.(*PointerMoveStep); err != nil || m.Point != "50%, 40%" || m.Steps != 8 || m.Describe() != "pointerMove: 50%, 40% in 8 steps" {
		t.Fatalf("pointerMove: %#v %v", s, err)
	}
	s, err = ParseStep([]byte("pointerMove: 1, 2"), "t")
	if m := s.(*PointerMoveStep); err != nil || m.Describe() != "pointerMove: 1, 2" {
		t.Fatalf("pointerMove scalar: %#v %v", s, err)
	}
	for y, want := range map[string]string{
		"pointerUp":                                       "pointerUp",
		"pointerUp: 3, 4":                                 "pointerUp: 3, 4",
		"pointerUp:\n  pointerType: touch":                "pointerUp (touch)",
		"pointerUp:\n  x: 1\n  y: 2":                      "pointerUp: 1, 2",
		"pointerUp:\n  point: 9, 9\n  pointerType: mouse": "pointerUp: 9, 9 (mouse)",
	} {
		s, err := ParseStep([]byte(y), "t")
		if u, ok := s.(*PointerUpStep); err != nil || !ok || u.Describe() != want {
			t.Errorf("%q: %#v %v", y, s, err)
		}
	}
	s, err = ParseStep([]byte("pointerDown:\n  point: 1, 2\n  pointerType: ${KIND}"), "t")
	if d, ok := s.(*PointerDownStep); err != nil || !ok || d.PointerType != "${KIND}" {
		t.Fatalf("pointerType variable: %#v %v", s, err)
	}
	s, err = ParseStep([]byte("keyDown: Shift"), "t")
	if k := s.(*KeyDownStep); err != nil || k.Key != "Shift" || k.Describe() != "keyDown: Shift" {
		t.Fatalf("keyDown: %#v %v", s, err)
	}
	s, err = ParseStep([]byte("keyUp:\n  key: shift"), "t")
	if k := s.(*KeyUpStep); err != nil || k.Key != "shift" || k.Describe() != "keyUp: shift" {
		t.Fatalf("keyUp: %#v %v", s, err)
	}
}

func TestParsePointerHoldSteps_Invalid(t *testing.T) {
	for y, want := range map[string]string{
		"pointerDown":                                     "pointerDown needs a point",
		"pointerDown:\n  pointerType: touch":              "pointerDown needs a point",
		"pointerDown:\n  x: 1":                            "x and y go together",
		"pointerDown:\n  point: 1, 2\n  x: 1\n  y: 2":     "not both",
		"pointerDown:\n  x: -1\n  y: 2":                   "must not be negative",
		"pointerDown:\n  point: 1, 2\n  pointerType: pen": `pointerType must be mouse or touch, got "pen"`,
		"pointerMove:\n  point: 1, 2\n  steps: -1":        "steps must be between 1 and 1000",
		"pointerMove:\n  point: 1, 2\n  steps: 1001":      "steps must be between 1 and 1000",
		"pointerMove:\n  steps: 3":                        "pointerMove needs a point",
		"pointerUp:\n  y: 3":                              "x and y go together",
		"keyDown:\n  key: \" \"":                          "keyDown needs a key",
		"keyUp":                                           "keyUp needs a key",
		"pointerDown:\n  x: [1]":                          "cannot unmarshal",
		"pointerMove:\n  steps: [1]":                      "cannot unmarshal",
		"pointerUp:\n  x: [1]":                            "cannot unmarshal",
		"keyDown:\n  key: [1]":                            "cannot unmarshal",
		"keyUp:\n  key: [1]":                              "cannot unmarshal",
	} {
		if _, err := ParseStep([]byte(y), "t"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", y, err, want)
		}
	}
	if ValidatePointerHoldStep(&TapOnStep{}) != nil {
		t.Error("another step is not a hold step's to refuse")
	}
	if typ, err := NormalizePointerType("x", " Touch "); err != nil || typ != PointerTouch {
		t.Errorf("normalize: %q %v", typ, err)
	}
	if HoldPoint("", nil, nil) != "" || HoldPoint(" 1, 2 ", nil, nil) != "1, 2" {
		t.Error("HoldPoint")
	}
}
