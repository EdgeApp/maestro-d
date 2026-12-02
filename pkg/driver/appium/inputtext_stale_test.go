package appium

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

// fakeStaleServer is an XCUITest server whose element "old" went stale:
// typing into it answers "stale element reference". focused is the id a
// hasKeyboardFocus query finds ("" finds nothing). It records each typing
// request: an element's /value path, or the mobile: script.
func fakeStaleServer(t *testing.T, focused string) (*httptest.Server, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var typed []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/element/old/value"):
			w.WriteHeader(http.StatusNotFound)
			writeJSON(w, map[string]interface{}{"value": map[string]interface{}{"error": "stale element reference",
				"message": "The previously found element \"TextField\" is not present in the current view anymore"}})
			return
		case strings.HasSuffix(p, "/value"):
			mu.Lock()
			typed = append(typed, p)
			mu.Unlock()
		case strings.HasSuffix(p, "/execute/sync"):
			var body struct {
				Script string `json:"script"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			typed = append(typed, body.Script)
			mu.Unlock()
		case strings.HasSuffix(p, "/element") && r.Method == http.MethodPost:
			if focused == "" {
				w.WriteHeader(http.StatusNotFound)
				writeJSON(w, map[string]interface{}{"value": map[string]interface{}{"error": "no such element", "message": "none"}})
				return
			}
			writeJSON(w, map[string]interface{}{"value": map[string]interface{}{w3cElementKey: focused}})
			return
		case strings.HasSuffix(p, "/attribute/hasKeyboardFocus"):
			writeJSON(w, map[string]interface{}{"value": "true"})
			return
		}
		writeJSON(w, map[string]interface{}{"value": nil})
	}))
	t.Cleanup(server.Close)
	return server, &typed
}

func TestInputTextIOSRetriesStaleElement(t *testing.T) {
	server, typed := fakeStaleServer(t, "fresh")
	d := createTestAppiumDriver(server)
	d.platform, d.client.platform = "ios", "ios"
	d.lastTappedElementID = "old"
	r := d.inputText(&flow.InputTextStep{Text: "hello"})
	if !r.Success {
		t.Fatalf("inputText failed: %v", r.Error)
	}
	if len(*typed) != 1 || !strings.HasSuffix((*typed)[0], "/element/fresh/value") {
		t.Fatalf("typed = %v, want one retry into the re-found element", *typed)
	}
	if d.lastTappedElementID != "" {
		t.Errorf("the stale id is still remembered: %q", d.lastTappedElementID)
	}
}

func TestInputTextIOSStaleWithNoFocusTypesKeys(t *testing.T) {
	server, typed := fakeStaleServer(t, "")
	d := createTestAppiumDriver(server)
	d.platform, d.client.platform = "ios", "ios"
	d.lastTappedElementID = "old"
	r := d.inputText(&flow.InputTextStep{Text: "hello"})
	if !r.Success {
		t.Fatalf("inputText failed: %v", r.Error)
	}
	if len(*typed) != 1 || (*typed)[0] != "mobile: keys" {
		t.Fatalf("typed = %v, want mobile: keys", *typed)
	}
}

func TestInputTextIOSStaleTwiceTypesKeys(t *testing.T) {
	server, typed := fakeStaleServer(t, "old") // the focused query finds the stale id again
	d := createTestAppiumDriver(server)
	d.platform, d.client.platform = "ios", "ios"
	d.lastTappedElementID = "old"
	if r := d.inputText(&flow.InputTextStep{Text: "hello"}); !r.Success {
		t.Fatalf("inputText failed: %v", r.Error)
	}
	if len(*typed) != 1 || (*typed)[0] != "mobile: keys" {
		t.Fatalf("typed = %v, want mobile: keys", *typed)
	}
}

func TestIsStaleElement(t *testing.T) {
	for err, want := range map[error]bool{
		nil: false,
		errString("stale element reference: The previously found element is not present in the current view anymore"): true,
		errString("no such element: none"): false,
	} {
		if got := isStaleElement(err); got != want {
			t.Errorf("isStaleElement(%v) = %v", err, got)
		}
	}
}

type errString string

func (e errString) Error() string { return string(e) }
