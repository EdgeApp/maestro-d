package executor

import (
	"context"
	"strings"
	"testing"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

type holdDriver struct {
	mockDriver
	ran []flow.Step
}

func (h *holdDriver) record(s flow.Step) *core.CommandResult {
	h.ran = append(h.ran, s)
	return &core.CommandResult{Success: true}
}

func (h *holdDriver) PointerDown(s *flow.PointerDownStep) *core.CommandResult { return h.record(s) }
func (h *holdDriver) PointerMove(s *flow.PointerMoveStep) *core.CommandResult { return h.record(s) }
func (h *holdDriver) PointerUp(s *flow.PointerUpStep) *core.CommandResult     { return h.record(s) }
func (h *holdDriver) KeyDown(s *flow.KeyDownStep) *core.CommandResult         { return h.record(s) }
func (h *holdDriver) KeyUp(s *flow.KeyUpStep) *core.CommandResult             { return h.record(s) }

// Each hold step reaches a driver that has them, through a wrapper, as its
// own command, with variables expanded; nested in runFlow too.
func TestPointerHold_DriverSupport(t *testing.T) {
	h := &holdDriver{mockDriver: mockDriver{platformFunc: platform("web", false)}}
	s := deviceSession(t, wrappedDriver{h}, SessionConfig{Env: map[string]string{"X": "30%", "T": "touch", "K": "shift"}})
	for _, y := range []string{
		"keyDown: ${K}",
		"pointerDown:\n  point: \"${X}, 50%\"\n  pointerType: ${T}",
		"pointerMove:\n  x: 10\n  y: 20\n  steps: 5",
		"pointerUp: ${X}, 60%",
		"keyUp: ${K}",
		"runFlow:\n  commands:\n    - pointerDown: 1, 2\n    - pointerMove:\n        point: ${X}, 3%\n        pointerType: ${T}\n    - pointerUp:\n        pointerType: ${T}\n    - keyDown: a\n    - keyUp: a",
	} {
		if out := s.Execute(context.Background(), mustStep(t, y)); !out.Success {
			t.Fatalf("%s: %+v", y, out)
		}
	}
	if len(h.ran) != 10 {
		t.Fatalf("ran %d steps: %v", len(h.ran), h.ran)
	}
	if k := h.ran[0].(*flow.KeyDownStep); k.Key != "shift" {
		t.Fatalf("keyDown: %#v", k)
	}
	if d := h.ran[1].(*flow.PointerDownStep); d.Point != "30%, 50%" || d.PointerType != "touch" {
		t.Fatalf("pointerDown: %#v", d)
	}
	if m := h.ran[2].(*flow.PointerMoveStep); *m.X != 10 || *m.Y != 20 || m.Steps != 5 {
		t.Fatalf("pointerMove: %#v", m)
	}
	if u := h.ran[3].(*flow.PointerUpStep); u.Point != "30%, 60%" {
		t.Fatalf("pointerUp: %#v", u)
	}
	if k := h.ran[4].(*flow.KeyUpStep); k.Key != "shift" {
		t.Fatalf("keyUp: %#v", k)
	}
	if m := h.ran[6].(*flow.PointerMoveStep); m.Point != "30%, 3%" || m.PointerType != "touch" {
		t.Fatalf("nested pointerMove: %#v", m)
	}
	if u := h.ran[7].(*flow.PointerUpStep); u.PointerType != "touch" {
		t.Fatalf("nested pointerUp: %#v", u)
	}
}

// iOS, Android and any driver without them answer UNSUPPORTED, naming the
// browser driver, and nothing reaches the driver.
func TestPointerHold_UnsupportedElsewhere(t *testing.T) {
	steps := map[string]string{
		"pointerDown: 1, 2": "pointerDown: only the browser driver (cdp, --platform web) holds a pointer down between commands",
		"pointerMove: 1, 2": "pointerMove: only the browser driver",
		"pointerUp":         "pointerUp: only the browser driver",
		"keyDown: shift":    "keyDown: only the browser driver (cdp, --platform web) holds a key down between commands",
		"keyUp: shift":      "keyUp: only the browser driver",
	}
	for _, p := range []string{"ios", "android", ""} {
		d, ran := recorder(p)
		if p == "" {
			d.platformFunc = func() *core.PlatformInfo { return nil }
		}
		s := deviceSession(t, d, SessionConfig{})
		for y, want := range steps {
			out := s.Execute(context.Background(), mustStep(t, y))
			if out.Success || out.Code != codeUnsupported || !strings.Contains(out.Error.Message, want) || len(*ran) != 0 {
				t.Fatalf("%q %s: %+v %+v", p, y, out, out.Error)
			}
			if p != "" && !strings.Contains(out.Error.Message, "the "+p+" driver does not") {
				t.Fatalf("%q %s: %s does not name the platform", p, y, out.Error.Message)
			}
		}
	}
}

// A step whose values fail validation once expanded is USAGE; another
// step is not a hold step.
func TestPointerHold_Usage(t *testing.T) {
	d, _ := recorder("web")
	fr := &FlowRunner{ctx: context.Background(), driver: d}
	if res := fr.executePointerHoldStep(&flow.PointerDownStep{PointerType: "pen", Point: "1, 1"}); res.Success || outcomeCode(res.Error) != codeUsage {
		t.Fatalf("bad type: %+v", res)
	}
	if res := fr.executePointerHoldStep(&flow.TapOnStep{}); res.Success || !strings.Contains(res.Message, "not a pointer or key hold step") {
		t.Fatalf("other step: %+v", res)
	}
	s := deviceSession(t, &holdDriver{mockDriver: mockDriver{platformFunc: platform("web", false)}}, SessionConfig{Env: map[string]string{"T": "pen"}})
	out := s.Execute(context.Background(), mustStep(t, "pointerDown:\n  point: 1, 1\n  pointerType: ${T}"))
	if out.Success || out.Code != codeUsage {
		t.Fatalf("expanded bad type: %+v", out)
	}
}
