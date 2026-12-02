package cdp

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

// laneFixesServer serves the pages the lane fixes are tried on: a page
// that records where it was clicked, an upload button that opens a hidden
// input's chooser, and a long page with a target far below the fold.
func laneFixesServer() *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/click", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!DOCTYPE html><html><body style="margin:0">
			<div id="pad" style="position:absolute;left:100px;top:100px;width:200px;height:100px;background:#ccc">Pad</div>
			<p id="at" style="position:absolute;top:400px">none</p>
			<script>document.addEventListener('click', (e) => { document.getElementById('at').textContent = e.clientX + ',' + e.clientY })</script>
		</body></html>`)
	})
	mux.HandleFunc("/chooser", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!DOCTYPE html><html><body>
			<input id="hidden-file" type="file" style="display:none">
			<button id="pick" onclick="document.getElementById('hidden-file').click()">Choose photo</button>
			<label id="lbl">Avatar <input id="inner" type="file" style="display:none"></label>
			<p id="state">idle</p>
			<script>
			const show = (e) => { document.getElementById('state').textContent = 'picked ' + Array.from(e.target.files).map(f => f.name).join(','); };
			document.getElementById('hidden-file').addEventListener('change', show);
			document.getElementById('hidden-file').addEventListener('cancel', () => { document.getElementById('state').textContent = 'cancelled'; });
			document.getElementById('inner').addEventListener('change', show);
			</script>
		</body></html>`)
	})
	mux.HandleFunc("/long", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!DOCTYPE html><html><body style="margin:0">
			<div style="height:3000px"></div>
			<button id="far" style="height:40px">Far away</button>
			<div style="height:3000px"></div>
		</body></html>`)
	})
	return httptest.NewServer(mux)
}

func pageText(t *testing.T, d *Driver, id string) string {
	t.Helper()
	el, err := d.page.Element("#" + id)
	if err != nil {
		t.Fatal(err)
	}
	return el.MustText()
}

func waitText(t *testing.T, d *Driver, id, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if pageText(t, d, id) == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("#%s = %q, want %q", id, pageText(t, d, id), want)
}

// tapOn {point} taps the viewport; tapOn {id, point} taps inside the element.
func TestTapOnPointForms(t *testing.T) {
	ts := laneFixesServer()
	defer ts.Close()
	d := newTestDriver(t, ts.URL+"/click")
	defer d.Close()

	s, err := flow.ParseStep([]byte("tapOn:\n  point: \"50, 60\""), "t")
	if err != nil {
		t.Fatal(err)
	}
	if r := d.Execute(s); !r.Success {
		t.Fatalf("tapOn point: %v %s", r.Error, r.Message)
	}
	waitText(t, d, "at", "50,60")

	s, err = flow.ParseStep([]byte("tapOn:\n  id: pad\n  point: \"10%, 50%\""), "t")
	if err != nil {
		t.Fatal(err)
	}
	if r := d.Execute(s); !r.Success {
		t.Fatalf("tapOn id+point: %v %s", r.Error, r.Message)
	}
	waitText(t, d, "at", "120,150")
}

func tempUpload(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// A button that opens a hidden input's chooser is clicked and its chooser
// filled; headless Chromium no longer cancels it first.
func TestUploadFileThroughChooser(t *testing.T) {
	ts := laneFixesServer()
	defer ts.Close()
	d := newTestDriver(t, ts.URL+"/chooser")
	defer d.Close()

	f := tempUpload(t, "photo.png")
	r := d.Execute(&flow.UploadFileStep{BaseStep: flow.BaseStep{StepType: flow.StepUploadFile}, Selector: flow.Selector{ID: "pick"}, Path: f})
	if !r.Success {
		t.Fatalf("uploadFile: %v %s", r.Error, r.Message)
	}
	waitText(t, d, "state", "picked photo.png")
}

// A tap opens the chooser, and a later uploadFile with no selector fills it.
func TestUploadFileFillsChooserATapOpened(t *testing.T) {
	ts := laneFixesServer()
	defer ts.Close()
	d := newTestDriver(t, ts.URL+"/chooser")
	defer d.Close()

	if r := d.Execute(&flow.TapOnStep{BaseStep: flow.BaseStep{StepType: flow.StepTapOn}, Selector: flow.Selector{ID: "pick"}}); !r.Success {
		t.Fatalf("tap: %v", r.Error)
	}
	time.Sleep(200 * time.Millisecond)
	if got := pageText(t, d, "state"); got == "cancelled" {
		t.Fatalf("the chooser was cancelled")
	}
	f := tempUpload(t, "doc.pdf")
	r := d.Execute(&flow.UploadFileStep{BaseStep: flow.BaseStep{StepType: flow.StepUploadFile}, Path: f})
	if !r.Success || !strings.Contains(r.Message, "open file chooser") {
		t.Fatalf("uploadFile: %v %s", r.Error, r.Message)
	}
	waitText(t, d, "state", "picked doc.pdf")
}

// A label holding a hidden input gets the files directly.
func TestUploadFileThroughLabel(t *testing.T) {
	ts := laneFixesServer()
	defer ts.Close()
	d := newTestDriver(t, ts.URL+"/chooser")
	defer d.Close()

	f := tempUpload(t, "me.jpg")
	r := d.Execute(&flow.UploadFileStep{BaseStep: flow.BaseStep{StepType: flow.StepUploadFile}, Selector: flow.Selector{ID: "lbl"}, Path: f})
	if !r.Success {
		t.Fatalf("uploadFile: %v %s", r.Error, r.Message)
	}
	waitText(t, d, "state", "picked me.jpg")
}

// A control that opens no chooser fails within the step's timeout.
func TestUploadFileNoChooserFails(t *testing.T) {
	ts := laneFixesServer()
	defer ts.Close()
	d := newTestDriver(t, ts.URL+"/click")
	defer d.Close()

	f := tempUpload(t, "a.txt")
	r := d.Execute(&flow.UploadFileStep{BaseStep: flow.BaseStep{StepType: flow.StepUploadFile, TimeoutMs: 500}, Selector: flow.Selector{ID: "pad"}, Path: f})
	if r.Success || !strings.Contains(r.Error.Error(), "opened no file chooser") {
		t.Fatalf("uploadFile = %+v", r)
	}
}

// centerElement leaves the element in the middle of the viewport.
func TestScrollUntilVisibleCentersElement(t *testing.T) {
	ts := laneFixesServer()
	defer ts.Close()
	d := newTestDriver(t, ts.URL+"/long")
	defer d.Close()

	r := d.Execute(&flow.ScrollUntilVisibleStep{BaseStep: flow.BaseStep{StepType: flow.StepScrollUntilVisible}, Element: flow.Selector{ID: "far"}, CenterElement: true})
	if !r.Success || r.Element == nil {
		t.Fatalf("scrollUntilVisible: %v %s", r.Error, r.Message)
	}
	mid := r.Element.Bounds.Y + r.Element.Bounds.Height/2
	if mid < 768/2-10 || mid > 768/2+10 {
		t.Errorf("element centre at y %d, want about %d", mid, 768/2)
	}
}

func TestParseCSSPoint(t *testing.T) {
	for p, want := range map[string][2]float64{
		"120.5, 88.25": {120.5, 88.25},
		"10, 20.5":     {10, 20.5},
		"10, 20":       {10, 20},
		"50%, 50%":     {512, 384},
	} {
		x, y, err := parseCSSPoint(p, 1024, 768)
		if err != nil || x != want[0] || y != want[1] {
			t.Errorf("parseCSSPoint(%q) = %v, %v, %v", p, x, y, err)
		}
	}
	for _, p := range []string{"2000.5, 1", "a.5, 1", "1.5"} {
		if _, _, err := parseCSSPoint(p, 1024, 768); err == nil {
			t.Errorf("parseCSSPoint(%q) accepted", p)
		}
	}
}

// role + text finds a button whose name only contains the text, or matches
// it in another case; an exact name still wins.
func TestRoleWithPartialName(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!DOCTYPE html><html><body>
			<button id="long">Sign in to TeamStation</button>
			<button id="exact">Sign in</button>
			<button id="caps">CONTINUE</button>
		</body></html>`)
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	d := newTestDriver(t, ts.URL)
	defer d.Close()

	for text, wantID := range map[string]string{"Sign in": "exact", "teamstation": "long", "Continue": "caps"} {
		elem, _, err := d.findByRole(flow.Selector{Role: "button", Text: text})
		if err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		if id := elem.MustAttribute("id"); id == nil || *id != wantID {
			t.Errorf("%q found #%v, want #%s", text, id, wantID)
		}
	}
	if _, _, err := d.findByRole(flow.Selector{Role: "button", Text: "nowhere"}); err == nil {
		t.Error("a missing name was found")
	}
}
