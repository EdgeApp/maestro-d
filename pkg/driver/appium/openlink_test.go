package appium

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

// linkCall is one request the fake Appium server saw while opening a link.
type linkCall struct {
	path   string
	script string
	args   map[string]interface{}
	url    string
}

// fakeLinkServer records the /url and /execute/sync requests and answers
// every request with a null value.
func fakeLinkServer(t *testing.T) (*httptest.Server, *[]linkCall) {
	t.Helper()
	var calls []linkCall
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/execute/sync"):
			var body struct {
				Script string                   `json:"script"`
				Args   []map[string]interface{} `json:"args"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			c := linkCall{path: "execute", script: body.Script}
			if len(body.Args) > 0 {
				c.args = body.Args[0]
			}
			calls = append(calls, c)
		case strings.HasSuffix(r.URL.Path, "/url"):
			var body struct {
				URL string `json:"url"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			calls = append(calls, linkCall{path: "url", url: body.URL})
		}
		writeJSON(w, map[string]interface{}{"value": nil})
	}))
	t.Cleanup(server.Close)
	return server, &calls
}

func assertDeepLink(t *testing.T, calls []linkCall, url, pkg string) {
	t.Helper()
	if len(calls) != 1 || calls[0].script != "mobile: deepLink" {
		t.Fatalf("calls = %+v, want one mobile: deepLink", calls)
	}
	if calls[0].args["url"] != url || calls[0].args["package"] != pkg {
		t.Fatalf("deepLink args = %v, want url %q package %q", calls[0].args, url, pkg)
	}
}

func TestOpenLinkAndroidCustomSchemeSessionApp(t *testing.T) {
	server, calls := fakeLinkServer(t)
	d := createTestAppiumDriver(server)
	link := "teamstation-develop://server?origin=https%3A%2F%2Fexample.com"
	if r := d.openLink(&flow.OpenLinkStep{Link: link}); !r.Success {
		t.Fatalf("openLink failed: %s", r.Message)
	}
	assertDeepLink(t, *calls, link, "com.example.app")
}

func TestOpenLinkAndroidPackageOrder(t *testing.T) {
	server, calls := fakeLinkServer(t)
	d := createTestAppiumDriver(server)
	d.launchedAppID = "com.example.launched"
	if r := d.openLink(&flow.OpenLinkStep{Link: "myapp://a"}); !r.Success {
		t.Fatalf("openLink failed: %s", r.Message)
	}
	assertDeepLink(t, *calls, "myapp://a", "com.example.launched")

	*calls = nil
	if r := d.openLink(&flow.OpenLinkStep{Link: "myapp://b", AppID: "com.example.step"}); !r.Success {
		t.Fatalf("openLink failed: %s", r.Message)
	}
	assertDeepLink(t, *calls, "myapp://b", "com.example.step")
}

func TestOpenLinkAndroidHTTPSWithPackage(t *testing.T) {
	server, calls := fakeLinkServer(t)
	d := createTestAppiumDriver(server)
	if r := d.openLink(&flow.OpenLinkStep{Link: "https://example.com/x"}); !r.Success {
		t.Fatalf("openLink failed: %s", r.Message)
	}
	assertDeepLink(t, *calls, "https://example.com/x", "com.example.app")
}

func TestOpenLinkAndroidHTTPSNoPackage(t *testing.T) {
	server, calls := fakeLinkServer(t)
	d := createTestAppiumDriver(server)
	d.appID = ""
	if r := d.openLink(&flow.OpenLinkStep{Link: "https://example.com"}); !r.Success {
		t.Fatalf("openLink failed: %s", r.Message)
	}
	// A web link with no app opens in Chrome by package: UiAutomator2's
	// POST /url answers "URI and package arguments are required".
	assertDeepLink(t, *calls, "https://example.com", "com.android.chrome")
}

func TestOpenLinkAndroidBrowserUsesChrome(t *testing.T) {
	server, calls := fakeLinkServer(t)
	d := createTestAppiumDriver(server)
	yes := true
	if r := d.openLink(&flow.OpenLinkStep{Link: "http://example.com", Browser: &yes}); !r.Success {
		t.Fatalf("openLink failed: %s", r.Message)
	}
	assertDeepLink(t, *calls, "http://example.com", "com.android.chrome")
}

// When Chrome refuses the link, the default handler (POST /url) gets it.
func TestOpenLinkAndroidChromeRefusedFallsBackToURL(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		paths = append(paths, r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/execute/sync") {
			w.WriteHeader(http.StatusInternalServerError)
			writeJSON(w, map[string]interface{}{"value": map[string]interface{}{"error": "unknown error", "message": "No activity found"}})
			return
		}
		writeJSON(w, map[string]interface{}{"value": nil})
	}))
	defer server.Close()
	d := createTestAppiumDriver(server)
	d.appID = ""
	if r := d.openLink(&flow.OpenLinkStep{Link: "https://example.com"}); !r.Success {
		t.Fatalf("openLink failed: %s", r.Message)
	}
	if len(paths) != 2 || !strings.HasSuffix(paths[1], "/url") {
		t.Fatalf("paths = %v, want deepLink then POST /url", paths)
	}
}

func TestOpenLinkAndroidCustomSchemeNoPackage(t *testing.T) {
	server, calls := fakeLinkServer(t)
	d := createTestAppiumDriver(server)
	d.appID = ""
	r := d.openLink(&flow.OpenLinkStep{Link: "myapp://x"})
	if r.Success {
		t.Fatal("openLink succeeded with no package known")
	}
	if len(*calls) != 0 {
		t.Fatalf("calls = %+v, want none", *calls)
	}
	msg := r.Error.Error()
	for _, want := range []string{"myapp://x", "needs the package", "appId", "appium:appPackage"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not name %q", msg, want)
		}
	}
}

func TestOpenLinkIOSUsesURL(t *testing.T) {
	server, calls := fakeLinkServer(t)
	d := createTestAppiumDriver(server)
	d.platform = "ios"
	if r := d.openLink(&flow.OpenLinkStep{Link: "myapp://x"}); !r.Success {
		t.Fatalf("openLink failed: %s", r.Message)
	}
	if len(*calls) != 1 || (*calls)[0].path != "url" || (*calls)[0].url != "myapp://x" {
		t.Fatalf("calls = %+v, want one POST /url", *calls)
	}
}

func iosLinkDriver(server *httptest.Server) *Driver {
	d := createTestAppiumDriver(server)
	d.platform = "ios"
	d.client.platform = "ios"
	d.appID = "com.example.app"
	return d
}

func TestOpenLinkIOSWebLinkGoesToTheApp(t *testing.T) {
	server, calls := fakeLinkServer(t)
	d := iosLinkDriver(server)
	if r := d.openLink(&flow.OpenLinkStep{Link: "https://example.com/g/1"}); !r.Success {
		t.Fatalf("openLink failed: %s", r.Message)
	}
	if len(*calls) != 1 || (*calls)[0].script != "mobile: deepLink" {
		t.Fatalf("calls = %+v, want one mobile: deepLink", *calls)
	}
	if (*calls)[0].args["url"] != "https://example.com/g/1" || (*calls)[0].args["bundleId"] != "com.example.app" {
		t.Fatalf("deepLink args = %v", (*calls)[0].args)
	}
}

func TestOpenLinkIOSStepAppIDWins(t *testing.T) {
	server, calls := fakeLinkServer(t)
	d := iosLinkDriver(server)
	if r := d.openLink(&flow.OpenLinkStep{Link: "https://example.com", AppID: "com.other.app"}); !r.Success {
		t.Fatalf("openLink failed: %s", r.Message)
	}
	if len(*calls) != 1 || (*calls)[0].args["bundleId"] != "com.other.app" {
		t.Fatalf("calls = %+v, want deepLink into com.other.app", *calls)
	}
}

func TestOpenLinkIOSBrowserCustomSchemeAndNoAppUseURL(t *testing.T) {
	yes := true
	for name, tc := range map[string]struct {
		step  flow.OpenLinkStep
		appID string
	}{
		"browser":       {flow.OpenLinkStep{Link: "https://example.com", Browser: &yes}, "com.example.app"},
		"custom scheme": {flow.OpenLinkStep{Link: "myapp://x"}, "com.example.app"},
		"no app":        {flow.OpenLinkStep{Link: "https://example.com"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			server, calls := fakeLinkServer(t)
			d := iosLinkDriver(server)
			d.appID = tc.appID
			step := tc.step
			if r := d.openLink(&step); !r.Success {
				t.Fatalf("openLink failed: %s", r.Message)
			}
			if len(*calls) != 1 || (*calls)[0].path != "url" || (*calls)[0].url != step.Link {
				t.Fatalf("calls = %+v, want one POST /url", *calls)
			}
		})
	}
}

func TestOpenLinkIOSDeepLinkRefusedFallsBackToURL(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		paths = append(paths, r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/execute/sync") {
			w.WriteHeader(http.StatusInternalServerError)
			writeJSON(w, map[string]interface{}{"value": map[string]interface{}{"error": "unknown method", "message": "deepLink is not supported"}})
			return
		}
		writeJSON(w, map[string]interface{}{"value": nil})
	}))
	defer server.Close()
	d := iosLinkDriver(server)
	if r := d.openLink(&flow.OpenLinkStep{Link: "https://example.com"}); !r.Success {
		t.Fatalf("openLink failed: %s", r.Message)
	}
	if len(paths) != 2 || !strings.HasSuffix(paths[1], "/url") {
		t.Fatalf("paths = %v, want deepLink then POST /url", paths)
	}
}
