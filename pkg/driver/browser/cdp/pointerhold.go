package cdp

// maestro-d: pointerDown, pointerMove and pointerUp, keyDown and keyUp
// (core.PointerHolder, core.KeyHolder). The press outlives the step that
// made it: the driver keeps what is held, on which tab, so the steps in
// between (an assertion, a screenshot, a script) see the page mid-drag.
// Close releases whatever is still held.
//
// The mouse goes through the tab's go-rod Mouse, which sends CDP
// Input.dispatchMouseEvent (mousePressed, mouseMoved with buttons 1 while
// pressed, mouseReleased) and keeps its position and buttons for the other
// steps; a touch is Input.dispatchTouchEvent (touchStart, touchMove,
// touchEnd); a key is the tab's go-rod Keyboard, Input.dispatchKeyEvent
// keyDown and keyUp, whose held modifiers go with every mouse event.

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/proto"
)

// releaseOnCloseWait bounds each release Close sends before it closes the
// browser, so a browser that stopped answering cannot hold up a detach.
const releaseOnCloseWait = 2 * time.Second

// heldPointer is the pointer pointerDown pressed: its kind, the tab it
// pressed on and where it is now.
type heldPointer struct {
	kind string // flow.PointerMouse or flow.PointerTouch
	page *rod.Page
	x, y float64
}

// heldKey is a key keyDown pressed, on its tab.
type heldKey struct {
	name string // as keyDown named it
	key  input.Key
	page *rod.Page
}

// holdState is what the driver holds down between steps.
type holdState struct {
	mu      sync.Mutex
	pointer *heldPointer
	keys    map[input.Key]heldKey
}

// pointerPoint resolves a hold step's point on the viewport, or reports
// none when the step names none.
func (d *Driver) pointerPoint(name, point string, x, y *int) (float64, float64, bool, error) {
	p := flow.HoldPoint(point, x, y)
	if p == "" {
		return 0, 0, false, nil
	}
	px, py, err := core.ParsePointCoords(p, d.viewportW, d.viewportH)
	if err != nil {
		return 0, 0, false, fmt.Errorf("%s: %w", name, err)
	}
	return float64(px), float64(py), true, nil
}

// PointerDown presses the mouse (or a touch) at the step's point and keeps
// it pressed after the step ends.
func (d *Driver) PointerDown(step *flow.PointerDownStep) *core.CommandResult {
	kind, err := flow.NormalizePointerType("pointerDown", step.PointerType)
	if err != nil {
		return errorResult(err, err.Error())
	}
	if kind == "" {
		kind = flow.PointerMouse
	}
	x, y, ok, err := d.pointerPoint("pointerDown", step.Point, step.X, step.Y)
	if err != nil {
		return errorResult(err, err.Error())
	}
	if !ok {
		err := errors.New("pointerDown needs a point")
		return errorResult(err, err.Error())
	}
	d.hold.mu.Lock()
	defer d.hold.mu.Unlock()
	if h := d.hold.pointer; h != nil {
		err := fmt.Errorf("pointerDown: a %s is already held at (%.0f, %.0f); release it with pointerUp first", h.kind, h.x, h.y)
		return errorResult(err, err.Error())
	}
	page := d.page
	if kind == flow.PointerTouch {
		err = d.dispatchTouch(page, proto.InputDispatchTouchEventTypeTouchStart, x, y)
	} else {
		err = page.Mouse.MoveTo(proto.NewPoint(x, y))
		if err == nil {
			err = page.Mouse.Down(proto.InputMouseButtonLeft, 1)
		}
	}
	if err != nil {
		return errorResult(err, fmt.Sprintf("pointerDown: failed to press the %s: %v", kind, err))
	}
	d.hold.pointer = &heldPointer{kind: kind, page: page, x: x, y: y}
	return successResult(fmt.Sprintf("Pressed the %s at (%.0f, %.0f) and holding", kind, x, y), nil)
}

// PointerMove moves the held pointer, or the free mouse, to the step's
// point in its steps moves.
func (d *Driver) PointerMove(step *flow.PointerMoveStep) *core.CommandResult {
	kind, err := flow.NormalizePointerType("pointerMove", step.PointerType)
	if err != nil {
		return errorResult(err, err.Error())
	}
	x, y, ok, err := d.pointerPoint("pointerMove", step.Point, step.X, step.Y)
	if err != nil {
		return errorResult(err, err.Error())
	}
	if !ok {
		err := errors.New("pointerMove needs a point")
		return errorResult(err, err.Error())
	}
	steps := step.Steps
	if steps < 1 {
		steps = 1
	}
	d.hold.mu.Lock()
	defer d.hold.mu.Unlock()
	h := d.hold.pointer
	switch {
	case h == nil && kind == flow.PointerTouch:
		err := errors.New("pointerMove: no touch is held; a touch moves only between pointerDown and pointerUp")
		return errorResult(err, err.Error())
	case h != nil && kind != "" && kind != h.kind:
		err := fmt.Errorf("pointerMove: the held pointer is a %s, not a %s", h.kind, kind)
		return errorResult(err, err.Error())
	}
	if h == nil {
		// A free mouse moves as a hover, from where the tab's mouse is.
		mouse := d.page.Mouse
		from := mouse.Position()
		for _, p := range pointerPath(from.X, from.Y, x, y, steps) {
			if err := mouse.MoveTo(proto.NewPoint(p[0], p[1])); err != nil {
				return errorResult(err, fmt.Sprintf("pointerMove: failed to move the mouse: %v", err))
			}
		}
		return successResult(fmt.Sprintf("Moved the mouse to (%.0f, %.0f)", x, y), nil)
	}
	for _, p := range pointerPath(h.x, h.y, x, y, steps) {
		if h.kind == flow.PointerTouch {
			err = d.dispatchTouch(h.page, proto.InputDispatchTouchEventTypeTouchMove, p[0], p[1])
		} else {
			err = h.page.Mouse.MoveTo(proto.NewPoint(p[0], p[1]))
		}
		if err != nil {
			return errorResult(err, fmt.Sprintf("pointerMove: failed to move the %s: %v", h.kind, err))
		}
		h.x, h.y = p[0], p[1]
	}
	return successResult(fmt.Sprintf("Moved the held %s to (%.0f, %.0f)", h.kind, x, y), nil)
}

// PointerUp releases the held pointer, at the step's point when it names
// one (moving there first), else where it is.
func (d *Driver) PointerUp(step *flow.PointerUpStep) *core.CommandResult {
	kind, err := flow.NormalizePointerType("pointerUp", step.PointerType)
	if err != nil {
		return errorResult(err, err.Error())
	}
	x, y, moveFirst, err := d.pointerPoint("pointerUp", step.Point, step.X, step.Y)
	if err != nil {
		return errorResult(err, err.Error())
	}
	d.hold.mu.Lock()
	defer d.hold.mu.Unlock()
	h := d.hold.pointer
	switch {
	case h == nil:
		err := errors.New("pointerUp: no pointer is held; press one with pointerDown first")
		return errorResult(err, err.Error())
	case kind != "" && kind != h.kind:
		err := fmt.Errorf("pointerUp: the held pointer is a %s, not a %s", h.kind, kind)
		return errorResult(err, err.Error())
	}
	if !moveFirst {
		x, y = h.x, h.y
	}
	if h.kind == flow.PointerTouch {
		if moveFirst && (x != h.x || y != h.y) {
			err = d.dispatchTouch(h.page, proto.InputDispatchTouchEventTypeTouchMove, x, y)
		}
		if err == nil {
			err = d.dispatchTouchEnd(h.page)
		}
	} else {
		if moveFirst && (x != h.x || y != h.y) {
			err = h.page.Mouse.MoveTo(proto.NewPoint(x, y))
		}
		if err == nil {
			err = h.page.Mouse.Up(proto.InputMouseButtonLeft, 1)
		}
	}
	if err != nil {
		// The press is left as it is: the step can be retried.
		return errorResult(err, fmt.Sprintf("pointerUp: failed to release the %s: %v", h.kind, err))
	}
	d.hold.pointer = nil
	return successResult(fmt.Sprintf("Released the %s at (%.0f, %.0f)", h.kind, x, y), nil)
}

// KeyDown presses the step's key and keeps it down after the step ends.
func (d *Driver) KeyDown(step *flow.KeyDownStep) (result *core.CommandResult) {
	defer recoverInputResult(&result, fmt.Sprintf("keyDown: failed to press %s", step.Key))
	key, err := holdKey(step.Key)
	if err != nil {
		return errorResult(err, "keyDown: "+err.Error())
	}
	d.hold.mu.Lock()
	defer d.hold.mu.Unlock()
	if k, held := d.hold.keys[key]; held {
		err := fmt.Errorf("keyDown: %s is already held; release it with keyUp first", k.name)
		return errorResult(err, err.Error())
	}
	page := d.page
	if err := page.Keyboard.Press(key); err != nil {
		// go-rod counts the key pressed even when the call failed; forget
		// it there too, so its modifier does not go with later events.
		_ = page.Keyboard.Release(key)
		return errorResult(err, fmt.Sprintf("keyDown: failed to press %s: %v", step.Key, err))
	}
	if d.hold.keys == nil {
		d.hold.keys = map[input.Key]heldKey{}
	}
	d.hold.keys[key] = heldKey{name: step.Key, key: key, page: page}
	return successResult(fmt.Sprintf("Pressed %s and holding", step.Key), nil)
}

// KeyUp releases a key KeyDown holds.
func (d *Driver) KeyUp(step *flow.KeyUpStep) (result *core.CommandResult) {
	defer recoverInputResult(&result, fmt.Sprintf("keyUp: failed to release %s", step.Key))
	key, err := holdKey(step.Key)
	if err != nil {
		return errorResult(err, "keyUp: "+err.Error())
	}
	d.hold.mu.Lock()
	defer d.hold.mu.Unlock()
	k, held := d.hold.keys[key]
	if !held {
		err := fmt.Errorf("keyUp: %s is not held; press it with keyDown first", step.Key)
		return errorResult(err, err.Error())
	}
	if err := k.page.Keyboard.Release(key); err != nil {
		return errorResult(err, fmt.Sprintf("keyUp: failed to release %s: %v", step.Key, err))
	}
	delete(d.hold.keys, key)
	return successResult(fmt.Sprintf("Released %s", step.Key), nil)
}

// releaseHeld lets go of the pointer and every key still held, each call
// bounded by wait; Close runs it before closing the browser. It sends the
// CDP events itself, on a bounded context, since go-rod's Mouse and
// Keyboard calls carry the tab's own; it reports what it could not
// release.
func (d *Driver) releaseHeld(wait time.Duration) error {
	d.hold.mu.Lock()
	defer d.hold.mu.Unlock()
	var errs []error
	if h := d.hold.pointer; h != nil {
		page := h.page.Timeout(wait)
		var err error
		if h.kind == flow.PointerTouch {
			err = d.dispatchTouchEnd(page)
		} else {
			none := 0
			err = proto.InputDispatchMouseEvent{
				Type:       proto.InputDispatchMouseEventTypeMouseReleased,
				X:          h.x,
				Y:          h.y,
				Button:     proto.InputMouseButtonLeft,
				Buttons:    &none,
				ClickCount: 1,
				Modifiers:  d.heldModifiers(),
			}.Call(page)
		}
		page.CancelTimeout()
		if err != nil {
			errs = append(errs, fmt.Errorf("release the held %s: %w", h.kind, err))
		}
		d.hold.pointer = nil
	}
	for key, k := range d.hold.keys {
		delete(d.hold.keys, key)
		page := k.page.Timeout(wait)
		if err := key.Encode(proto.InputDispatchKeyEventTypeKeyUp, d.heldModifiers()).Call(page); err != nil {
			errs = append(errs, fmt.Errorf("release %s: %w", k.name, err))
		}
		page.CancelTimeout()
	}
	return errors.Join(errs...)
}

// pointerPath is steps evenly spaced points from (fromX, fromY) to
// (toX, toY), the last exactly at the end.
func pointerPath(fromX, fromY, toX, toY float64, steps int) [][2]float64 {
	out := make([][2]float64, 0, steps)
	for i := 1; i < steps; i++ {
		f := float64(i) / float64(steps)
		out = append(out, [2]float64{fromX + (toX-fromX)*f, fromY + (toY-fromY)*f})
	}
	return append(out, [2]float64{toX, toY})
}

// dispatchTouch sends one touch point's touchStart or touchMove, with the
// held modifiers.
func (d *Driver) dispatchTouch(page *rod.Page, typ proto.InputDispatchTouchEventType, x, y float64) error {
	return proto.InputDispatchTouchEvent{
		Type:        typ,
		TouchPoints: []*proto.InputTouchPoint{{X: x, Y: y}},
		Modifiers:   d.heldModifiers(),
	}.Call(page)
}

// dispatchTouchEnd lifts every touch point.
func (d *Driver) dispatchTouchEnd(page *rod.Page) error {
	return proto.InputDispatchTouchEvent{
		Type:        proto.InputDispatchTouchEventTypeTouchEnd,
		TouchPoints: []*proto.InputTouchPoint{},
		Modifiers:   d.heldModifiers(),
	}.Call(page)
}

// heldModifiers is the CDP modifier mask of the keys keyDown holds (Alt 1,
// Ctrl 2, Meta 4, Shift 8). go-rod's Mouse adds the same from its
// Keyboard; touch events need it given. Caller holds d.hold.mu.
func (d *Driver) heldModifiers() int {
	ms := 0
	for key := range d.hold.keys {
		ms |= key.Modifier()
	}
	return ms
}

// holdKey maps keyDown's and keyUp's key name: a modifier (shift, ctrl,
// alt, meta and their aliases), a pressKey name, or one letter or digit.
func holdKey(name string) (input.Key, error) {
	n := strings.TrimSpace(name)
	if k := mapModifier(n); k != 0 {
		return k, nil
	}
	if k := mapKey(n); k != 0 {
		return k, nil
	}
	if len(n) == 1 {
		c := strings.ToLower(n)[0]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			return input.Key(c), nil
		}
	}
	return 0, fmt.Errorf("unknown key %q: use shift, ctrl, alt, meta, a pressKey name (enter, tab, space, escape, up, …) or one letter or digit", name)
}
