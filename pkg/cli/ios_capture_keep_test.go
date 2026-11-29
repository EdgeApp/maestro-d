package cli

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	goios "github.com/danielpaulus/go-ios/ios"
	"github.com/devicelab-dev/maestro-runner/pkg/capture"
	"github.com/devicelab-dev/maestro-runner/pkg/capture/quicktime"
	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/driver/wda"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

// fakeUSB is a Mac's USB iOS devices as usbmuxd and CoreMediaIO show
// them: stopping any device's capture stream re-enumerates every device
// (seen on a hub Mac: one iPhone's capture stopped and another iPhone
// left usbmux 40 ms later), which ends the usbmux
// connections WebDriverAgent's port forward rides on.
type fakeUSB struct {
	mu      sync.Mutex
	gen     int // re-enumerations so far
	stopped []string
}

func (u *fakeUSB) generation() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.gen
}

func (u *fakeUSB) stopStream(udid string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.gen++
	u.stopped = append(u.stopped, udid)
}

// usbCaptureDevice is one device's capture on the fake helper; Close
// stops its stream on the bus.
type usbCaptureDevice struct {
	udid string
	usb  *fakeUSB
	sess *capture.Session
	log  *captureLog
}

func (d *usbCaptureDevice) Session() *capture.Session { return d.sess }
func (d *usbCaptureDevice) Wait(context.Context) quicktime.Result {
	d.log.add("wait")
	return quicktime.Result{Found: true, At: iosCaptureNow(), Match: "name"}
}

func (d *usbCaptureDevice) Close() {
	d.log.add("capture-close:" + d.udid)
	d.sess.Close()
	d.usb.stopStream(d.udid)
}

// usbPhone is a phone whose WebDriverAgent answers over a port forward
// that dies when the bus re-enumerates after its attach.
type usbPhone struct {
	udid   string
	server *httptest.Server
	runner *loggedRunner
	dev    *usbCaptureDevice
	fail   chan struct{} // closed: its capture source fails
	mu     sync.Mutex
	gen    int // the bus generation its forward was opened in; -1 before
}

// failingSource is an always-on source that runs until cancelled, or
// fails once fail is closed.
type failingSource struct{ fail chan struct{} }

func (failingSource) Mode() capture.Mode { return capture.AlwaysOn }
func (failingSource) FPSControl() bool   { return false }
func (s failingSource) Run(ctx context.Context, _ capture.Options, _ func(capture.Packet)) error {
	select {
	case <-ctx.Done():
		return nil
	case <-s.fail:
		return errors.New("the device's capture connection broke")
	}
}

func newUSBPhone(t *testing.T, f *captureFixture, usb *fakeUSB, udid string) *usbPhone {
	t.Helper()
	p := &usbPhone{udid: udid, gen: -1}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		if p.gen < 0 {
			p.gen = usb.generation()
		}
		dead := p.gen != usb.generation()
		p.mu.Unlock()
		if dead {
			// usbmuxd: "Failed connecting to service, error code:2"; the
			// forward resets the client's connection.
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"value":{"sessionId":"s","capabilities":{},"width":390,"height":844},"sessionId":"s","status":0}`))
	}))
	t.Cleanup(p.server.Close)
	p.runner = &loggedRunner{log: f.log, url: p.server.URL}
	p.fail = make(chan struct{})
	sess := capture.NewSession(failingSource{fail: p.fail})
	if err := sess.Start(capture.Options{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sess.Close)
	p.dev = &usbCaptureDevice{udid: udid, usb: usb, sess: sess, log: f.log}
	return p
}

// twoPhoneFixture wires CreateIOSDriver for two USB iPhones on one Mac.
func twoPhoneFixture(t *testing.T) (*captureFixture, *fakeUSB, map[string]*usbPhone) {
	t.Helper()
	f := newCaptureFixture(t)
	usb := &fakeUSB{}
	phones := map[string]*usbPhone{}
	for _, udid := range []string{"00008120-PINK", "00008120-GRAY"} {
		phones[udid] = newUSBPhone(t, f, usb, udid)
		f.entries = append(f.entries, goios.DeviceEntry{Properties: goios.DeviceProperties{SerialNumber: udid, ConnectionType: "USB"}})
	}
	iosCaptureOpen = func(udid, name string) iosCaptureDevice {
		f.log.add("open:" + udid)
		return phones[udid].dev
	}
	newIOSWDARunner = func(udid, team, bundle string) iosWDARunner { return phones[udid].runner }
	t.Cleanup(func() {
		for udid := range phones {
			if dev := iosKept.take(udid); dev != nil {
				dev.Close()
			}
		}
	})
	return f, usb, phones
}

// The attach under test, with or without keeping the capture.
func attachPhone(t *testing.T, udid string, keep bool) (core.Driver, func()) {
	t.Helper()
	cfg := captureCfg(udid)
	cfg.KeepScreenCapture = keep
	driver, cleanup, err := CreateIOSDriver(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return driver, cleanup
}

func pressHome(d core.Driver) *core.CommandResult {
	return d.Execute(&flow.PressKeyStep{Key: "home"})
}

// Before: releasing one iPhone stops its capture, the bus re-enumerates,
// and the other iPhone's WebDriverAgent is gone. Its steps then fail as a
// lost WebDriverAgent, never as an app crashing on launch.
func TestIOSCapture_ReleaseWithoutKeepBreaksOtherPhone(t *testing.T) {
	_, usb, _ := twoPhoneFixture(t)
	_, cleanupPink := attachPhone(t, "00008120-PINK", false)
	gray, cleanupGray := attachPhone(t, "00008120-GRAY", false)
	defer cleanupGray()
	if r := pressHome(gray); !r.Success {
		t.Fatalf("gray before the release: %s %v", r.Message, r.Error)
	}

	cleanupPink()
	if got := usb.generation(); got != 1 {
		t.Fatalf("re-enumerations after the release: %d, want 1", got)
	}
	var last *core.CommandResult
	for i := 0; i < 5; i++ {
		last = pressHome(gray)
		if last.Success {
			t.Fatalf("gray step %d succeeded over a dead forward", i)
		}
	}
	if !strings.Contains(last.Message, wda.WDALostMarker) || strings.Contains(last.Message, "crashing on launch") {
		t.Fatalf("gray's failure: %s", last.Message)
	}
}

// After: with KeepScreenCapture (the daemon's attach) a release keeps the
// capture running, nothing re-enumerates, the other iPhone keeps working,
// and the next attach of the released iPhone reuses its capture without
// opening one or waiting for usbmux.
func TestIOSCapture_KeptAcrossAttachesSparesOtherPhone(t *testing.T) {
	f, usb, phones := twoPhoneFixture(t)
	pink, cleanupPink := attachPhone(t, "00008120-PINK", true)
	gray, cleanupGray := attachPhone(t, "00008120-GRAY", true)

	// A stream of Pink's held by the first lease.
	sess, err := core.Unwrap(pink).(core.Capturer).Capture()
	if err != nil {
		t.Fatal(err)
	}
	sub, err := sess.Subscribe(capture.Options{})
	if err != nil {
		t.Fatal(err)
	}

	cleanupPink()
	if got := usb.generation(); got != 0 {
		t.Fatalf("the release re-enumerated the bus %d times (stopped %v)", got, usb.stopped)
	}
	if f.log.count("capture-close:00008120-PINK") != 0 {
		t.Fatalf("pink's capture closed: %s", f.log)
	}
	select {
	case _, ok := <-sub.Packets():
		if ok {
			t.Fatal("the old lease's stream got a packet")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the old lease's stream was not ended")
	}
	if st, _ := phones["00008120-PINK"].dev.sess.State(); st != capture.StateCapturing {
		t.Fatalf("pink's kept capture is %s", st)
	}
	for i := 0; i < 5; i++ {
		if r := pressHome(gray); !r.Success {
			t.Fatalf("gray step %d after pink's release: %s %v", i, r.Message, r.Error)
		}
	}

	// Pink's next lease: no usbmux listing, lockdown, open or re-listing.
	before := f.log.String()
	pink2, cleanupPink2 := attachPhone(t, "00008120-PINK", true)
	if got := strings.TrimSpace(strings.TrimPrefix(f.log.String(), before)); got != "build start device-info" {
		t.Fatalf("re-attach calls %q", got)
	}
	if s, err := core.Unwrap(pink2).(core.Capturer).Capture(); err != nil || s != phones["00008120-PINK"].dev.sess {
		t.Fatalf("re-attach capture: %v %v", s, err)
	}
	cleanupPink2()
	cleanupGray()
	if got := usb.generation(); got != 0 {
		t.Fatalf("re-enumerations: %d", got)
	}
	if f.log.count("open:00008120-PINK") != 1 || f.log.count("open:00008120-GRAY") != 1 {
		t.Fatalf("opens: %s", f.log)
	}
}

// A kept capture that is lost (the device was unplugged) is closed and
// forgotten; the next attach opens a fresh one.
func TestIOSCapture_KeptCaptureLostIsReplaced(t *testing.T) {
	f, _, phones := twoPhoneFixture(t)
	_, cleanup := attachPhone(t, "00008120-PINK", true)
	cleanup()
	if f.log.count("capture-close:00008120-PINK") != 0 {
		t.Fatalf("closed at the release: %s", f.log)
	}
	// The kept capture's source fails (the helper lost the device): the
	// watch closes and forgets it.
	close(phones["00008120-PINK"].fail)
	deadline := time.Now().Add(2 * time.Second)
	for {
		iosKept.mu.Lock()
		_, still := iosKept.m["00008120-PINK"]
		iosKept.mu.Unlock()
		if !still {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the lost capture is still kept")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for f.log.count("capture-close:00008120-PINK") == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("the lost capture was not closed: %s", f.log)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if dev := iosKept.take("00008120-PINK"); dev != nil {
		t.Fatal("take returned a capture that no longer captures")
	}
	before := f.log.count("open:00008120-PINK")
	_, cleanup2 := attachPhone(t, "00008120-PINK", true)
	defer cleanup2()
	if f.log.count("open:00008120-PINK") != before+1 {
		t.Fatalf("no fresh open: %s", f.log)
	}
}

// Without KeepScreenCapture (`maestro-d test`) cleanup still closes the
// capture, and nothing is kept.
func TestIOSCapture_NoKeepCloses(t *testing.T) {
	f, _, _ := twoPhoneFixture(t)
	_, cleanup := attachPhone(t, "00008120-GRAY", false)
	cleanup()
	if f.log.count("capture-close:00008120-GRAY") != 1 {
		t.Fatalf("calls %s", f.log)
	}
	iosKept.mu.Lock()
	n := len(iosKept.m)
	iosKept.mu.Unlock()
	if n != 0 {
		t.Fatalf("kept %d captures", n)
	}
}
