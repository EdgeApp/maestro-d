package wda

import (
	"encoding/xml"
	"io"
	"strings"
	"sync"

	"github.com/devicelab-dev/maestro-runner/pkg/logger"
)

// maestro-d: WebDriverAgent's /source describes the application it guesses
// is active. Without an app under test (the daemon's attach creates its
// session with no bundleId, so the app on screen stays alone) the guess is
// the app under its activeAppDetectionPoint (64,64 by default) whenever
// more than one app is active, and around a system transition (Notification
// Center closing over the app does it on a real iPhone) that is SpringBoard
// for a moment while the app is plainly in front: the tree then holds
// nothing visible but SpringBoard's status bar.
//
// source corrects that case without hiding a real system UI. When the root
// is SpringBoard, SpringBoard shows nothing visible beyond its status bar,
// and the session's app is running in the foreground (/wda/apps/state = 4),
// it reads once more with defaultActiveApplication set to that app, then
// puts the setting back to "auto". The setting is not left on: WDA returns
// the default app whenever it is in the foreground, so a permission alert,
// a notification banner or Control Center over it would vanish from the
// tree. A read whose root is not SpringBoard costs nothing extra.

const (
	springboardBundleID = "com.apple.springboard"
	// appStateRunningForeground is XCUIApplicationStateRunningForeground.
	appStateRunningForeground = 4
	// defaultActiveApplicationSetting is WDA's session setting naming the
	// app /source describes when it is in the foreground ("auto" = guess).
	defaultActiveApplicationSetting = "defaultActiveApplication"
	defaultActiveApplicationAuto    = "auto"
)

// activeApp is the app the session expects in front.
type activeApp struct {
	mu       sync.Mutex
	expected string // launched, or named by the session (attach appId)
	seen     string // the last app other than SpringBoard a read's root named
}

// SetExpectedApp names the app this session drives (an attach's appId), so
// a hierarchy read that comes back as SpringBoard while it is in front is
// read again for it. An empty id is ignored.
func (d *Driver) SetExpectedApp(bundleID string) {
	if bundleID == "" {
		return
	}
	d.app.mu.Lock()
	d.app.expected = bundleID
	d.app.mu.Unlock()
}

// targetApp is the app a SpringBoard read is checked against: the one the
// session launched or named, else the one the last read showed.
func (d *Driver) targetApp() string {
	d.app.mu.Lock()
	defer d.app.mu.Unlock()
	if d.app.expected != "" {
		return d.app.expected
	}
	return d.app.seen
}

func (d *Driver) noteSeenApp(bundleID string) {
	d.app.mu.Lock()
	d.app.seen = bundleID
	d.app.mu.Unlock()
}

// source returns WDA's page source, read for the session's app when WDA
// described SpringBoard while that app was in front (see the file comment).
func (d *Driver) source() (string, error) {
	src, err := d.client.Source()
	if err != nil {
		return "", err
	}
	root := rootBundleID(src)
	if root != springboardBundleID {
		if root != "" {
			d.noteSeenApp(root)
		}
		return src, nil
	}
	app := d.targetApp()
	if app == "" || app == springboardBundleID || springboardShowsUI(src) {
		return src, nil
	}
	state, err := d.client.AppState(app)
	if err != nil || state != appStateRunningForeground {
		return src, nil
	}
	again, err := d.sourceFor(app)
	if err != nil {
		logger.Warn("[wda] hierarchy: WebDriverAgent described SpringBoard while %s is in front, and reading %s failed: %v", app, app, err)
		return src, nil
	}
	if rootBundleID(again) != app {
		logger.Warn("[wda] hierarchy: WebDriverAgent still describes SpringBoard while %s is in front (state %d)", app, state)
		return src, nil
	}
	logger.Info("[wda] hierarchy: WebDriverAgent described SpringBoard while %s is in front; read %s instead", app, app)
	return again, nil
}

// sourceFor reads the page source with defaultActiveApplication set to
// bundleID, then restores "auto".
func (d *Driver) sourceFor(bundleID string) (string, error) {
	if err := d.client.UpdateSettings(map[string]interface{}{
		defaultActiveApplicationSetting: bundleID,
	}); err != nil {
		return "", err
	}
	defer func() {
		if err := d.client.UpdateSettings(map[string]interface{}{
			defaultActiveApplicationSetting: defaultActiveApplicationAuto,
		}); err != nil {
			logger.Warn("[wda] hierarchy: restoring defaultActiveApplication to auto failed: %v", err)
		}
	}()
	return d.client.Source()
}

// rootBundleID returns the bundleId of the source's root application
// element, or "" when it has none.
func rootBundleID(src string) string {
	dec := xml.NewDecoder(strings.NewReader(src))
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local == "AppiumAUT" {
			continue
		}
		return xmlAttr(se, "bundleId")
	}
}

// springboardShowsUI reports whether a SpringBoard source shows anything
// visible beyond the application element and its status bar: an alert, a
// banner, Control Center, the home screen. Such a tree is SpringBoard really
// in front, and is returned as it is.
func springboardShowsUI(src string) bool {
	dec := xml.NewDecoder(strings.NewReader(src))
	statusBarDepth := 0 // > 0 while inside a status bar
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return false
		}
		if err != nil {
			// Unreadable: leave it as WDA gave it.
			return true
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if statusBarDepth > 0 {
				statusBarDepth++
				continue
			}
			kind := t.Name.Local
			if kind == "AppiumAUT" || kind == "XCUIElementTypeApplication" {
				continue
			}
			if kind == "XCUIElementTypeStatusBar" {
				statusBarDepth = 1
				continue
			}
			if xmlAttr(t, "visible") == "true" {
				return true
			}
		case xml.EndElement:
			if statusBarDepth > 0 {
				statusBarDepth--
			}
		}
	}
}

func xmlAttr(se xml.StartElement, name string) string {
	for _, a := range se.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}
