package flow

// maestro-d: a pointer and keys held down between steps. pointerDown
// presses and keeps the press, so later steps (an assertion, a screenshot,
// a script) see the page mid-drag; pointerMove moves it and pointerUp
// releases it. keyDown and keyUp do the same for a key.

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// Pointer types pointerDown, pointerMove and pointerUp take.
const (
	PointerMouse = "mouse"
	PointerTouch = "touch"
)

// MaxPointerMoveSteps bounds pointerMove's steps.
const MaxPointerMoveSteps = 1000

// PointerDownStep presses the pointer at a point and keeps it pressed after the step ends, until pointerUp (or the session's end) releases it, so the steps between see the page mid-press: the browser only (CDP Input.dispatchMouseEvent mousePressed, or dispatchTouchEvent touchStart). A second pointerDown while one is held fails. Other drivers answer UNSUPPORTED.
type PointerDownStep struct {
	BaseStep    `yaml:",inline"`
	Point       string `yaml:"point"`       // Where to press: "x, y" in CSS pixels of the viewport, or "x%, y%"
	X           *int   `yaml:"x"`           // Where to press, in CSS pixels from the viewport's left (with y; instead of point)
	Y           *int   `yaml:"y"`           // Where to press, in CSS pixels from the viewport's top (with x; instead of point)
	PointerType string `yaml:"pointerType"` // mouse (default) or touch
}

// Describe names the point.
func (s *PointerDownStep) Describe() string {
	return "pointerDown: " + describeHoldPoint(s.Point, s.X, s.Y, s.PointerType)
}

// PointerMoveStep moves the pointer to a point in steps moves (default 1), pressed when pointerDown holds it: the browser only (CDP Input.dispatchMouseEvent mouseMoved with buttons 1 while held, or dispatchTouchEvent touchMove). A mouse moves without a press too, as a hover; a touch moves only while held. Other drivers answer UNSUPPORTED.
type PointerMoveStep struct {
	BaseStep    `yaml:",inline"`
	Point       string `yaml:"point"`       // Where to move: "x, y" in CSS pixels of the viewport, or "x%, y%"
	X           *int   `yaml:"x"`           // Where to move, in CSS pixels from the viewport's left (with y; instead of point)
	Y           *int   `yaml:"y"`           // Where to move, in CSS pixels from the viewport's top (with x; instead of point)
	PointerType string `yaml:"pointerType"` // mouse or touch; default the held pointer's, else mouse
	Steps       int    `yaml:"steps"`       // How many evenly spaced moves get there, the last one at the point (default 1, at most 1000)
}

// Describe names the point and the moves.
func (s *PointerMoveStep) Describe() string {
	d := "pointerMove: " + describeHoldPoint(s.Point, s.X, s.Y, s.PointerType)
	if s.Steps > 1 {
		d += fmt.Sprintf(" in %d steps", s.Steps)
	}
	return d
}

// PointerUpStep releases the pointer pointerDown holds, at a point or where it is: the browser only (CDP Input.dispatchMouseEvent mouseReleased, or dispatchTouchEvent touchEnd). It fails when nothing is held. Other drivers answer UNSUPPORTED.
type PointerUpStep struct {
	BaseStep    `yaml:",inline"`
	Point       string `yaml:"point"`       // Where to release: "x, y" in CSS pixels of the viewport, or "x%, y%" (default where the pointer is)
	X           *int   `yaml:"x"`           // Where to release, in CSS pixels from the viewport's left (with y; instead of point)
	Y           *int   `yaml:"y"`           // Where to release, in CSS pixels from the viewport's top (with x; instead of point)
	PointerType string `yaml:"pointerType"` // mouse or touch; must match the held pointer's when given
}

// Describe names the point, if any.
func (s *PointerUpStep) Describe() string {
	if s.Point == "" && s.X == nil && s.Y == nil {
		if s.PointerType != "" {
			return "pointerUp (" + s.PointerType + ")"
		}
		return "pointerUp"
	}
	return "pointerUp: " + describeHoldPoint(s.Point, s.X, s.Y, s.PointerType)
}

// KeyDownStep presses a key and keeps it down after the step ends, until keyUp (or the session's end) releases it; a held modifier (shift, ctrl, alt, meta) applies to the pointer and key events that follow: the browser only (CDP Input.dispatchKeyEvent keyDown). Other drivers answer UNSUPPORTED.
type KeyDownStep struct {
	BaseStep `yaml:",inline"`
	Key      string `yaml:"key"` // The key: shift, ctrl, alt, meta, a pressKey name (enter, tab, space, escape, up, …) or one letter or digit
}

// Describe names the key.
func (s *KeyDownStep) Describe() string { return "keyDown: " + s.Key }

// KeyUpStep releases a key keyDown holds: the browser only (CDP Input.dispatchKeyEvent keyUp). It fails when that key is not held. Other drivers answer UNSUPPORTED.
type KeyUpStep struct {
	BaseStep `yaml:",inline"`
	Key      string `yaml:"key"` // The held key to release, named as keyDown named it
}

// Describe names the key.
func (s *KeyUpStep) Describe() string { return "keyUp: " + s.Key }

func describeHoldPoint(point string, x, y *int, pointerType string) string {
	d := strings.TrimSpace(point)
	if d == "" && x != nil && y != nil {
		d = fmt.Sprintf("%d, %d", *x, *y)
	}
	if pointerType != "" {
		d += " (" + pointerType + ")"
	}
	return d
}

// HoldPoint is the point a pointerDown, pointerMove or pointerUp names, as
// "x, y" or "x%, y%"; empty when it names none.
func HoldPoint(point string, x, y *int) string {
	if p := strings.TrimSpace(point); p != "" {
		return p
	}
	if x != nil && y != nil {
		return fmt.Sprintf("%d, %d", *x, *y)
	}
	return ""
}

// NormalizePointerType is pointerType lower-cased, or an error naming the
// step when it is neither mouse nor touch. Empty stays empty.
func NormalizePointerType(name, pointerType string) (string, error) {
	switch t := strings.ToLower(strings.TrimSpace(pointerType)); t {
	case "", PointerMouse, PointerTouch:
		return t, nil
	}
	return "", fmt.Errorf("%s: pointerType must be mouse or touch, got %q", name, pointerType)
}

// ValidatePointerHoldStep checks pointerDown, pointerMove, pointerUp,
// keyDown and keyUp after decoding (and again after variable expansion).
func ValidatePointerHoldStep(step Step) error {
	switch s := step.(type) {
	case *PointerDownStep:
		return validateHoldPoint("pointerDown", s.Point, s.X, s.Y, s.PointerType, true)
	case *PointerMoveStep:
		if s.Steps < 0 || s.Steps > MaxPointerMoveSteps {
			return fmt.Errorf("pointerMove: steps must be between 1 and %d, got %d", MaxPointerMoveSteps, s.Steps)
		}
		return validateHoldPoint("pointerMove", s.Point, s.X, s.Y, s.PointerType, true)
	case *PointerUpStep:
		return validateHoldPoint("pointerUp", s.Point, s.X, s.Y, s.PointerType, false)
	case *KeyDownStep:
		if strings.TrimSpace(s.Key) == "" {
			return fmt.Errorf("keyDown needs a key")
		}
	case *KeyUpStep:
		if strings.TrimSpace(s.Key) == "" {
			return fmt.Errorf("keyUp needs a key")
		}
	}
	return nil
}

func validateHoldPoint(name, point string, x, y *int, pointerType string, required bool) error {
	// A ${variable} is checked once the executor has expanded it.
	if _, err := NormalizePointerType(name, pointerType); err != nil && !strings.Contains(pointerType, "${") {
		return err
	}
	hasXY := x != nil || y != nil
	switch {
	case hasXY && (x == nil || y == nil):
		return fmt.Errorf("%s: x and y go together", name)
	case hasXY && strings.TrimSpace(point) != "":
		return fmt.Errorf("%s takes point or x and y, not both", name)
	case hasXY && (*x < 0 || *y < 0):
		return fmt.Errorf("%s: x and y must not be negative, got %d, %d", name, *x, *y)
	case required && !hasXY && strings.TrimSpace(point) == "":
		return fmt.Errorf("%s needs a point (\"x, y\" or \"x%%, y%%\") or x and y", name)
	}
	return nil
}

// validatedPointerHoldStep is a decoded pointerDown, pointerMove,
// pointerUp, keyDown or keyUp, or the parse error its values give.
func validatedPointerHoldStep(step Step, node *yaml.Node, sourcePath string) (Step, error) {
	if err := ValidatePointerHoldStep(step); err != nil {
		return nil, wrapParseError(sourcePath, node.Line, err)
	}
	return step, nil
}
