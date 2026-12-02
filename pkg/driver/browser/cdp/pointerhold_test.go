package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
	"github.com/go-rod/rod"
	rodcdp "github.com/go-rod/rod/lib/cdp"
)

// inputTransport is a fake CDP that records every Input.* call, and fails
// them once failInput is set.
type inputTransport struct {
	mu        sync.Mutex
	events    chan *rodcdp.Event
	calls     []inputCall
	failInput error
	block     chan struct{} // when set, Input calls wait on it or their context
}

type inputCall struct {
	Method string
	Params map[string]any
}

func (f *inputTransport) Event() <-chan *rodcdp.Event { return f.events }
func (f *inputTransport) Call(ctx context.Context, _, method string, params interface{}) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(method, "Input.") {
		return []byte(`{}`), nil
	}
	f.mu.Lock()
	block := f.block
	f.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	var p map[string]any
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, inputCall{Method: method, Params: p})
	if f.failInput != nil {
		return nil, f.failInput
	}
	return []byte(`{}`), nil
}

func (f *inputTransport) take() []inputCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls
	f.calls = nil
	return c
}

func (f *inputTransport) fail(err error) {
	f.mu.Lock()
	f.failInput = err
	f.mu.Unlock()
}

func fakeInputDriver(t *testing.T) (*Driver, *inputTransport) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	f := &inputTransport{events: make(chan *rodcdp.Event, 8)}
	b := rod.New().Context(ctx).NoDefaultDevice().Client(f)
	if err := b.Connect(); err != nil {
		t.Fatal(err)
	}
	p, err := b.PageFromTarget("fixture-page")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); close(f.events) })
	return &Driver{browser: b, page: p, stopCh: make(chan struct{}), tabLabels: make(map[string]*rod.Page), viewportW: 1000, viewportH: 800}, f
}

// event is a short form of one recorded call: its CDP type and the fields
// a test checks.
func (c inputCall) num(key string) float64 {
	v, _ := c.Params[key].(float64)
	return v
}

func (c inputCall) str(key string) string {
	v, _ := c.Params[key].(string)
	return v
}

func touchPoints(c inputCall) [][2]float64 {
	var out [][2]float64
	pts, _ := c.Params["touchPoints"].([]any)
	for _, p := range pts {
		m := p.(map[string]any)
		out = append(out, [2]float64{m["x"].(float64), m["y"].(float64)})
	}
	return out
}

func mustOK(t *testing.T, what string, res *core.CommandResult) {
	t.Helper()
	if !res.Success {
		t.Fatalf("%s: %s (%v)", what, res.Message, res.Error)
	}
}

func mustFail(t *testing.T, what string, res *core.CommandResult, want string) {
	t.Helper()
	if res.Success || !strings.Contains(res.Message, want) || res.Error == nil {
		t.Fatalf("%s: %+v, want a failure saying %q", what, res, want)
	}
}

func xy(x, y int) (*int, *int) { return &x, &y }

// A mouse press: mousePressed at the point (after a move there), mouseMoved
// with buttons 1 for each step while held, mouseReleased with buttons 0.
func TestPointerHold_MouseEvents(t *testing.T) {
	var _ core.PointerHolder = (*Driver)(nil)
	var _ core.KeyHolder = (*Driver)(nil)
	d, f := fakeInputDriver(t)

	mustOK(t, "down", d.PointerDown(&flow.PointerDownStep{Point: "100, 200"}))
	c := f.take()
	if len(c) != 2 || c[0].str("type") != "mouseMoved" || c[1].str("type") != "mousePressed" ||
		c[1].num("x") != 100 || c[1].num("y") != 200 || c[1].num("buttons") != 1 || c[1].str("button") != "left" || c[1].num("clickCount") != 1 {
		t.Fatalf("down: %+v", c)
	}
	mustOK(t, "move", d.PointerMove(&flow.PointerMoveStep{Point: "200, 400", Steps: 4}))
	c = f.take()
	if len(c) != 4 {
		t.Fatalf("move sent %d events: %+v", len(c), c)
	}
	for i, want := range [][2]float64{{125, 250}, {150, 300}, {175, 350}, {200, 400}} {
		if c[i].Method != "Input.dispatchMouseEvent" || c[i].str("type") != "mouseMoved" || c[i].num("buttons") != 1 ||
			c[i].num("x") != want[0] || c[i].num("y") != want[1] {
			t.Fatalf("move %d: %+v, want %v", i, c[i], want)
		}
	}
	// Percent points read against the viewport.
	mustOK(t, "move %", d.PointerMove(&flow.PointerMoveStep{Point: "50%, 50%"}))
	if c = f.take(); len(c) != 1 || c[0].num("x") != 500 || c[0].num("y") != 400 {
		t.Fatalf("percent move: %+v", c)
	}
	mustOK(t, "up", d.PointerUp(&flow.PointerUpStep{}))
	c = f.take()
	if len(c) != 1 || c[0].str("type") != "mouseReleased" || c[0].num("buttons") != 0 || c[0].num("x") != 500 || c[0].num("y") != 400 {
		t.Fatalf("up: %+v", c)
	}

	// A free mouse moves as a hover, with no buttons, from where it is.
	mustOK(t, "hover", d.PointerMove(&flow.PointerMoveStep{Point: "700, 400", Steps: 2}))
	c = f.take()
	if len(c) != 2 || c[0].num("x") != 600 || c[1].num("x") != 700 || c[0].num("buttons") != 0 {
		t.Fatalf("hover: %+v", c)
	}

	// pointerUp at a point moves there first, then releases there.
	x, y := xy(10, 20)
	mustOK(t, "down x/y", d.PointerDown(&flow.PointerDownStep{X: x, Y: y, PointerType: "MOUSE"}))
	f.take()
	mustOK(t, "up at", d.PointerUp(&flow.PointerUpStep{Point: "30, 40", PointerType: "mouse"}))
	c = f.take()
	if len(c) != 2 || c[0].str("type") != "mouseMoved" || c[0].num("buttons") != 1 || c[1].str("type") != "mouseReleased" || c[1].num("x") != 30 || c[1].num("y") != 40 {
		t.Fatalf("up at a point: %+v", c)
	}
}

// A touch: touchStart, touchMove for each step, touchEnd with no points.
func TestPointerHold_TouchEvents(t *testing.T) {
	d, f := fakeInputDriver(t)
	mustOK(t, "down", d.PointerDown(&flow.PointerDownStep{Point: "100, 100", PointerType: "touch"}))
	c := f.take()
	if len(c) != 1 || c[0].Method != "Input.dispatchTouchEvent" || c[0].str("type") != "touchStart" {
		t.Fatalf("down: %+v", c)
	}
	if p := touchPoints(c[0]); len(p) != 1 || p[0] != [2]float64{100, 100} {
		t.Fatalf("down points: %v", p)
	}
	mustOK(t, "move", d.PointerMove(&flow.PointerMoveStep{Point: "100, 300", Steps: 2}))
	c = f.take()
	if len(c) != 2 || c[0].str("type") != "touchMove" || touchPoints(c[0])[0] != [2]float64{100, 200} || touchPoints(c[1])[0] != [2]float64{100, 300} {
		t.Fatalf("move: %+v", c)
	}
	mustFail(t, "mouse move of a touch", d.PointerMove(&flow.PointerMoveStep{Point: "1, 1", PointerType: "mouse"}), "the held pointer is a touch, not a mouse")
	mustFail(t, "mouse up of a touch", d.PointerUp(&flow.PointerUpStep{PointerType: "mouse"}), "the held pointer is a touch, not a mouse")
	mustOK(t, "up at", d.PointerUp(&flow.PointerUpStep{Point: "100, 350", PointerType: "touch"}))
	c = f.take()
	if len(c) != 2 || c[0].str("type") != "touchMove" || c[1].str("type") != "touchEnd" {
		t.Fatalf("up: %+v", c)
	}
	if pts, ok := c[1].Params["touchPoints"].([]any); !ok || len(pts) != 0 {
		t.Fatalf("touchEnd points: %#v", c[1].Params["touchPoints"])
	}
	mustFail(t, "free touch move", d.PointerMove(&flow.PointerMoveStep{Point: "1, 1", PointerType: "touch"}), "no touch is held")
}

// The held state: one press at a time, no release without a press, and a
// failed press or release leaves the state as it was.
func TestPointerHold_StateMachine(t *testing.T) {
	d, f := fakeInputDriver(t)
	mustFail(t, "up with nothing held", d.PointerUp(&flow.PointerUpStep{}), "pointerUp: no pointer is held")
	mustOK(t, "down", d.PointerDown(&flow.PointerDownStep{Point: "1, 2"}))
	mustFail(t, "second down", d.PointerDown(&flow.PointerDownStep{Point: "3, 4", PointerType: "touch"}), "a mouse is already held at (1, 2)")
	mustOK(t, "up", d.PointerUp(&flow.PointerUpStep{}))
	mustFail(t, "second up", d.PointerUp(&flow.PointerUpStep{}), "no pointer is held")

	mustFail(t, "off screen", d.PointerDown(&flow.PointerDownStep{Point: "5000, 1"}), "pointerDown:")
	mustFail(t, "no point", d.PointerDown(&flow.PointerDownStep{}), "pointerDown needs a point")
	mustFail(t, "bad type", d.PointerDown(&flow.PointerDownStep{Point: "1, 1", PointerType: "pen"}), "pointerType must be mouse or touch")
	mustFail(t, "bad move", d.PointerMove(&flow.PointerMoveStep{Point: "x"}), "pointerMove:")
	mustFail(t, "move no point", d.PointerMove(&flow.PointerMoveStep{}), "pointerMove needs a point")
	mustFail(t, "move bad type", d.PointerMove(&flow.PointerMoveStep{Point: "1, 1", PointerType: "pen"}), "pointerType")
	mustFail(t, "up bad type", d.PointerUp(&flow.PointerUpStep{PointerType: "pen"}), "pointerType")
	mustFail(t, "up bad point", d.PointerUp(&flow.PointerUpStep{Point: "-"}), "pointerUp:")
	if d.hold.pointer != nil {
		t.Fatal("a refused step left a pointer held")
	}

	f.fail(errors.New("boom"))
	mustFail(t, "failed press", d.PointerDown(&flow.PointerDownStep{Point: "1, 1"}), "failed to press the mouse: boom")
	mustFail(t, "failed touch", d.PointerDown(&flow.PointerDownStep{Point: "1, 1", PointerType: "touch"}), "failed to press the touch")
	mustFail(t, "failed hover", d.PointerMove(&flow.PointerMoveStep{Point: "1, 1"}), "failed to move the mouse")
	if d.hold.pointer != nil {
		t.Fatal("a failed press counts as held")
	}
	f.fail(nil)
	mustOK(t, "down", d.PointerDown(&flow.PointerDownStep{Point: "1, 1"}))
	f.fail(errors.New("boom"))
	mustFail(t, "failed move", d.PointerMove(&flow.PointerMoveStep{Point: "2, 2"}), "failed to move the mouse")
	mustFail(t, "failed release", d.PointerUp(&flow.PointerUpStep{}), "failed to release the mouse")
	if d.hold.pointer == nil {
		t.Fatal("a failed release let go")
	}
	f.fail(nil)
	mustOK(t, "retried release", d.PointerUp(&flow.PointerUpStep{}))
}

// keyDown holds a key (its modifier goes with the pointer's events) until
// keyUp; a key is held once, released only when held.
func TestKeyHold(t *testing.T) {
	d, f := fakeInputDriver(t)
	mustOK(t, "keyDown", d.KeyDown(&flow.KeyDownStep{Key: "Shift"}))
	c := f.take()
	// A key with no text is CDP's rawKeyDown, as go-rod sends it.
	if len(c) != 1 || c[0].Method != "Input.dispatchKeyEvent" || c[0].str("type") != "rawKeyDown" || c[0].str("key") != "Shift" {
		t.Fatalf("keyDown: %+v", c)
	}
	mustFail(t, "second keyDown", d.KeyDown(&flow.KeyDownStep{Key: "shift"}), "Shift is already held")
	mustOK(t, "pointerDown", d.PointerDown(&flow.PointerDownStep{Point: "1, 1"}))
	if c = f.take(); c[1].num("modifiers") != 8 {
		t.Fatalf("press with shift held: %+v", c)
	}
	mustOK(t, "touch", d.PointerUp(&flow.PointerUpStep{}))
	f.take()
	mustOK(t, "touch down", d.PointerDown(&flow.PointerDownStep{Point: "1, 1", PointerType: "touch"}))
	if c = f.take(); c[0].num("modifiers") != 8 {
		t.Fatalf("touch with shift held: %+v", c)
	}
	mustOK(t, "touch up", d.PointerUp(&flow.PointerUpStep{}))
	f.take()
	mustOK(t, "keyDown a", d.KeyDown(&flow.KeyDownStep{Key: "A"}))
	if c = f.take(); len(c) != 1 || c[0].str("type") != "keyDown" || c[0].str("text") != "a" {
		t.Fatalf("keyDown a: %+v", c)
	}
	mustOK(t, "keyUp", d.KeyUp(&flow.KeyUpStep{Key: "shift"}))
	f.take()
	mustFail(t, "keyUp again", d.KeyUp(&flow.KeyUpStep{Key: "shift"}), "shift is not held")
	mustOK(t, "keyUp a", d.KeyUp(&flow.KeyUpStep{Key: "a"}))
	if c = f.take(); len(c) != 1 || c[0].str("type") != "keyUp" || c[0].str("key") != "a" {
		t.Fatalf("keyUp a: %+v", c)
	}
	mustFail(t, "unknown", d.KeyDown(&flow.KeyDownStep{Key: "hyper"}), `unknown key "hyper"`)
	mustFail(t, "unknown up", d.KeyUp(&flow.KeyUpStep{Key: "%"}), "unknown key")
	for _, k := range []string{"ctrl", "cmd", "option", "enter", "up", "7", "z"} {
		mustOK(t, k, d.KeyDown(&flow.KeyDownStep{Key: k}))
		mustOK(t, k, d.KeyUp(&flow.KeyUpStep{Key: k}))
	}
	f.fail(errors.New("boom"))
	mustFail(t, "failed keyDown", d.KeyDown(&flow.KeyDownStep{Key: "shift"}), "failed to press shift")
	f.fail(nil)
	if len(d.hold.keys) != 0 {
		t.Fatalf("keys left held: %v", d.hold.keys)
	}
}

// Close (the detach) releases a held pointer and keys before the browser
// goes, and nothing stays held after it.
func TestPointerHold_CloseReleases(t *testing.T) {
	d, f := fakeInputDriver(t)
	mustOK(t, "keyDown", d.KeyDown(&flow.KeyDownStep{Key: "alt"}))
	mustOK(t, "down", d.PointerDown(&flow.PointerDownStep{Point: "40, 50"}))
	mustOK(t, "move", d.PointerMove(&flow.PointerMoveStep{Point: "60, 70"}))
	f.take()
	d.browser = nil // the fake has no browser to close
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	c := f.take()
	if len(c) != 2 || c[0].str("type") != "mouseReleased" || c[0].num("x") != 60 || c[0].num("y") != 70 || c[0].num("buttons") != 0 || c[0].num("modifiers") != 1 ||
		c[1].Method != "Input.dispatchKeyEvent" || c[1].str("type") != "keyUp" || c[1].str("key") != "Alt" {
		t.Fatalf("close released: %+v", c)
	}
	if d.hold.pointer != nil || len(d.hold.keys) != 0 {
		t.Fatal("still held after Close")
	}

	// A touch is lifted; a release the browser fails is reported and
	// forgotten.
	d, f = fakeInputDriver(t)
	mustOK(t, "touch", d.PointerDown(&flow.PointerDownStep{Point: "1, 1", PointerType: "touch"}))
	mustOK(t, "key", d.KeyDown(&flow.KeyDownStep{Key: "x"}))
	f.take()
	f.fail(errors.New("gone"))
	err := d.releaseHeld(time.Second)
	if err == nil || !strings.Contains(err.Error(), "release the held touch: gone") || !strings.Contains(err.Error(), "release x: gone") {
		t.Fatalf("release errors: %v", err)
	}
	if c := f.take(); len(c) != 2 || c[0].str("type") != "touchEnd" {
		t.Fatalf("touch release: %+v", c)
	}
	if d.hold.pointer != nil || len(d.hold.keys) != 0 {
		t.Fatal("still held after a failed release")
	}
	if err := d.releaseHeld(time.Second); err != nil {
		t.Fatalf("nothing held: %v", err)
	}
}

// A browser that stops answering cannot hold up the release past its
// bound.
func TestPointerHold_ReleaseIsBounded(t *testing.T) {
	d, f := fakeInputDriver(t)
	mustOK(t, "down", d.PointerDown(&flow.PointerDownStep{Point: "1, 1"}))
	f.mu.Lock()
	f.block = make(chan struct{})
	f.mu.Unlock()
	start := time.Now()
	if err := d.releaseHeld(100 * time.Millisecond); err == nil {
		t.Fatal("a release that never answered succeeded")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("release took %v", time.Since(start))
	}
}

func TestPointerPath(t *testing.T) {
	if p := pointerPath(0, 0, 10, 20, 1); len(p) != 1 || p[0] != [2]float64{10, 20} {
		t.Fatalf("one step: %v", p)
	}
	if p := pointerPath(0, 0, 9, 3, 3); len(p) != 3 || p[0] != [2]float64{3, 1} || p[2] != [2]float64{9, 3} {
		t.Fatalf("three steps: %v", p)
	}
}
