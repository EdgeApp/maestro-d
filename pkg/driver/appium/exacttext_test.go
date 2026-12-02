package appium

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

// fakeElement is one element on a fake Android screen, in page order.
type fakeElement struct {
	id        string
	text      string
	desc      string
	clickable bool
	bounds    core.Bounds
}

// fakeUiAutomator answers -android uiautomator finds the way UiAutomator does
// (the first element in page order that matches), the rects of what it found,
// and the page source given.
type fakeUiAutomator struct {
	elements []fakeElement
	source   string
	queries  []string
}

var uiSelectorRe = regexp.MustCompile(`^new UiSelector\(\)\.(\w+)\("((?:[^"\\]|\\.)*)"\)(\.clickable\(true\))?$`)

func (f *fakeUiAutomator) find(t *testing.T, query string) string {
	m := uiSelectorRe.FindStringSubmatch(query)
	if m == nil {
		t.Fatalf("the fake does not read the query %q", query)
	}
	method, arg, clickableOnly := m[1], strings.ReplaceAll(m[2], `\"`, `"`), m[3] != ""
	matches := func(value string) bool {
		switch method {
		case "text", "description":
			return value == arg
		case "textContains", "descriptionContains":
			return strings.Contains(value, arg)
		case "textMatches", "descriptionMatches":
			// Java's matches(): the whole value.
			return regexp.MustCompile(`^(?:` + arg + `)$`).MatchString(value)
		}
		t.Fatalf("the fake does not know %s", method)
		return false
	}
	for _, e := range f.elements {
		value := e.text
		if strings.HasPrefix(method, "description") {
			value = e.desc
		}
		if (!clickableOnly || e.clickable) && matches(value) {
			return e.id
		}
	}
	return ""
}

func (f *fakeUiAutomator) start(t *testing.T) *Driver {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		switch {
		case strings.HasSuffix(path, "/element") && r.Method == "POST":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.queries = append(f.queries, body["value"])
			if id := f.find(t, body["value"]); id != "" {
				writeJSON(w, map[string]interface{}{"value": map[string]interface{}{w3cElementKey: id}})
				return
			}
			writeJSON(w, map[string]interface{}{"value": map[string]interface{}{"error": "no such element"}})
		case strings.HasSuffix(path, "/rect"):
			for _, e := range f.elements {
				if strings.Contains(path, "/element/"+e.id+"/") {
					writeJSON(w, map[string]interface{}{"value": map[string]interface{}{
						"x": e.bounds.X, "y": e.bounds.Y, "width": e.bounds.Width, "height": e.bounds.Height,
					}})
					return
				}
			}
			t.Errorf("rect of an element the fake never gave: %s", path)
			writeJSON(w, map[string]interface{}{"value": map[string]interface{}{"error": "no such element"}})
		case strings.HasSuffix(path, "/source"):
			writeJSON(w, map[string]interface{}{"value": f.source})
		case strings.HasSuffix(path, "/displayed"):
			writeJSON(w, map[string]interface{}{"value": true})
		default:
			writeJSON(w, map[string]interface{}{"value": ""})
		}
	}))
	t.Cleanup(srv.Close)
	return createTestAppiumDriver(srv)
}

var (
	undoBounds = core.Bounds{X: 0, Y: 100, Width: 300, Height: 80}
	ballBounds = core.Bounds{X: 400, Y: 100, Width: 300, Height: 80}
)

// The scoring screen's two buttons: "Undo Ball" first in page order, and the
// pressable whose text reads exactly BALL.
const ballSource = `<?xml version="1.0" encoding="UTF-8"?>
<hierarchy rotation="0">
  <android.widget.FrameLayout bounds="[0,0][1080,2340]">
    <android.view.ViewGroup content-desc="Undo Ball" clickable="true" bounds="[0,100][300,180]">
      <android.widget.TextView text="Undo" bounds="[10,110][290,170]"/>
    </android.view.ViewGroup>
    <android.view.ViewGroup clickable="true" bounds="[400,100][700,180]">
      <android.widget.TextView text="BALL" bounds="[410,110][690,170]"/>
    </android.view.ViewGroup>
  </android.widget.FrameLayout>
</hierarchy>`

// tapOn: BALL with a clickable "Undo Ball" ahead of it taps BALL. The
// case-insensitive contains query on descriptions found "Undo Ball" before
// the exact text, which sits in a pressable that is not clickable itself, was
// ever asked for.
func TestAppiumTapOnPrefersAnExactTextOverAClickableContainsMatch(t *testing.T) {
	f := &fakeUiAutomator{
		elements: []fakeElement{
			{id: "undo", desc: "Undo Ball", clickable: true, bounds: undoBounds},
			{id: "undo-text", text: "Undo"},
			{id: "ball-text", text: "BALL"},
		},
		source: ballSource,
	}
	d := f.start(t)
	info, err := d.findElementForTap(flow.Selector{Text: "BALL"}, time.Second)
	if err != nil {
		t.Fatalf("findElementForTap: %v", err)
	}
	if info.Bounds != ballBounds {
		t.Errorf("tap lands on %+v, want BALL's pressable %+v (queries: %q)", info.Bounds, ballBounds, f.queries)
	}
}

// Every tier, best first: as written, in any case, inside a longer text as
// written, inside one in any case. A clickable element at a worse tier never
// beats one at a better tier.
func TestAppiumTapOnRanksExactThenAnyCaseThenContains(t *testing.T) {
	cases := []struct {
		name     string
		elements []fakeElement
		want     string
	}{
		{"exact description over contains text", []fakeElement{
			{id: "undo", text: "Undo BALL", clickable: true},
			{id: "ball", desc: "BALL", clickable: true},
		}, "ball"},
		{"exact in any case over contains as written", []fakeElement{
			{id: "undo", text: "Undo BALL", clickable: true},
			{id: "ball", text: "Ball", clickable: true},
		}, "ball"},
		{"exact as written over exact in any case", []fakeElement{
			{id: "lower", text: "ball", clickable: true},
			{id: "upper", text: "BALL", clickable: true},
		}, "upper"},
		{"contains as written over contains in any case", []fakeElement{
			{id: "lower", desc: "undo ball", clickable: true},
			{id: "upper", desc: "Undo BALL", clickable: true},
		}, "upper"},
		{"contains in any case when nothing else matches", []fakeElement{
			{id: "other", text: "Strike", clickable: true},
			{id: "undo", desc: "Undo Ball", clickable: true},
		}, "undo"},
		{"clickable first within a tier", []fakeElement{
			{id: "label", text: "BALL"},
			{id: "button", desc: "BALL", clickable: true},
		}, "button"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for i := range c.elements {
				c.elements[i].bounds = core.Bounds{X: i * 100, Y: 0, Width: 50, Height: 50}
			}
			f := &fakeUiAutomator{elements: c.elements}
			d := f.start(t)
			info, err := d.findElementForTap(flow.Selector{Text: "BALL"}, time.Second)
			if err != nil {
				t.Fatalf("findElementForTap: %v", err)
			}
			if info.ID != c.want {
				t.Errorf("found %q, want %q (queries: %q)", info.ID, c.want, f.queries)
			}
		})
	}
}

// assertVisible and the other finds rank the same way: an exact description
// is found before a text that only contains the selector's.
func TestAppiumFindPrefersAnExactDescriptionOverAContainsText(t *testing.T) {
	f := &fakeUiAutomator{elements: []fakeElement{
		{id: "undo", text: "Undo BALL"},
		{id: "ball", desc: "BALL"},
	}}
	d := f.start(t)
	info, err := d.findElementDirect(flow.Selector{Text: "BALL"})
	if err != nil {
		t.Fatalf("findElementDirect: %v", err)
	}
	if info.ID != "ball" {
		t.Errorf("found %q, want ball (queries: %q)", info.ID, f.queries)
	}
}

// Page source, which a tap falls back to and an id, a state or a regex goes
// through, keeps only the best matches before it picks the deepest.
func TestBestTextMatches(t *testing.T) {
	elements, platform, err := ParsePageSource(ballSource)
	if err != nil {
		t.Fatal(err)
	}
	got := BestTextMatches(FilterBySelector(elements, flow.Selector{Text: "BALL"}, platform), "BALL", platform)
	if len(got) != 1 || got[0].Text != "BALL" {
		t.Fatalf("best matches = %d elements, want the BALL text alone", len(got))
	}
	if clickable := GetClickableElement(got[0]); clickable.Bounds != ballBounds {
		t.Errorf("clickable parent at %+v, want %+v", clickable.Bounds, ballBounds)
	}
	info, err := (&fakeUiAutomator{source: ballSource}).start(t).findElementByPageSource(flow.Selector{Text: "BALL"})
	if err != nil {
		t.Fatal(err)
	}
	if info.Bounds != ballBounds {
		t.Errorf("page source taps %+v, want %+v", info.Bounds, ballBounds)
	}

	for _, c := range []struct {
		pattern string
		texts   []string
		want    int
	}{
		{"BALL", []string{"BALL"}, 4},
		{"BALL", []string{"Ball"}, 3},
		{"BALL", []string{"Undo BALL"}, 2},
		{"BALL", []string{"Undo Ball"}, 1},
		{"BALL", []string{"Strike"}, 0},
		{"BALL", []string{"Undo Ball", "BALL"}, 4},
		{"Two words", []string{"Two\nwords"}, 4},
	} {
		if got := textMatchRank(c.pattern, c.texts...); got != c.want {
			t.Errorf("textMatchRank(%q, %q) = %d, want %d", c.pattern, c.texts, got, c.want)
		}
	}

	// A regex and an index keep every match: the regex decides itself, and an
	// index counts them all.
	all := FilterBySelector(elements, flow.Selector{Text: "(?i).*ball.*"}, platform)
	if kept := BestTextMatches(all, "(?i).*ball.*", platform); len(kept) != len(all) {
		t.Errorf("a regex kept %d of %d", len(kept), len(all))
	}
}

// iOS asks for the whole text as written, then in any case, then inside a
// longer one, as WDA does.
func TestAppiumIOSFindAsksExactBeforeContains(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/element") && r.Method == "POST":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			asked = append(asked, body["value"])
			// Only the contains predicate would find "Undo Ball"; the exact
			// one finds BALL.
			id := map[string]string{
				`label == "BALL" OR name == "BALL" OR value == "BALL"`:                            "ball",
				`label CONTAINS[c] "BALL" OR name CONTAINS[c] "BALL" OR value CONTAINS[c] "BALL"`: "undo",
			}[body["value"]]
			if id == "" {
				writeJSON(w, map[string]interface{}{"value": map[string]interface{}{"error": "no such element"}})
				return
			}
			writeJSON(w, map[string]interface{}{"value": map[string]interface{}{w3cElementKey: id}})
		case strings.HasSuffix(r.URL.Path, "/rect"):
			writeJSON(w, map[string]interface{}{"value": map[string]interface{}{"x": 1, "y": 2, "width": 3, "height": 4}})
		default:
			writeJSON(w, map[string]interface{}{"value": ""})
		}
	}))
	t.Cleanup(srv.Close)
	d := createTestAppiumDriver(srv)
	d.platform = "ios"
	d.client.platform = "ios"

	info, err := d.findElementDirect(flow.Selector{Text: "BALL"})
	if err != nil {
		t.Fatal(err)
	}
	if info.ID != "ball" {
		t.Errorf("found %q, want ball (asked %q)", info.ID, asked)
	}
	want := fmt.Sprintf("%q", iosTextPredicates("BALL"))
	if want != `["label == \"BALL\" OR name == \"BALL\" OR value == \"BALL\"" "label ==[c] \"BALL\" OR name ==[c] \"BALL\" OR value ==[c] \"BALL\"" "label CONTAINS[c] \"BALL\" OR name CONTAINS[c] \"BALL\" OR value CONTAINS[c] \"BALL\""]` {
		t.Errorf("iosTextPredicates = %s", want)
	}

	asked = nil
	if info, err := d.findElementForTapIOS(flow.Selector{Text: "BALL"}); err != nil || info.ID != "ball" {
		t.Errorf("tap found %+v, %v, want ball (asked %q)", info, err, asked)
	}
	if len(asked) != 1 {
		t.Errorf("tap asked %q, want the exact predicate alone", asked)
	}
}
