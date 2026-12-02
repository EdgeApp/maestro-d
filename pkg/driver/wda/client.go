// Package wda provides WebDriverAgent client for iOS automation.
package wda

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/logger"
	"github.com/devicelab-dev/maestro-runner/pkg/tracelog"
)

// Client is an HTTP client for WebDriverAgent.
type Client struct {
	baseURL    string
	sessionID  string
	httpClient *http.Client
}

// NewClient creates a new WDA client for WDA on localhost:port.
func NewClient(port uint16) *Client {
	return NewClientURL(fmt.Sprintf("http://localhost:%d", port))
}

// NewClientURL creates a new WDA client for WDA at baseURL, such as the
// address Runner.BaseURL returns.
func NewClientURL(baseURL string) *Client {
	return &Client{
		baseURL: baseURL,
		httpClient: &http.Client{
			Timeout: 60 * time.Second,
		},
	}
}

// Session management

// CreateSession creates a new WDA session.
// If alertAction is non-empty ("accept" or "dismiss"), it sets defaultAlertAction
// in the session capabilities, enabling WDA's auto alert handling for permission dialogs.
func (c *Client) CreateSession(bundleID string, alertAction string) error {
	alwaysMatch := map[string]interface{}{
		"shouldWaitForQuiescence":                    false,
		"waitForIdleTimeout":                         0,
		"shouldUseTestManagerForVisibilityDetection": false,
	}
	// maestro-d: a bundleId makes WDA launch that app, so a session that
	// must not disturb the foreground app (the daemon's attach) sends none.
	if bundleID != "" {
		alwaysMatch["bundleId"] = bundleID
	}
	if alertAction != "" {
		alwaysMatch["defaultAlertAction"] = alertAction
	}
	caps := map[string]interface{}{
		"capabilities": map[string]interface{}{
			"alwaysMatch": alwaysMatch,
		},
	}

	resp, err := c.post("/session", caps)
	if err != nil {
		return fmt.Errorf("failed to create session: %w", err)
	}

	// Extract session ID
	if value, ok := resp["value"].(map[string]interface{}); ok {
		if sessionID, ok := value["sessionId"].(string); ok {
			c.sessionID = sessionID
		}
	}
	if c.sessionID == "" {
		if sessionID, ok := resp["sessionId"].(string); ok {
			c.sessionID = sessionID
		}
	}

	return nil
}

// UpdateSettings updates WDA session settings.
// Supports keys like shouldWaitForQuiescence, waitForIdleTimeout, etc.
func (c *Client) UpdateSettings(settings map[string]interface{}) error {
	_, err := c.post(c.sessionPath("/appium/settings"), map[string]interface{}{
		"settings": settings,
	})
	return err
}

// DisableQuiescence disables WDA's wait-for-quiescence behavior.
// This prevents the XCTest "-[XCUIApplicationProcess waitForQuiescenceIncludingAnimationsIdle:]"
// crash on certain Xcode/iOS version combinations.
func (c *Client) DisableQuiescence() error {
	return c.UpdateSettings(map[string]interface{}{
		"shouldWaitForQuiescence": false,
		"waitForIdleTimeout":      0,
	})
}

// DeleteSession ends the current session.
func (c *Client) DeleteSession() error {
	if c.sessionID == "" {
		return nil
	}
	_, err := c.delete(fmt.Sprintf("/session/%s", c.sessionID))
	c.sessionID = ""
	return err
}

// HasSession returns true if a session is active.
func (c *Client) HasSession() bool {
	return c.sessionID != ""
}

// SessionID returns the current session ID.
func (c *Client) SessionID() string {
	return c.sessionID
}

// Status returns WDA status.
func (c *Client) Status() (map[string]interface{}, error) {
	return c.get("/status")
}

// App management

// LaunchApp launches an app by bundle ID.
func (c *Client) LaunchApp(bundleID string) error {
	return c.LaunchAppWithArgs(bundleID, nil, nil)
}

// LaunchAppWithArgs launches an app with optional arguments and environment variables.
func (c *Client) LaunchAppWithArgs(bundleID string, arguments []string, environment map[string]string) error {
	body := map[string]interface{}{
		"bundleId": bundleID,
	}
	if len(arguments) > 0 {
		body["arguments"] = arguments
	}
	if len(environment) > 0 {
		body["environment"] = environment
	}
	_, err := c.post(c.sessionPath("/wda/apps/launch"), body)
	return err
}

// TerminateApp terminates an app by bundle ID.
func (c *Client) TerminateApp(bundleID string) error {
	_, err := c.post(c.sessionPath("/wda/apps/terminate"), map[string]interface{}{
		"bundleId": bundleID,
	})
	return err
}

// ActivateApp brings an app to foreground.
func (c *Client) ActivateApp(bundleID string) error {
	_, err := c.post(c.sessionPath("/wda/apps/activate"), map[string]interface{}{
		"bundleId": bundleID,
	})
	return err
}

// AppState returns the XCUIApplicationState of an app: 1 not running,
// 2 running in the background suspended, 3 in the background, 4 in the
// foreground.
func (c *Client) AppState(bundleID string) (int, error) {
	resp, err := c.post(c.sessionPath("/wda/apps/state"), map[string]interface{}{
		"bundleId": bundleID,
	})
	if err != nil {
		return 0, err
	}
	if v, ok := resp["value"].(float64); ok {
		return int(v), nil
	}
	return 0, fmt.Errorf("invalid app state response")
}

// Touch actions

// Tap performs a tap at coordinates.
func (c *Client) Tap(x, y float64) error {
	_, err := c.post(c.sessionPath("/wda/tap"), map[string]interface{}{
		"x": x,
		"y": y,
	})
	return err
}

// DoubleTap performs a double tap at coordinates.
func (c *Client) DoubleTap(x, y float64) error {
	_, err := c.post(c.sessionPath("/wda/doubleTap"), map[string]interface{}{
		"x": x,
		"y": y,
	})
	return err
}

// LongPress performs a long press at coordinates.
func (c *Client) LongPress(x, y float64, durationSec float64) error {
	_, err := c.post(c.sessionPath("/wda/touchAndHold"), map[string]interface{}{
		"x":        x,
		"y":        y,
		"duration": durationSec,
	})
	return err
}

// Swipe performs a swipe gesture.
func (c *Client) Swipe(fromX, fromY, toX, toY float64, durationSec float64) error {
	_, err := c.post(c.sessionPath("/wda/dragfromtoforduration"), map[string]interface{}{
		"fromX":    fromX,
		"fromY":    fromY,
		"toX":      toX,
		"toY":      toY,
		"duration": durationSec,
	})
	return err
}

// DragFromTo presses at the start point, holds, then drags to the end point.
// The endpoint maps to XCUITest's press(forDuration:thenDragTo:), so
// pressDurationSec is the hold before the move — the lift gesture reorder UIs
// wait for. XCUITest paces the move itself; the drag speed is not ours to set.
func (c *Client) DragFromTo(fromX, fromY, toX, toY, pressDurationSec float64) error {
	_, err := c.post(c.sessionPath("/wda/dragfromtoforduration"), map[string]interface{}{
		"fromX":    fromX,
		"fromY":    fromY,
		"toX":      toX,
		"toY":      toY,
		"duration": pressDurationSec,
	})
	return err
}

// PerformTouchPath presses one finger at start, holds holdMs, moves
// through each leg over its time, and lifts: a W3C touch action
// (POST /session/{id}/actions). (maestro-d)
func (c *Client) PerformTouchPath(start [2]int, holdMs int, legs []core.PathLeg) error {
	actions := []map[string]interface{}{
		{"type": "pointerMove", "duration": 0, "x": start[0], "y": start[1]},
		{"type": "pointerDown", "button": 0},
	}
	if holdMs > 0 {
		actions = append(actions, map[string]interface{}{"type": "pause", "duration": holdMs})
	}
	for _, l := range legs {
		actions = append(actions, map[string]interface{}{"type": "pointerMove", "duration": l.Ms, "x": l.X, "y": l.Y})
	}
	actions = append(actions, map[string]interface{}{"type": "pointerUp", "button": 0})
	_, err := c.post(c.sessionPath("/actions"), map[string]interface{}{
		"actions": []map[string]interface{}{{
			"type": "pointer", "id": "finger1",
			"parameters": map[string]interface{}{"pointerType": "touch"},
			"actions":    actions,
		}},
	})
	return err
}

// Input

// SendKeys types text. If frequency > 0, it overrides the session typing speed (keys/sec).
func (c *Client) SendKeys(text string, frequency int) error {
	body := map[string]interface{}{
		"value": strings.Split(text, ""),
	}
	if frequency > 0 {
		body["frequency"] = frequency
	}
	_, err := c.post(c.sessionPath("/wda/keys"), body)
	return err
}

// KeyboardInput presses hardware keyboard keys through XCUITest's typeKey
// (/wda/element/0/keyboardInput, aimed at the app): XCUIKeyboardKey names
// such as XCUIKeyboardKeyUpArrow. WebDriverAgent answers that typeKey is
// unsupported before iOS 17 or when built with Xcode before 15.
func (c *Client) KeyboardInput(keys ...string) error {
	_, err := c.post(c.sessionPath("/wda/element/0/keyboardInput"), map[string]interface{}{"keys": keys})
	return err
}

// ElementSendKeys types text into an element. If frequency > 0, it overrides the session typing speed (keys/sec).
func (c *Client) ElementSendKeys(elementID, text string, frequency int) error {
	body := map[string]interface{}{
		"value": strings.Split(text, ""),
	}
	if frequency > 0 {
		body["frequency"] = frequency
	}
	_, err := c.post(c.sessionPath(fmt.Sprintf("/element/%s/value", elementID)), body)
	return err
}

// ElementClear clears an element's text.
func (c *Client) ElementClear(elementID string) error {
	_, err := c.post(c.sessionPath(fmt.Sprintf("/element/%s/clear", elementID)), nil)
	return err
}

// Screen

// Screenshot captures the screen as PNG.
func (c *Client) Screenshot() ([]byte, error) {
	resp, err := c.get(c.sessionPath("/screenshot"))
	if err != nil {
		return nil, err
	}

	if value, ok := resp["value"].(string); ok {
		return base64Decode(value)
	}
	return nil, fmt.Errorf("invalid screenshot response")
}

// Source returns the UI hierarchy as XML.
func (c *Client) Source() (string, error) {
	resp, err := c.get(c.sessionPath("/source"))
	if err != nil {
		// A snapshot taken while the accessibility tree is mutating can fail
		// with a transient kAXErrorInvalidUIElement (-25202): an element ref
		// went stale mid-walk. It clears on the next attempt, so retry once
		// before surfacing it (mirrors Maestro's #3430 recovery).
		if isTransientAXError(err) {
			time.Sleep(150 * time.Millisecond)
			resp, err = c.get(c.sessionPath("/source"))
		}
		if err != nil {
			return "", err
		}
	}

	if value, ok := resp["value"].(string); ok {
		return value, nil
	}
	return "", fmt.Errorf("invalid source response")
}

// isTransientAXError reports whether a WDA error is the transient
// kAXErrorInvalidUIElement (-25202) raised when the accessibility tree mutates
// mid-query — a retry-once condition, not a real failure.
func isTransientAXError(err error) bool {
	if err == nil {
		return false
	}
	m := err.Error()
	return strings.Contains(m, "kAXErrorInvalidUIElement") || strings.Contains(m, "-25202")
}

// WindowSize returns the screen dimensions.
func (c *Client) WindowSize() (width, height int, err error) {
	resp, err := c.get(c.sessionPath("/window/size"))
	if err != nil {
		return 0, 0, err
	}

	if value, ok := resp["value"].(map[string]interface{}); ok {
		if w, ok := value["width"].(float64); ok {
			width = int(w)
		}
		if h, ok := value["height"].(float64); ok {
			height = int(h)
		}
		return width, height, nil
	}
	return 0, 0, fmt.Errorf("invalid window size response")
}

// Device control

// PressButton presses a hardware button (home, volumeUp, volumeDown).
func (c *Client) PressButton(button string) error {
	_, err := c.post(c.sessionPath("/wda/pressButton"), map[string]interface{}{
		"name": button,
	})
	return err
}

// Home presses the home button.
func (c *Client) Home() error {
	return c.PressButton("home")
}

// Lock locks the device.
func (c *Client) Lock() error {
	_, err := c.post(c.sessionPath("/wda/lock"), nil)
	return err
}

// Unlock unlocks the device.
func (c *Client) Unlock() error {
	_, err := c.post(c.sessionPath("/wda/unlock"), nil)
	return err
}

// IsLocked reports the actual screen lock state, not whether a button was sent.
func (c *Client) IsLocked() (bool, error) {
	resp, err := c.get(c.sessionPath("/wda/locked"))
	if err != nil {
		return false, err
	}
	locked, ok := resp["value"].(bool)
	if !ok {
		return false, fmt.Errorf("invalid screen lock state: %T", resp["value"])
	}
	return locked, nil
}

// addMediaTimeout bounds one /wda/addMedia call: the handler may wait 15 s
// for the permission alert and 30 s for PhotoKit, after the file's upload.
const addMediaTimeout = 3 * time.Minute

// AddMedia adds a photo or video to the device's Photos library through
// /wda/addMedia, which the WebDriverAgent bundled with maestro-d serves
// (PhotoKit, on the device). mimeType picks a video for a video/ type and an
// image otherwise; name only lends its extension. It returns the Photos
// access the runner holds: "add-only", or "full" when the runner app has no
// add-only usage description (built with Xcode 26 or earlier) and iOS asked
// for the whole library instead.
func (c *Client) AddMedia(name, mimeType string, data []byte) (string, error) {
	hc := &http.Client{Timeout: addMediaTimeout, Transport: c.httpClient.Transport}
	resp, err := c.postWith(hc, c.sessionPath("/wda/addMedia"), map[string]interface{}{
		"name":     name,
		"mimeType": mimeType,
		"data":     base64.StdEncoding.EncodeToString(data),
	})
	if err != nil {
		return "", err
	}
	value, _ := resp["value"].(map[string]interface{})
	access, _ := value["photosAccess"].(string)
	return access, nil
}

// AcceptAlert accepts the current system alert (taps Allow/OK).
func (c *Client) AcceptAlert() error {
	_, err := c.post(c.sessionPath("/alert/accept"), nil)
	return err
}

// DismissAlert dismisses the current system alert (taps Don't Allow/Cancel).
func (c *Client) DismissAlert() error {
	_, err := c.post(c.sessionPath("/alert/dismiss"), nil)
	return err
}

// ActiveAppID returns the bundle id of the app in front. The request is
// abandoned when ctx ends.
func (c *Client) ActiveAppID(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/wda/activeAppInfo", nil)
	if err != nil {
		return "", err
	}
	httpResp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = httpResp.Body.Close() }()
	resp, err := c.parseResponse(httpResp)
	if err != nil {
		return "", err
	}
	if value, ok := resp["value"].(map[string]interface{}); ok {
		if id, ok := value["bundleId"].(string); ok {
			return id, nil
		}
	}
	return "", fmt.Errorf("invalid activeAppInfo response")
}

// GetOrientation returns the current orientation.
func (c *Client) GetOrientation() (string, error) {
	resp, err := c.get(c.sessionPath("/orientation"))
	if err != nil {
		return "", err
	}
	if value, ok := resp["value"].(string); ok {
		return value, nil
	}
	return "", fmt.Errorf("invalid orientation response")
}

// SetOrientation sets the device orientation.
func (c *Client) SetOrientation(orientation string) error {
	_, err := c.post(c.sessionPath("/orientation"), map[string]interface{}{
		"orientation": orientation,
	})
	return err
}

// GetRotation returns how far the active app's interface is turned from
// portrait, in degrees: 0, 90, 180 or 270 (WDA's GET /rotation z). It tells
// the two landscapes apart, which GET /orientation reports as one.
func (c *Client) GetRotation() (int, error) {
	resp, err := c.get(c.sessionPath("/rotation"))
	if err != nil {
		return 0, err
	}
	value, ok := resp["value"].(map[string]interface{})
	if !ok {
		return 0, fmt.Errorf("invalid rotation response")
	}
	z, ok := value["z"].(float64)
	if !ok {
		return 0, fmt.Errorf("invalid rotation response")
	}
	switch rotation := int(z); rotation {
	case 0, 90, 180, 270:
		return rotation, nil
	default:
		return 0, fmt.Errorf("unknown rotation %v", z)
	}
}

// DeepLink opens a URL or deep link on the device.
// Works for both simulator and real device via WDA.
func (c *Client) DeepLink(url string) error {
	_, err := c.post(c.sessionPath("/url"), map[string]interface{}{
		"url": url,
	})
	return err
}

// Element finding

// FindElement finds a single element.
func (c *Client) FindElement(using, value string) (string, error) {
	resp, err := c.post(c.sessionPath("/element"), map[string]interface{}{
		"using": using,
		"value": value,
	})
	if err != nil {
		return "", err
	}

	if val, ok := resp["value"].(map[string]interface{}); ok {
		if elem, ok := val["ELEMENT"].(string); ok {
			return elem, nil
		}
		// W3C format
		for k, v := range val {
			if str, ok := v.(string); ok && k != "error" {
				return str, nil
			}
		}
	}
	return "", fmt.Errorf("element not found")
}

// FindElements finds multiple elements.
func (c *Client) FindElements(using, value string) ([]string, error) {
	resp, err := c.post(c.sessionPath("/elements"), map[string]interface{}{
		"using": using,
		"value": value,
	})
	if err != nil {
		return nil, err
	}

	var elements []string
	if val, ok := resp["value"].([]interface{}); ok {
		for _, elem := range val {
			if m, ok := elem.(map[string]interface{}); ok {
				if id, ok := m["ELEMENT"].(string); ok {
					elements = append(elements, id)
				} else {
					// W3C format
					for _, v := range m {
						if str, ok := v.(string); ok {
							elements = append(elements, str)
							break
						}
					}
				}
			}
		}
	}
	return elements, nil
}

// ElementClick clicks an element.
func (c *Client) ElementClick(elementID string) error {
	_, err := c.post(c.sessionPath(fmt.Sprintf("/element/%s/click", elementID)), nil)
	return err
}

// ElementName returns the element's tag name (e.g., "XCUIElementTypeTextField").
func (c *Client) ElementName(elementID string) (string, error) {
	resp, err := c.get(c.sessionPath(fmt.Sprintf("/element/%s/name", elementID)))
	if err != nil {
		return "", err
	}
	if value, ok := resp["value"].(string); ok {
		return value, nil
	}
	return "", fmt.Errorf("invalid element name response")
}

// ElementText returns an element's text.
func (c *Client) ElementText(elementID string) (string, error) {
	resp, err := c.get(c.sessionPath(fmt.Sprintf("/element/%s/text", elementID)))
	if err != nil {
		return "", err
	}
	if value, ok := resp["value"].(string); ok {
		return value, nil
	}
	return "", nil
}

// ElementDisplayed checks if an element is visible.
func (c *Client) ElementDisplayed(elementID string) (bool, error) {
	resp, err := c.get(c.sessionPath(fmt.Sprintf("/element/%s/displayed", elementID)))
	if err != nil {
		return false, err
	}
	if value, ok := resp["value"].(bool); ok {
		return value, nil
	}
	return false, nil
}

// ElementRect returns an element's bounds.
func (c *Client) ElementRect(elementID string) (x, y, width, height int, err error) {
	resp, err := c.get(c.sessionPath(fmt.Sprintf("/element/%s/rect", elementID)))
	if err != nil {
		return 0, 0, 0, 0, err
	}
	if value, ok := resp["value"].(map[string]interface{}); ok {
		if v, ok := value["x"].(float64); ok {
			x = int(v)
		}
		if v, ok := value["y"].(float64); ok {
			y = int(v)
		}
		if v, ok := value["width"].(float64); ok {
			width = int(v)
		}
		if v, ok := value["height"].(float64); ok {
			height = int(v)
		}
	}
	return x, y, width, height, nil
}

// ElementAttribute returns the value of an element attribute.
// Uses the standard WebDriver endpoint: GET /session/{id}/element/{elementId}/attribute/{name}
func (c *Client) ElementAttribute(elementID, name string) (string, error) {
	resp, err := c.get(c.sessionPath(fmt.Sprintf("/element/%s/attribute/%s", elementID, name)))
	if err != nil {
		return "", err
	}
	if value, ok := resp["value"].(string); ok {
		return value, nil
	}
	return "", fmt.Errorf("invalid element attribute response")
}

// GetActiveElement returns the currently focused element ID.
//
// The reference is read under either the legacy ELEMENT key or the W3C
// element-6066 key, the same way FindElements does. Reading only ELEMENT would
// make a W3C-shaped response indistinguishable from "nothing is focused", which
// callers act on.
func (c *Client) GetActiveElement() (string, error) {
	resp, err := c.get(c.sessionPath("/element/active"))
	if err != nil {
		return "", err
	}
	if value, ok := resp["value"].(map[string]interface{}); ok {
		if elemID, ok := value["ELEMENT"].(string); ok && elemID != "" {
			return elemID, nil
		}
		for key, v := range value {
			if !strings.HasPrefix(key, "element-") {
				continue
			}
			if elemID, ok := v.(string); ok && elemID != "" {
				return elemID, nil
			}
		}
	}
	return "", fmt.Errorf("no active element")
}

// HTTP helpers

func (c *Client) sessionPath(path string) string {
	if c.sessionID != "" {
		return fmt.Sprintf("/session/%s%s", c.sessionID, path)
	}
	return path
}

func (c *Client) get(path string) (map[string]interface{}, error) {
	start := time.Now()
	logger.Debug("WDA GET %s", path)

	resp, err := c.httpClient.Get(c.baseURL + path)
	duration := time.Since(start).Milliseconds()

	if err != nil {
		logger.Error("WDA GET %s failed (%dms): %v", path, duration, err)
		return nil, err
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			logger.Debug("failed to close response body for GET %s: %v", path, err)
		}
	}()

	logger.Debug("WDA GET %s completed (%dms, status: %d)", path, duration, resp.StatusCode)
	return c.parseResponse(resp)
}

func (c *Client) post(path string, body interface{}) (map[string]interface{}, error) {
	return c.postWith(c.httpClient, path, body)
}

// postWith is post through hc, for a call that needs its own timeout.
func (c *Client) postWith(hc *http.Client, path string, body interface{}) (map[string]interface{}, error) {
	start := time.Now()
	var reqBody io.Reader
	bodyStr := ""
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reqBody = bytes.NewReader(data)
		// Only the start is logged; a media upload's body is megabytes.
		// Typed text (/wda/keys, an element's value) never reaches the log:
		// it may be a password.
		if len(data) > 64<<10 {
			bodyStr = fmt.Sprintf("<%d bytes>", len(data))
		} else {
			bodyStr = tracelog.Redact(data)
		}
		if len(bodyStr) > 100 {
			bodyStr = bodyStr[:100] + "..."
		}
	}

	logger.Debug("WDA POST %s body=%s", path, bodyStr)

	resp, err := hc.Post(c.baseURL+path, "application/json", reqBody)
	duration := time.Since(start).Milliseconds()

	if err != nil {
		logger.Error("WDA POST %s failed (%dms): %v", path, duration, err)
		return nil, err
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			logger.Debug("failed to close response body for POST %s: %v", path, err)
		}
	}()

	logger.Debug("WDA POST %s completed (%dms, status: %d)", path, duration, resp.StatusCode)
	return c.parseResponse(resp)
}

func (c *Client) delete(path string) (map[string]interface{}, error) {
	start := time.Now()
	logger.Debug("WDA DELETE %s", path)

	req, err := http.NewRequest(http.MethodDelete, c.baseURL+path, nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	duration := time.Since(start).Milliseconds()

	if err != nil {
		logger.Error("WDA DELETE %s failed (%dms): %v", path, duration, err)
		return nil, err
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			logger.Debug("failed to close response body for DELETE %s: %v", path, err)
		}
	}()
	return c.parseResponse(resp)
}

func (c *Client) parseResponse(resp *http.Response) (map[string]interface{}, error) {
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w (body: %s)", err, string(body))
	}

	// Check for WDA error
	if value, ok := result["value"].(map[string]interface{}); ok {
		if errMsg, ok := value["error"].(string); ok {
			message := errMsg
			if msg, ok := value["message"].(string); ok {
				message = msg
			}
			return nil, fmt.Errorf("WDA error: %s", message)
		}
	}

	return result, nil
}

func base64Decode(s string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(s)
}
