package core

import (
	"fmt"
	"strings"
)

// DisplayDensityController is a driver that can change its Android device's
// display density (wm density). The executor runs setDisplayDensity and
// resetDisplayDensity through it, and resets the density when the session
// ends.
type DisplayDensityController interface {
	SetDisplayDensity(dpi int) error
	ResetDisplayDensity() error
}

// SetAndroidDensity runs `wm density dpi` on the device.
func SetAndroidDensity(sh AndroidShell, dpi int) error {
	return wmDensity(sh, fmt.Sprintf("wm density %d", dpi))
}

// ResetAndroidDensity runs `wm density reset`, back to the physical density.
func ResetAndroidDensity(sh AndroidShell) error {
	return wmDensity(sh, "wm density reset")
}

// wmDensity runs a wm density command. adb shell can exit 0 when wm fails,
// so its output is read for the failure too.
func wmDensity(sh AndroidShell, cmd string) error {
	out, err := sh.Shell(cmd)
	if err != nil {
		return fmt.Errorf("%s: %w", cmd, err)
	}
	if o := strings.TrimSpace(out); strings.Contains(o, "Error") || strings.Contains(o, "Exception") || strings.Contains(o, "Bad ") {
		return fmt.Errorf("%s: %s", cmd, o)
	}
	return nil
}
