package appium

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

// fakeAppium3 is an XCUITest server as Appium 3 answers: the JSONWP routes
// are gone ("unknown command"), and an element has no hasKeyboardFocus
// attribute. active is the element GET /element/active answers ("" for
// none); text is what every element's text reads. It records each request
// as "METHOD path" and the keys of every W3C key action.
type fakeAppium3 struct {
	mu       sync.Mutex
	requests []string
	keys     []string
}

func (f *fakeAppium3) record(r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
}

func (f *fakeAppium3) count(substr string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if strings.Contains(r, substr) {
			n++
		}
	}
	return n
}

func newFakeAppium3(t *testing.T, active, text string) (*fakeAppium3, *httptest.Server) {
	t.Helper()
	f := &fakeAppium3{}
	unknown := func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusNotFound)
		writeJSON(w, map[string]interface{}{"value": map[string]interface{}{"error": "unknown command",
			"message": "The requested resource could not be found, or a request was received using an HTTP method that is not supported by the mapped resource."}})
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/element/active"):
			if r.Method != http.MethodGet {
				unknown(w)
				return
			}
			if active == "" {
				w.WriteHeader(http.StatusNotFound)
				writeJSON(w, map[string]interface{}{"value": map[string]interface{}{"error": "no such element", "message": "none has focus"}})
				return
			}
			writeJSON(w, map[string]interface{}{"value": map[string]interface{}{w3cElementKey: active}})
		case strings.Contains(p, "/appium/device/press_keycode"):
			unknown(w)
		case strings.HasSuffix(p, "/attribute/hasKeyboardFocus"):
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(w, map[string]interface{}{"value": map[string]interface{}{"error": "unknown error",
				"message": "The attribute 'hasKeyboardFocus' is unknown. Valid attribute names are: (...)"}})
		case strings.HasSuffix(p, "/text"):
			writeJSON(w, map[string]interface{}{"value": text})
		case strings.HasSuffix(p, "/actions"):
			var body struct {
				Actions []struct {
					Actions []struct {
						Type  string `json:"type"`
						Value string `json:"value"`
					} `json:"actions"`
				} `json:"actions"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.mu.Lock()
			for _, seq := range body.Actions {
				for _, a := range seq.Actions {
					if a.Type == "keyDown" {
						f.keys = append(f.keys, a.Value)
					}
				}
			}
			f.mu.Unlock()
			writeJSON(w, map[string]interface{}{"value": nil})
		default:
			writeJSON(w, map[string]interface{}{"value": nil})
		}
	}))
	t.Cleanup(server.Close)
	return f, server
}

func iosDriver(server *httptest.Server) *Driver {
	d := createTestAppiumDriver(server)
	d.platform, d.client.platform = "ios", "ios"
	return d
}

func TestGetActiveElementAsksW3CGet(t *testing.T) {
	f, server := newFakeAppium3(t, "focused", "")
	d := iosDriver(server)
	id, err := d.client.GetActiveElement()
	if err != nil || id != "focused" {
		t.Fatalf("GetActiveElement = %q, %v; want focused", id, err)
	}
	if n := f.count("POST /session/test-session/element/active"); n != 0 {
		t.Errorf("asked the JSONWP POST %d times after the GET answered", n)
	}
}

func TestGetActiveElementFallsBackToPostOnAnOldServer(t *testing.T) {
	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/element/active") {
			methods = append(methods, r.Method)
			if r.Method == http.MethodGet {
				w.WriteHeader(http.StatusNotFound)
				writeJSON(w, map[string]interface{}{"value": map[string]interface{}{"error": "unknown method", "message": "GET not supported"}})
				return
			}
			writeJSON(w, map[string]interface{}{"value": map[string]interface{}{w3cElementKey: "legacy"}})
			return
		}
		writeJSON(w, map[string]interface{}{"value": nil})
	}))
	defer server.Close()
	d := createTestAppiumDriver(server)
	id, err := d.client.GetActiveElement()
	if err != nil || id != "legacy" {
		t.Fatalf("GetActiveElement = %q, %v; want legacy", id, err)
	}
	if strings.Join(methods, ",") != "GET,POST" {
		t.Errorf("methods = %v, want GET then POST", methods)
	}
}

func TestGetActiveElementNoFocusIsNotRetriedAsPost(t *testing.T) {
	f, server := newFakeAppium3(t, "", "")
	d := iosDriver(server)
	if _, err := d.client.GetActiveElement(); err == nil {
		t.Fatal("GetActiveElement found an element where none has focus")
	}
	if n := f.count("POST /session/test-session/element/active"); n != 0 {
		t.Errorf("a plain no-such-element answer was retried as POST %d times", n)
	}
}

func TestEraseTextIOSClearsTheActiveElementOnAppium3(t *testing.T) {
	f, server := newFakeAppium3(t, "field", "abc")
	d := iosDriver(server)
	r := d.eraseText(&flow.EraseTextStep{Characters: 80})
	if !r.Success {
		t.Fatalf("eraseText failed: %v", r.Error)
	}
	if f.count("POST /session/test-session/element/field/clear") != 1 {
		t.Errorf("requests = %v, want one clear of the active field", f.requests)
	}
	if n := f.count("press_keycode"); n != 0 {
		t.Errorf("pressed Android key codes %d times on iOS", n)
	}
}

func TestEraseTextIOSClearsTheTappedFieldWhenNoneIsActive(t *testing.T) {
	f, server := newFakeAppium3(t, "", "abc")
	d := iosDriver(server)
	d.lastTappedElementID = "tapped"
	r := d.eraseText(&flow.EraseTextStep{Characters: 80})
	if !r.Success {
		t.Fatalf("eraseText failed: %v", r.Error)
	}
	if f.count("POST /session/test-session/element/tapped/clear") != 1 {
		t.Errorf("requests = %v, want one clear of the tapped field", f.requests)
	}
}

func TestEraseTextIOSTypesDeleteKeysInOneRequest(t *testing.T) {
	f, server := newFakeAppium3(t, "", "")
	d := iosDriver(server)
	r := d.eraseText(&flow.EraseTextStep{Characters: 5})
	if !r.Success {
		t.Fatalf("eraseText failed: %v", r.Error)
	}
	if n := f.count("press_keycode"); n != 0 {
		t.Errorf("pressed Android key codes %d times on iOS", n)
	}
	if f.count("/actions") != 1 || strings.Join(f.keys, "") != strings.Repeat("\b", 5) {
		t.Errorf("key actions = %q in %d requests, want five deletes in one", f.keys, f.count("/actions"))
	}
}

func TestWaitForKeyboardFocusStopsWhenTheAttributeIsUnknown(t *testing.T) {
	f, server := newFakeAppium3(t, "", "")
	d := iosDriver(server)
	d.waitForKeyboardFocus("field")
	if n := f.count("/attribute/hasKeyboardFocus"); n != 1 {
		t.Errorf("asked for hasKeyboardFocus %d times, want once", n)
	}
}

func TestIsUnknownAttribute(t *testing.T) {
	for err, want := range map[error]bool{
		nil: false,
		errString("unknown error: The attribute 'hasKeyboardFocus' is unknown. Valid attribute names are: (...)"): true,
		errString("stale element reference: gone"): false,
	} {
		if got := isUnknownAttribute(err); got != want {
			t.Errorf("isUnknownAttribute(%v) = %v", err, got)
		}
	}
}

// A Device Farm sign-in form: the screen's title and the form's button both
// read "Sign in", the title first. A label predicate finds the title.
const signInFormSource = `<?xml version="1.0" encoding="UTF-8"?>
<AppiumAUT>
  <XCUIElementTypeApplication type="XCUIElementTypeApplication" name="App" label="App" enabled="true" visible="true" x="0" y="0" width="390" height="844">
    <XCUIElementTypeStaticText type="XCUIElementTypeStaticText" value="Sign in" name="Sign in" label="Sign in" enabled="true" visible="true" x="60" y="59" width="59" height="24"/>
    <XCUIElementTypeSecureTextField type="XCUIElementTypeSecureTextField" name="login-password" label="Password" enabled="true" visible="true" x="34" y="430" width="322" height="47"/>
    <XCUIElementTypeButton type="XCUIElementTypeButton" name="settings-pill-button" label="Sign in" enabled="true" visible="true" x="33" y="500" width="324" height="49"/>
    <XCUIElementTypeButton type="XCUIElementTypeButton" name="settings-pill-button" label="Use a sign-in code" enabled="true" visible="true" x="33" y="580" width="324" height="49"/>
  </XCUIElementTypeApplication>
</AppiumAUT>`

func TestTapOnIDAndTextTakesTheElementWithBoth(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/source"):
			writeJSON(w, map[string]interface{}{"value": signInFormSource})
		case strings.HasSuffix(p, "/element") && r.Method == http.MethodPost:
			// Every text predicate finds the title first.
			writeJSON(w, map[string]interface{}{"value": map[string]interface{}{w3cElementKey: "title"}})
		case strings.HasSuffix(p, "/element/title/rect"):
			writeJSON(w, map[string]interface{}{"value": map[string]interface{}{"x": 60, "y": 59, "width": 59, "height": 24}})
		default:
			writeJSON(w, map[string]interface{}{"value": nil})
		}
	}))
	defer server.Close()
	d := iosDriver(server)
	info, err := d.findElementForTap(flow.Selector{ID: "settings-pill-button", Text: "Sign in"}, time.Second)
	if err != nil {
		t.Fatalf("findElementForTap: %v", err)
	}
	if info.Bounds.Y != 500 {
		t.Errorf("tapped the element at y=%d, want the Sign in button at y=500", info.Bounds.Y)
	}
	// A text alone still goes the fast way.
	alone, err := d.findElementForTap(flow.Selector{Text: "Sign in"}, time.Second)
	if err != nil || alone.ID != "title" {
		t.Errorf("text alone found %+v, %v; want the predicate's element", alone, err)
	}
}
