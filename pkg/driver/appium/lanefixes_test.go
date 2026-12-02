package appium

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

// recordingServer is an Appium server that records each request's path and
// body, answers the mobile: commands from mobile, and screenshots from
// frames in turn (the last one repeating).
type recordingServer struct {
	mu       sync.Mutex
	requests []recorded
	mobile   map[string]interface{}
	frames   [][]byte
	shot     int
}

type recorded struct {
	path   string
	script string
	body   map[string]interface{}
}

func (s *recordingServer) start(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		rec := recorded{path: r.URL.Path, body: body}
		if sc, ok := body["script"].(string); ok {
			rec.script = sc
		}
		s.mu.Lock()
		s.requests = append(s.requests, rec)
		var value interface{}
		switch {
		case rec.script != "":
			value = s.mobile[strings.TrimPrefix(rec.script, "mobile: ")]
		case strings.HasSuffix(r.URL.Path, "/screenshot") && len(s.frames) > 0:
			f := s.frames[min(s.shot, len(s.frames)-1)]
			s.shot++
			value = base64.StdEncoding.EncodeToString(f)
		}
		s.mu.Unlock()
		writeJSON(w, map[string]interface{}{"value": value})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (s *recordingServer) scripts() []recorded {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []recorded
	for _, r := range s.requests {
		if r.script != "" {
			out = append(out, r)
		}
	}
	return out
}

func (s *recordingServer) actions(t *testing.T) []map[string]interface{} {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.requests {
		if strings.HasSuffix(r.path, "/actions") {
			seq := r.body["actions"].([]interface{})[0].(map[string]interface{})["actions"].([]interface{})
			out := make([]map[string]interface{}, len(seq))
			for i, a := range seq {
				out[i] = a.(map[string]interface{})
			}
			return out
		}
	}
	t.Fatal("no /actions request")
	return nil
}

func scriptArgs(r recorded) map[string]interface{} {
	return r.body["args"].([]interface{})[0].(map[string]interface{})
}

func TestLaunchAppAndroidPassesArgumentsAsExtras(t *testing.T) {
	s := &recordingServer{}
	d := createTestAppiumDriver(s.start(t))
	d.client.sessionCaps = map[string]interface{}{"appium:appPackage": "com.example.app", "appium:appActivity": ".MainActivity"}
	r := d.launchApp(&flow.LaunchAppStep{Arguments: map[string]any{"serverUrl": "https://dev.example", "retries": 3, "big": float64(1 << 40), "ratio": 0.5, "debug": true}})
	if !r.Success {
		t.Fatalf("launchApp: %v", r.Error)
	}
	sc := s.scripts()
	if len(sc) != 1 || sc[0].script != "mobile: startActivity" {
		t.Fatalf("scripts = %+v, want one mobile: startActivity", sc)
	}
	a := scriptArgs(sc[0])
	if a["component"] != "com.example.app/.MainActivity" || a["stop"] != true || a["flags"] != "0x10200000" {
		t.Errorf("startActivity args = %v", a)
	}
	got, _ := json.Marshal(a["extras"])
	want := `[["l","big","1099511627776"],["z","debug","true"],["f","ratio","0.5"],["i","retries","3"],["s","serverUrl","https://dev.example"]]`
	if string(got) != want {
		t.Errorf("extras = %s, want %s", got, want)
	}
	if d.launchedAppID != "com.example.app" {
		t.Errorf("launchedAppID = %q", d.launchedAppID)
	}
}

// With no appActivity for the app, the driver activates it once and reads
// the activity in front; the next launch reuses what it found.
func TestLaunchAppAndroidFindsLauncherActivity(t *testing.T) {
	s := &recordingServer{mobile: map[string]interface{}{"getCurrentPackage": "com.other.app", "getCurrentActivity": "com.other.app.ui.Main"}}
	d := createTestAppiumDriver(s.start(t))
	step := func() *flow.LaunchAppStep {
		no := false
		return &flow.LaunchAppStep{AppID: "com.other.app", StopApp: &no, Arguments: map[string]any{"k": "v"}}
	}
	if r := d.launchApp(step()); !r.Success {
		t.Fatalf("launchApp: %v", r.Error)
	}
	if r := d.launchApp(step()); !r.Success {
		t.Fatalf("second launchApp: %v", r.Error)
	}
	var starts []string
	activates := 0
	for _, r := range s.requests {
		if strings.HasSuffix(r.path, "/activate_app") {
			activates++
		}
		if r.script == "mobile: startActivity" {
			starts = append(starts, scriptArgs(r)["component"].(string))
		}
	}
	if activates != 1 || len(starts) != 2 || starts[0] != "com.other.app/com.other.app.ui.Main" {
		t.Errorf("activates = %d, starts = %v", activates, starts)
	}
}

func TestLaunchAppAndroidLauncherUnknownFails(t *testing.T) {
	prev := launchPoll
	launchPoll = time.Millisecond
	defer func() { launchPoll = prev }()
	s := &recordingServer{mobile: map[string]interface{}{"getCurrentPackage": "com.android.launcher"}}
	d := createTestAppiumDriver(s.start(t))
	r := d.launchApp(&flow.LaunchAppStep{AppID: "com.x", Arguments: map[string]any{"k": "v"}})
	if r.Success || !strings.Contains(r.Message, "appium:appActivity") {
		t.Fatalf("launchApp = %+v", r)
	}
}

func TestLaunchAppIOSPassesArgumentsAndEnvironment(t *testing.T) {
	s := &recordingServer{}
	d := createTestAppiumDriver(s.start(t))
	d.platform, d.client.platform = "ios", "ios"
	r := d.launchApp(&flow.LaunchAppStep{AppID: "com.example.ios", Arguments: map[string]any{"mode": "e2e", "n": 2}, Environment: map[string]string{"TZ": "UTC"}})
	if !r.Success {
		t.Fatalf("launchApp: %v", r.Error)
	}
	sc := s.scripts()
	if len(sc) != 1 || sc[0].script != "mobile: launchApp" {
		t.Fatalf("scripts = %+v", sc)
	}
	a := scriptArgs(sc[0])
	args, _ := json.Marshal(a["arguments"])
	env, _ := json.Marshal(a["environment"])
	if a["bundleId"] != "com.example.ios" || string(args) != `["-mode","e2e","-n","2"]` || string(env) != `{"TZ":"UTC","mode":"e2e","n":"2"}` {
		t.Errorf("launchApp args = %v", a)
	}
}

// A launch with no arguments still activates the app.
func TestLaunchAppWithoutArgumentsActivates(t *testing.T) {
	s := &recordingServer{}
	d := createTestAppiumDriver(s.start(t))
	if r := d.launchApp(&flow.LaunchAppStep{}); !r.Success {
		t.Fatal(r.Error)
	}
	if len(s.scripts()) != 0 {
		t.Errorf("scripts = %+v", s.scripts())
	}
}

func TestComponentName(t *testing.T) {
	for act, want := range map[string]string{
		".Main":           "p.k/.Main",
		"Main":            "p.k/.Main",
		"p.k.ui.Main":     "p.k/p.k.ui.Main",
		"other/.Activity": "other/.Activity",
	} {
		if got := componentName("p.k", act); got != want {
			t.Errorf("componentName(%q) = %q, want %q", act, got, want)
		}
	}
}

func TestDragPathSendsPointerActions(t *testing.T) {
	s := &recordingServer{}
	d := createTestAppiumDriver(s.start(t))
	d.client.screenW, d.client.screenH = 1000, 2000
	r := d.DragPath(&flow.DragPathStep{Points: []string{"10%, 10%", "50%, 10%", "50%, 50%"}, DurationMs: 800, HoldDuration: 300})
	if !r.Success {
		t.Fatalf("dragPath: %v", r.Error)
	}
	acts := s.actions(t)
	types := make([]string, len(acts))
	for i, a := range acts {
		types[i] = a["type"].(string)
	}
	if strings.Join(types, ",") != "pointerMove,pointerDown,pause,pointerMove,pointerMove,pause,pointerUp" {
		t.Fatalf("actions = %v", types)
	}
	if acts[0]["x"] != 100.0 || acts[0]["y"] != 200.0 || acts[2]["duration"] != 300.0 || acts[4]["x"] != 500.0 || acts[4]["y"] != 1000.0 {
		t.Errorf("actions = %v", acts)
	}
	// The two legs share the 800 ms by length: 400 px, then 800 px.
	if acts[3]["duration"] != 267.0 || acts[4]["duration"] != 533.0 {
		t.Errorf("leg durations = %v, %v", acts[3]["duration"], acts[4]["duration"])
	}
}

func TestDragPathBadPointFails(t *testing.T) {
	s := &recordingServer{}
	d := createTestAppiumDriver(s.start(t))
	d.client.screenW, d.client.screenH = 1000, 2000
	if r := d.DragPath(&flow.DragPathStep{Points: []string{"10%, 10%", "nowhere"}}); r.Success {
		t.Fatal("a bad point succeeded")
	}
	d.client.screenW = 0
	if r := d.DragPath(&flow.DragPathStep{Points: []string{"1, 1", "2, 2"}}); r.Success {
		t.Fatal("an unknown screen size succeeded")
	}
}

// A swipe rests at its end before it lifts, so it does not fling.
func TestSwipeHoldsBeforeLifting(t *testing.T) {
	s := &recordingServer{}
	d := createTestAppiumDriver(s.start(t))
	if err := d.client.Swipe(500, 1500, 500, 500, 400); err != nil {
		t.Fatal(err)
	}
	acts := s.actions(t)
	n := len(acts)
	if acts[n-1]["type"] != "pointerUp" || acts[n-2]["type"] != "pause" || acts[n-2]["duration"] != float64(SwipeReleaseHoldMs) {
		t.Errorf("actions = %v", acts)
	}
}

func solidPNG(t *testing.T, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 20, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 20; x++ {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// The wait ends at the first two screenshots that match.
func TestWaitForAnimationToEndSettles(t *testing.T) {
	red, blue := solidPNG(t, color.RGBA{255, 0, 0, 255}), solidPNG(t, color.RGBA{0, 0, 255, 255})
	s := &recordingServer{frames: [][]byte{red, blue, red, red}}
	d := createTestAppiumDriver(s.start(t))
	r := d.waitForAnimationToEnd(&flow.WaitForAnimationToEndStep{BaseStep: flow.BaseStep{TimeoutMs: 5000}})
	if !r.Success || !strings.Contains(r.Message, "Animation ended") {
		t.Fatalf("result = %+v", r)
	}
	if s.shot != 4 {
		t.Errorf("screenshots = %d, want 4", s.shot)
	}
}
