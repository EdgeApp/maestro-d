package uiautomator2

import (
	"strings"
	"testing"
	"time"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

// wmShell records commands and answers `wm size` with size.
type wmShell struct {
	size     string
	commands []string
}

func (s *wmShell) Shell(cmd string) (string, error) {
	s.commands = append(s.commands, cmd)
	if cmd == "wm size" {
		return s.size, nil
	}
	return "", nil
}

func fastOrientationSettle(t *testing.T) {
	t.Helper()
	prev := orientationSettle
	orientationSettle = 50 * time.Millisecond
	t.Cleanup(func() { orientationSettle = prev })
}

// Every orientation writes both settings, PORTRAIT and LANDSCAPE included.
func TestSetOrientationWritesBothSettings(t *testing.T) {
	fastOrientationSettle(t)
	for name, rot := range map[string]string{"PORTRAIT": "0", "landscape": "1", "LANDSCAPE_LEFT": "1", "UPSIDE_DOWN": "2", "LANDSCAPE_RIGHT": "3"} {
		sh := &wmShell{size: "Physical size: 1080x2400\n"}
		client := &MockUIA2Client{}
		d := &Driver{client: client, device: sh}
		if r := d.setOrientation(&flow.SetOrientationStep{Orientation: name}); !r.Success {
			t.Fatalf("%s: %v", name, r.Error)
		}
		want := []string{"settings put system accelerometer_rotation 0", "settings put system user_rotation " + rot}
		if len(sh.commands) < 2 || sh.commands[0] != want[0] || sh.commands[1] != want[1] {
			t.Errorf("%s: commands = %v, want %v first", name, sh.commands, want)
		}
		if len(client.setOrientationCalls) != 0 {
			t.Errorf("%s: went through UiAutomator's rotation too: %v", name, client.setOrientationCalls)
		}
	}
}

// After a turn to landscape the cached size is the landscape one, so a tap
// at x 2000 on a 1080x2400 phone is on the screen.
func TestSetOrientationRefreshesScreenSize(t *testing.T) {
	fastOrientationSettle(t)
	sh := &wmShell{size: "Physical size: 1080x2400\n"}
	client := &MockUIA2Client{orientationData: "LANDSCAPE"}
	info := &core.PlatformInfo{ScreenWidth: 1080, ScreenHeight: 2400}
	d := &Driver{client: client, device: sh, info: info}
	if r := d.setOrientation(&flow.SetOrientationStep{Orientation: "LANDSCAPE"}); !r.Success {
		t.Fatal(r.Error)
	}
	if w, h, _ := d.screenSize(); w != 2400 || h != 1080 {
		t.Errorf("screen size = %dx%d, want 2400x1080", w, h)
	}

	client.orientationData = "PORTRAIT"
	if r := d.setOrientation(&flow.SetOrientationStep{Orientation: "PORTRAIT"}); !r.Success {
		t.Fatal(r.Error)
	}
	if w, h, _ := d.screenSize(); w != 1080 || h != 2400 {
		t.Errorf("screen size = %dx%d, want 1080x2400", w, h)
	}
}

// An override size (wm size N) wins over the physical one; an app that
// keeps portrait keeps the portrait size.
func TestRefreshScreenSizeOverrideAndLockedApp(t *testing.T) {
	fastOrientationSettle(t)
	sh := &wmShell{size: "Physical size: 1080x2400\nOverride size: 720x1600\n"}
	client := &MockUIA2Client{orientationData: "PORTRAIT"}
	d := &Driver{client: client, device: sh, info: &core.PlatformInfo{ScreenWidth: 1080, ScreenHeight: 2400}}
	d.refreshScreenSize(1)
	if w, h, _ := d.screenSize(); w != 720 || h != 1600 {
		t.Errorf("screen size = %dx%d, want 720x1600 (the display stayed portrait)", w, h)
	}
}

func TestParseWMSize(t *testing.T) {
	for out, want := range map[string][2]int{
		"Physical size: 1080x2400":                            {1080, 2400},
		"Physical size: 1080x2400\r\nOverride size: 720x1600": {720, 1600},
		"garbage": {0, 0},
	} {
		w, h, ok := parseWMSize(strings.ReplaceAll(out, "\r", ""))
		if w != want[0] || h != want[1] || ok != (want[0] > 0) {
			t.Errorf("parseWMSize(%q) = %d, %d, %v", out, w, h, ok)
		}
	}
}
