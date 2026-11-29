package cli

// maestro-d addition. This file is not part of upstream maestro-runner.
// Step 0 of CreateIOSDriver: a physical iPhone's or iPad's screen capture
// through the QuickTime channel (pkg/capture/quicktime) starts before
// anything else touches the device, because starting it re-enumerates the
// device on USB and drops every usbmux connection (WebDriverAgent's
// included). Capture runs only when RunConfig.ScreenCapture asks for it:
// the daemon's attach always does, `maestro-d test` only when it records
// (--record/--video, or a startRecording step anywhere in its flows). A
// capture that fails never fails the attach: the driver answers why
// through core.Capturer. ios.go reaches this through three hooks; see
// docs/daemon/UPSTREAM.md.
//
// Stopping one device's capture can re-enumerate the other USB iOS devices
// on the Mac (CoreMediaIO drops them off usbmux), killing their
// WebDriverAgent connections. So with RunConfig.KeepScreenCapture (the
// daemon's attach) a detach keeps the device's capture running, with no
// subscribers, and the next attach of the device reuses it: neither the
// detach nor that attach starts or stops a capture stream. A kept capture
// ends when it is lost (the device was unplugged) or with the process.

import (
	"context"
	"runtime"
	"sync"
	"time"

	goios "github.com/danielpaulus/go-ios/ios"
	"github.com/devicelab-dev/maestro-runner/pkg/capture"
	"github.com/devicelab-dev/maestro-runner/pkg/capture/quicktime"
	"github.com/devicelab-dev/maestro-runner/pkg/core"
	wdadriver "github.com/devicelab-dev/maestro-runner/pkg/driver/wda"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
	"github.com/devicelab-dev/maestro-runner/pkg/logger"
)

// iosCaptureDevice is a device's capture on the process's helper
// (*quicktime.Device).
type iosCaptureDevice interface {
	Session() *capture.Session
	Wait(ctx context.Context) quicktime.Result
	Close()
}

// Seams the tests replace.
var (
	iosCaptureGOOS = runtime.GOOS
	iosListDevices = goios.ListDevices
	iosGetValues   = goios.GetValues
	iosCaptureOpen = func(udid, name string) iosCaptureDevice { return quicktime.Open(udid, name) }
	iosCaptureNow  = time.Now
	iosCaptureWait = time.Sleep
)

// The re-listing wait after a capture start re-enumerated the device.
var (
	iosRelistPoll    = 250 * time.Millisecond
	iosRelistTimeout = 15 * time.Second
	iosRelistSettle  = 1500 * time.Millisecond
)

// iosCapture is step 0's outcome for one device.
type iosCapture struct {
	udid string
	dev  iosCaptureDevice // nil when capture never started
	err  error            // why the device has no capture, or nil
	kept bool             // the driver owns it (bind)
	keep bool             // its end parks dev in iosKept instead of closing it
}

// iosKept holds the captures kept running between attachments, by UDID.
var iosKept = &keptCaptures{m: map[string]*keptCapture{}}

type keptCaptures struct {
	mu sync.Mutex
	m  map[string]*keptCapture
}

type keptCapture struct {
	dev  iosCaptureDevice
	stop func() // cancels the watch that ends it when it is lost
}

// put keeps dev running for udid's next attach. It ends dev's subscribers
// (the last attachment's streams and recording) and reports false, keeping
// nothing, when dev's session is not capturing.
func (k *keptCaptures) put(udid string, dev iosCaptureDevice) bool {
	sess := dev.Session()
	if sess == nil {
		return false
	}
	if st, _ := sess.State(); st != capture.StateCapturing {
		return false
	}
	sess.EndSubscribers()
	kc := &keptCapture{dev: dev}
	k.mu.Lock()
	if old := k.m[udid]; old != nil && old.dev != dev {
		// Never expected (an attach takes the kept one first); do not leak it.
		go k.end(udid, old)
	}
	k.m[udid] = kc
	k.mu.Unlock()
	kc.stop = sess.OnState(func(st capture.State, reason string) {
		if st == capture.StateLost || st == capture.StateUnavailable {
			logger.Info("capture %s: the kept capture ended (%s)", udid, reason)
			// Close waits for the source's Run, which is calling this.
			go k.end(udid, kc)
		}
	})
	logger.Info("capture %s: kept running for the next attach (stopping it would re-enumerate the Mac's USB iOS devices)", udid)
	return true
}

// take hands udid's kept capture to an attach, or nil when there is none
// or it no longer captures (that one is closed).
func (k *keptCaptures) take(udid string) iosCaptureDevice {
	k.mu.Lock()
	kc := k.m[udid]
	delete(k.m, udid)
	k.mu.Unlock()
	if kc == nil {
		return nil
	}
	if kc.stop != nil {
		kc.stop()
	}
	if st, _ := kc.dev.Session().State(); st != capture.StateCapturing {
		kc.dev.Close()
		return nil
	}
	return kc.dev
}

// end forgets and closes kc when it is still udid's kept capture.
func (k *keptCaptures) end(udid string, kc *keptCapture) {
	k.mu.Lock()
	if k.m[udid] == kc {
		delete(k.m, udid)
	}
	k.mu.Unlock()
	if kc.stop != nil {
		kc.stop()
	}
	kc.dev.Close()
}

// startIOSCapture is CreateIOSDriver's step 0. It returns nil when the
// run does not capture (the driver then answers that capture is off).
func startIOSCapture(cfg *RunConfig, udid string, isSimulator bool) *iosCapture {
	if !cfg.ScreenCapture || isSimulator {
		return nil
	}
	c := &iosCapture{udid: udid, keep: cfg.KeepScreenCapture}
	if iosCaptureGOOS != "darwin" {
		c.err = &capture.Unavailable{Reason: capture.ReasonNotMacOS, Message: "iOS screen capture needs a macOS host"}
		return c
	}
	if dev := iosKept.take(udid); dev != nil {
		// Still capturing since the last detach: the device did not
		// re-enumerate, and nothing waits for it to be listed again.
		c.dev = dev
		logger.Info("capture %s: reusing the capture kept since the last detach", udid)
		printSetupSuccess("Screen capture already running (kept since the last detach)")
		return c
	}
	entry, ok, err := usbEntry(udid)
	switch {
	case err != nil:
		c.err = &capture.Unavailable{Reason: capture.ReasonNoCaptureDevice, Message: "usbmuxd: " + err.Error()}
		return c
	case !ok:
		c.err = &capture.Unavailable{Reason: capture.ReasonNoCaptureDevice, Message: "not connected over USB"}
		logger.Info("capture %s: skipped, not connected over USB", udid)
		return c
	}
	values, err := iosGetValues(entry)
	if err != nil {
		c.err = &capture.Unavailable{Reason: capture.ReasonNoCaptureDevice, Message: "lockdown: " + err.Error()}
		return c
	}
	switch class := values.Value.DeviceClass; class {
	case "iPhone", "iPad":
	default:
		c.err = &capture.Unavailable{Reason: capture.ReasonUnsupportedPlatform, Message: "screen capture supports iPhones and iPads, not " + class}
		logger.Info("capture %s: skipped, device class %q", udid, class)
		return c
	}

	printSetupStep("Starting screen capture...")
	c.dev = iosCaptureOpen(udid, values.Value.DeviceName)
	res := c.dev.Wait(context.Background())
	if res.Err != nil {
		c.err = res.Err
		c.dev.Close()
		c.dev = nil
		logger.Warn("capture %s: %v; the device attaches without screen capture", udid, res.Err)
		printSetupWarning("Screen capture unavailable: " + res.Err.Error())
	} else {
		printSetupSuccess("Screen capture started (match: " + res.Match + ")")
	}
	if res.Found {
		waitForRelisting(udid, res.At)
	}
	return c
}

// usbEntry finds the device's usbmux entry over USB.
func usbEntry(udid string) (goios.DeviceEntry, bool, error) {
	list, err := iosListDevices()
	if err != nil {
		return goios.DeviceEntry{}, false, err
	}
	for _, d := range list.DeviceList {
		if d.Properties.SerialNumber == udid && d.Properties.ConnectionType == "USB" {
			return d, true, nil
		}
	}
	return goios.DeviceEntry{}, false, nil
}

// waitForRelisting waits until usbmux lists the device again after the
// capture start re-enumerated it, and at least iosRelistSettle has passed
// since the status that said so, before anything opens a connection.
func waitForRelisting(udid string, at time.Time) {
	deadline := iosCaptureNow().Add(iosRelistTimeout)
	for {
		if _, ok, _ := usbEntry(udid); ok {
			break
		}
		if !iosCaptureNow().Before(deadline) {
			logger.Warn("capture %s: usbmuxd did not list the device again within %s", udid, iosRelistTimeout)
			break
		}
		iosCaptureWait(iosRelistPoll)
	}
	if rest := iosRelistSettle - iosCaptureNow().Sub(at); rest > 0 {
		iosCaptureWait(rest)
	}
}

// session is the capture session, or nil.
func (c *iosCapture) session() *capture.Session {
	if c == nil || c.dev == nil {
		return nil
	}
	return c.dev.Session()
}

// close ends the device's capture session unless the driver kept it.
func (c *iosCapture) closeUnlessKept() {
	if c != nil && !c.kept {
		c.close()
	}
}

// close ends the device's capture session, or keeps it running for the
// next attach (keep).
func (c *iosCapture) close() {
	if c == nil || c.dev == nil {
		return
	}
	if c.keep && iosKept.put(c.udid, c.dev) {
		return
	}
	c.dev.Close()
}

// bind hands the capture to the WebDriverAgent driver and orders cleanup:
// WebDriverAgent first, then the capture session (stopping it can
// re-enumerate the device, and nothing is connected by then), which the
// driver lets go of first so a kept session holds nothing of it.
func (c *iosCapture) bind(driver core.Driver, cleanup func()) func() {
	if c == nil {
		return cleanup
	}
	wd, _ := core.Unwrap(driver).(*wdadriver.Driver)
	if wd != nil {
		wd.SetCapture(c.session(), c.err)
	}
	c.kept = true
	return func() {
		cleanup()
		if wd != nil {
			wd.SetCapture(nil, c.err)
		}
		c.close()
	}
}

// flowsRecord reports whether any flow can record: a startRecording step
// anywhere in its step trees (the steps, the inline commands of runFlow,
// repeat and retry, and the onFlowStart/onFlowComplete hooks), or a
// runFlow or retry that names a file, which is parsed only when it runs.
func flowsRecord(flows []flow.Flow) bool {
	for _, f := range flows {
		if stepsRecord(f.Steps) || stepsRecord(f.Config.OnFlowStart) || stepsRecord(f.Config.OnFlowComplete) {
			return true
		}
	}
	return false
}

func stepsRecord(steps []flow.Step) bool {
	for _, s := range steps {
		switch st := s.(type) {
		case *flow.StartRecordingStep:
			return true
		case *flow.RunFlowStep:
			if st.File != "" || st.ElseFile != "" || stepsRecord(st.Steps) || stepsRecord(st.ElseSteps) {
				return true
			}
		case *flow.RepeatStep:
			if stepsRecord(st.Steps) {
				return true
			}
		case *flow.RetryStep:
			if st.File != "" || stepsRecord(st.Steps) {
				return true
			}
		}
	}
	return false
}
