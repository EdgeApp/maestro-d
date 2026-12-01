package cdp

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

// dragPage has a knob that follows a held pointer (mouse or touch, through
// pointer events) and a status line saying what the drag is doing; it
// logs the raw mouse and touch events, with the shift key's state.
func dragPage() string {
	return `<!DOCTYPE html>
<html><body style="margin:0">
<div id="knob" style="position:absolute;left:80px;top:80px;width:40px;height:40px;background:#36c;touch-action:none"></div>
<div id="status" style="position:absolute;left:0;top:600px">idle</div>
<script>
window.log = [];
var knob = document.getElementById("knob"), statusEl = document.getElementById("status"), drag = null;
knob.addEventListener("pointerdown", function(e) {
  drag = {dx: e.clientX - knob.offsetLeft, dy: e.clientY - knob.offsetTop, type: e.pointerType};
  knob.setPointerCapture(e.pointerId);
  statusEl.textContent = "pressed " + e.pointerType;
});
knob.addEventListener("pointermove", function(e) {
  if (!drag) return;
  knob.style.left = (e.clientX - drag.dx) + "px";
  knob.style.top = (e.clientY - drag.dy) + "px";
  statusEl.textContent = "dragging " + drag.type + " at " + knob.offsetLeft + "," + knob.offsetTop;
});
knob.addEventListener("pointerup", function(e) {
  statusEl.textContent = "dropped " + drag.type + " at " + knob.offsetLeft + "," + knob.offsetTop;
  drag = null;
});
["mousedown", "mousemove", "mouseup", "touchstart", "touchmove", "touchend", "keydown", "keyup"].forEach(function(t) {
  document.addEventListener(t, function(e) { window.log.push({t: t, shift: e.shiftKey, buttons: e.buttons === undefined ? -1 : e.buttons}); });
});
</script>
</body></html>`
}

type dragLogEntry struct {
	T       string
	Shift   bool
	Buttons int
}

func dragLog(t *testing.T, d *Driver) []dragLogEntry {
	t.Helper()
	res, err := d.page.Eval(`() => JSON.stringify(window.log)`)
	if err != nil {
		t.Fatal(err)
	}
	var out []dragLogEntry
	if err := json.Unmarshal([]byte(res.Value.Str()), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func dragDriver(t *testing.T) *Driver {
	t.Helper()
	ts := newIframeTestServer(dragPage())
	t.Cleanup(ts.Close)
	d := newTestDriver(t, ts.URL)
	t.Cleanup(func() { d.Close() })
	return d
}

// assertStatus runs assertVisible through Execute, as a separate command
// between the press and the release would.
func assertStatus(t *testing.T, d *Driver, want string) {
	t.Helper()
	res := d.Execute(&flow.AssertVisibleStep{Selector: flow.Selector{Text: want}, BaseStep: flow.BaseStep{StepType: flow.StepAssertVisible, TimeoutMs: 3000}})
	if !res.Success {
		got, _ := d.page.Eval(`() => document.getElementById("status").textContent`)
		t.Fatalf("assertVisible %q: %s (status reads %q)", want, res.Message, got.Value.Str())
	}
}

// A press held across separate commands: the page reads mid-drag after
// pointerDown and pointerMove, between them a screenshot and an
// assertion run, and only pointerUp drops the knob.
func TestPointerHold_Browser_MouseDragAcrossCommands(t *testing.T) {
	d := dragDriver(t)
	mustOK(t, "keyDown", d.KeyDown(&flow.KeyDownStep{Key: "shift"}))
	mustOK(t, "pointerDown", d.PointerDown(&flow.PointerDownStep{Point: "100, 100"}))
	assertStatus(t, d, "pressed mouse")
	mustOK(t, "pointerMove", d.PointerMove(&flow.PointerMoveStep{Point: "300, 250", Steps: 10}))
	assertStatus(t, d, "dragging mouse at 280,230")
	if _, err := d.Screenshot(); err != nil {
		t.Fatalf("screenshot mid-drag: %v", err)
	}
	// Still held after the screenshot: another move drags on.
	mustOK(t, "pointerMove", d.PointerMove(&flow.PointerMoveStep{Point: "400, 300"}))
	assertStatus(t, d, "dragging mouse at 380,280")
	mustOK(t, "pointerUp", d.PointerUp(&flow.PointerUpStep{}))
	assertStatus(t, d, "dropped mouse at 380,280")
	mustOK(t, "keyUp", d.KeyUp(&flow.KeyUpStep{Key: "shift"}))

	var downs, ups, heldMoves int
	for _, e := range dragLog(t, d) {
		switch e.T {
		case "mousedown":
			downs++
			if !e.Shift {
				t.Errorf("mousedown without the held shift: %+v", e)
			}
		case "mousemove":
			if e.Buttons == 1 {
				heldMoves++
			}
		case "mouseup":
			ups++
		}
	}
	if downs != 1 || ups != 1 || heldMoves != 11 {
		t.Fatalf("mousedown %d, mouseup %d, moves with the button held %d", downs, ups, heldMoves)
	}
	mustFail(t, "second up", d.PointerUp(&flow.PointerUpStep{}), "no pointer is held")
}

// The same drag by touch: touchStart, touchMove and touchEnd, the page's
// pointer events saying touch.
func TestPointerHold_Browser_TouchDragAcrossCommands(t *testing.T) {
	d := dragDriver(t)
	mustOK(t, "pointerDown", d.PointerDown(&flow.PointerDownStep{Point: "100, 100", PointerType: "touch"}))
	assertStatus(t, d, "pressed touch")
	mustOK(t, "pointerMove", d.PointerMove(&flow.PointerMoveStep{Point: "200, 300", Steps: 5}))
	assertStatus(t, d, "dragging touch at 180,280")
	mustOK(t, "pointerUp", d.PointerUp(&flow.PointerUpStep{Point: "220, 320"}))
	assertStatus(t, d, "dropped touch at 200,300")
	seen := map[string]int{}
	for _, e := range dragLog(t, d) {
		seen[e.T]++
	}
	if seen["touchstart"] != 1 || seen["touchmove"] < 5 || seen["touchend"] != 1 {
		t.Fatalf("touch events: %v", seen)
	}
}

// What Close runs before closing the browser mid-drag releases the press
// on the page (the page cannot be read once Close has run; the fake CDP
// test shows Close sends it).
func TestPointerHold_Browser_ReleaseOnClose(t *testing.T) {
	for _, kind := range []string{flow.PointerMouse, flow.PointerTouch} {
		d := dragDriver(t)
		mustOK(t, "keyDown", d.KeyDown(&flow.KeyDownStep{Key: "shift"}))
		mustOK(t, "pointerDown", d.PointerDown(&flow.PointerDownStep{Point: "100, 100", PointerType: kind}))
		mustOK(t, "pointerMove", d.PointerMove(&flow.PointerMoveStep{Point: "150, 150"}))
		if err := d.releaseHeld(releaseOnCloseWait); err != nil {
			t.Fatal(err)
		}
		assertStatus(t, d, fmt.Sprintf("dropped %s at 130,130", kind))
		if l := dragLog(t, d); l[len(l)-1].T != "keyup" {
			t.Fatalf("%s: the held shift was not released: %+v", kind, l[len(l)-1])
		}
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
