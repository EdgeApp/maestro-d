package wda

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const (
	testApp = "app.example.test"

	appSource = `<?xml version="1.0" encoding="UTF-8"?>
<XCUIElementTypeApplication type="XCUIElementTypeApplication" name="Example" visible="true" x="0" y="0" width="393" height="852" bundleId="app.example.test">
  <XCUIElementTypeButton type="XCUIElementTypeButton" name="Send" label="Send" visible="true" x="10" y="10" width="50" height="40"/>
</XCUIElementTypeApplication>`

	// SpringBoard with nothing visible but its status bar: WDA's wrong guess.
	statusBarOnlySource = `<?xml version="1.0" encoding="UTF-8"?>
<XCUIElementTypeApplication type="XCUIElementTypeApplication" name=" " visible="true" x="0" y="0" width="393" height="852" bundleId="com.apple.springboard">
  <XCUIElementTypeWindow type="XCUIElementTypeWindow" visible="false" x="0" y="0" width="393" height="852">
    <XCUIElementTypeOther type="XCUIElementTypeOther" name="jindo-container-view:1" visible="false" x="134" y="11" width="125" height="37"/>
  </XCUIElementTypeWindow>
  <XCUIElementTypeWindow type="XCUIElementTypeWindow" visible="false" x="0" y="0" width="393" height="852">
    <XCUIElementTypeStatusBar type="XCUIElementTypeStatusBar" visible="true" x="0" y="0" width="393" height="54">
      <XCUIElementTypeOther type="XCUIElementTypeOther" visible="true" x="0" y="0" width="393" height="54">
        <XCUIElementTypeStaticText type="XCUIElementTypeStaticText" name="9:03 AM" visible="true" x="20" y="10" width="60" height="20"/>
      </XCUIElementTypeOther>
    </XCUIElementTypeStatusBar>
  </XCUIElementTypeWindow>
</XCUIElementTypeApplication>`

	// SpringBoard really in front: a permission alert over the app.
	alertSource = `<?xml version="1.0" encoding="UTF-8"?>
<XCUIElementTypeApplication type="XCUIElementTypeApplication" name=" " visible="true" x="0" y="0" width="393" height="852" bundleId="com.apple.springboard">
  <XCUIElementTypeWindow type="XCUIElementTypeWindow" visible="true" x="0" y="0" width="393" height="852">
    <XCUIElementTypeAlert type="XCUIElementTypeAlert" name="Example Would Like to Send You Notifications" visible="true" x="36" y="331" width="321" height="215">
      <XCUIElementTypeButton type="XCUIElementTypeButton" name="Allow" label="Allow" visible="true" x="200" y="481" width="141" height="49"/>
    </XCUIElementTypeAlert>
  </XCUIElementTypeWindow>
  <XCUIElementTypeStatusBar type="XCUIElementTypeStatusBar" visible="true" x="0" y="0" width="393" height="54"/>
</XCUIElementTypeApplication>`
)

// fakeWDA answers /source as WDA would: the app's tree while
// defaultActiveApplication names it, else the next of its guesses (the last
// one repeating). It records every request.
type fakeWDA struct {
	mu       sync.Mutex
	guesses  []string
	state    int
	setting  string
	sources  int
	states   int
	settings []string
}

func (f *fakeWDA) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case strings.HasSuffix(r.URL.Path, "/source"):
		f.sources++
		src := appSource
		if f.setting == "" || f.setting == defaultActiveApplicationAuto {
			src = f.guesses[0]
			if len(f.guesses) > 1 {
				f.guesses = f.guesses[1:]
			}
		}
		jsonResponse(w, map[string]interface{}{"value": src})
	case strings.HasSuffix(r.URL.Path, "/wda/apps/state"):
		f.states++
		jsonResponse(w, map[string]interface{}{"value": f.state})
	case strings.HasSuffix(r.URL.Path, "/appium/settings"):
		var body struct {
			Settings map[string]interface{} `json:"settings"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if v, ok := body.Settings[defaultActiveApplicationSetting].(string); ok {
			f.setting = v
			f.settings = append(f.settings, v)
		}
		jsonResponse(w, map[string]interface{}{"value": nil})
	default:
		jsonResponse(w, map[string]interface{}{"value": nil})
	}
}

func newFakeWDADriver(t *testing.T, f *fakeWDA) *Driver {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(server.Close)
	return createTestDriver(server)
}

func TestSourceAppRootCostsNoExtraRequest(t *testing.T) {
	f := &fakeWDA{guesses: []string{appSource}, state: 4}
	d := newFakeWDADriver(t, f)
	d.SetExpectedApp(testApp)

	got, err := d.Hierarchy()
	if err != nil {
		t.Fatal(err)
	}
	if rootBundleID(string(got)) != testApp {
		t.Fatalf("root = %q, want %s", rootBundleID(string(got)), testApp)
	}
	if f.sources != 1 || f.states != 0 || len(f.settings) != 0 {
		t.Fatalf("requests: sources=%d states=%d settings=%v, want 1, 0, none", f.sources, f.states, f.settings)
	}
}

func TestSourceSpringBoardGuessReadsAppOnce(t *testing.T) {
	f := &fakeWDA{guesses: []string{statusBarOnlySource}, state: 4}
	d := newFakeWDADriver(t, f)
	d.SetExpectedApp(testApp)

	got, err := d.Hierarchy()
	if err != nil {
		t.Fatal(err)
	}
	if rootBundleID(string(got)) != testApp {
		t.Fatalf("root = %q, want %s", rootBundleID(string(got)), testApp)
	}
	if f.sources != 2 || f.states != 1 {
		t.Fatalf("requests: sources=%d states=%d, want 2 and 1", f.sources, f.states)
	}
	// The setting is sent once for the read and then put back to auto, so a
	// later system alert is not hidden.
	if want := []string{testApp, defaultActiveApplicationAuto}; strings.Join(f.settings, ",") != strings.Join(want, ",") {
		t.Fatalf("settings = %v, want %v", f.settings, want)
	}
}

func TestSourceSpringBoardAlertIsKept(t *testing.T) {
	f := &fakeWDA{guesses: []string{alertSource}, state: 4}
	d := newFakeWDADriver(t, f)
	d.SetExpectedApp(testApp)

	got, err := d.Hierarchy()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != alertSource {
		t.Fatalf("got a different tree; want the SpringBoard alert")
	}
	if f.sources != 1 || f.states != 0 || len(f.settings) != 0 {
		t.Fatalf("requests: sources=%d states=%d settings=%v, want 1, 0, none", f.sources, f.states, f.settings)
	}
}

func TestSourceSpringBoardAppNotInFront(t *testing.T) {
	f := &fakeWDA{guesses: []string{statusBarOnlySource}, state: 3}
	d := newFakeWDADriver(t, f)
	d.SetExpectedApp(testApp)

	got, err := d.Hierarchy()
	if err != nil {
		t.Fatal(err)
	}
	if rootBundleID(string(got)) != springboardBundleID {
		t.Fatalf("root = %q, want SpringBoard", rootBundleID(string(got)))
	}
	if f.sources != 1 || f.states != 1 || len(f.settings) != 0 {
		t.Fatalf("requests: sources=%d states=%d settings=%v, want 1, 1, none", f.sources, f.states, f.settings)
	}
}

func TestSourceNoKnownAppKeepsSpringBoard(t *testing.T) {
	f := &fakeWDA{guesses: []string{statusBarOnlySource}, state: 4}
	d := newFakeWDADriver(t, f)

	got, err := d.Hierarchy()
	if err != nil {
		t.Fatal(err)
	}
	if rootBundleID(string(got)) != springboardBundleID {
		t.Fatalf("root = %q, want SpringBoard", rootBundleID(string(got)))
	}
	if f.sources != 1 || f.states != 0 {
		t.Fatalf("requests: sources=%d states=%d, want 1 and 0", f.sources, f.states)
	}
}

// An attach with no appId learns the app from an earlier read.
func TestSourceUsesLastSeenApp(t *testing.T) {
	f := &fakeWDA{guesses: []string{appSource, statusBarOnlySource}, state: 4}
	d := newFakeWDADriver(t, f)

	if _, err := d.Hierarchy(); err != nil {
		t.Fatal(err)
	}
	got, err := d.Hierarchy()
	if err != nil {
		t.Fatal(err)
	}
	if rootBundleID(string(got)) != testApp {
		t.Fatalf("root = %q, want %s", rootBundleID(string(got)), testApp)
	}
}

// When WDA still answers SpringBoard with the app named, the first tree is
// returned (and the mismatch logged).
func TestSourceStillSpringBoardReturnsFirstRead(t *testing.T) {
	f := &fakeWDA{guesses: []string{statusBarOnlySource}, state: 4}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/source") {
			f.mu.Lock()
			f.sources++
			f.mu.Unlock()
			jsonResponse(w, map[string]interface{}{"value": statusBarOnlySource})
			return
		}
		f.handler(w, r)
	}))
	t.Cleanup(server.Close)
	d := createTestDriver(server)
	d.SetExpectedApp(testApp)

	got, err := d.Hierarchy()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != statusBarOnlySource {
		t.Fatalf("want the first SpringBoard read")
	}
	if f.sources != 2 || f.settings[len(f.settings)-1] != defaultActiveApplicationAuto {
		t.Fatalf("sources=%d settings=%v, want 2 reads and the setting restored", f.sources, f.settings)
	}
}

func TestTargetAppPrefersExpected(t *testing.T) {
	d := &Driver{}
	d.SetExpectedApp("")
	if d.targetApp() != "" {
		t.Fatalf("empty id should be ignored")
	}
	d.noteSeenApp("app.seen")
	if d.targetApp() != "app.seen" {
		t.Fatalf("targetApp = %q, want the seen app", d.targetApp())
	}
	d.SetExpectedApp(testApp)
	if d.targetApp() != testApp {
		t.Fatalf("targetApp = %q, want the expected app over the seen one", d.targetApp())
	}
}

func TestEnsureSessionSetsExpectedApp(t *testing.T) {
	f := &fakeWDA{guesses: []string{appSource}}
	d := newFakeWDADriver(t, f)
	if err := d.EnsureSession("app.flow"); err != nil {
		t.Fatal(err)
	}
	if d.targetApp() != "app.flow" {
		t.Fatalf("targetApp = %q, want app.flow", d.targetApp())
	}
}

func TestRootBundleIDSkipsAppiumAUT(t *testing.T) {
	src := `<AppiumAUT><XCUIElementTypeApplication bundleId="a.b"/></AppiumAUT>`
	if got := rootBundleID(src); got != "a.b" {
		t.Fatalf("rootBundleID = %q", got)
	}
	if got := rootBundleID("not xml"); got != "" {
		t.Fatalf("rootBundleID(garbage) = %q", got)
	}
}
