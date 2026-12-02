package core

import (
	"fmt"
	"strings"
	"time"
)

// AndroidShell runs an adb shell command on an Android device.
type AndroidShell interface {
	Shell(cmd string) (string, error)
}

// SetAndroidUserRotation turns auto-rotate off (accelerometer_rotation 0)
// and turns the screen to rotation (user_rotation: 0 portrait, 1 landscape
// left, 2 upside down, 3 landscape right). Both settings are always written:
// a rotation with auto-rotate left on is undone by the next turn of the
// phone.
func SetAndroidUserRotation(sh AndroidShell, rotation int) error {
	if rotation < 0 || rotation > 3 {
		return fmt.Errorf("user_rotation must be 0–3, got %d", rotation)
	}
	if _, err := sh.Shell("settings put system accelerometer_rotation 0"); err != nil {
		return fmt.Errorf("turn auto-rotate off: %w", err)
	}
	if _, err := sh.Shell(fmt.Sprintf("settings put system user_rotation %d", rotation)); err != nil {
		return fmt.Errorf("set user_rotation %d: %w", rotation, err)
	}
	return nil
}

// AndroidPortraitSettle is how long LockAndroidPortrait waits after writing
// the settings before reading them back.
var AndroidPortraitSettle = 300 * time.Millisecond

// LockAndroidPortrait leaves the device with auto-rotate off and the screen
// in portrait, and checks that it stays so. It runs when a UiAutomator2 (or
// devicelab) session stops: the instrumentation's UiAutomation connection
// restores, as it shuts down, the rotation state it found when it connected,
// which turns auto-rotate back on (on a Pixel 8 on Android 16, every lease
// and release did). That restore can land after the force-stop returns, so
// the settings are written, read back after AndroidPortraitSettle, and
// written again, up to three times.
func LockAndroidPortrait(sh AndroidShell) error {
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		if err := SetAndroidUserRotation(sh, 0); err != nil {
			last = err
			continue
		}
		time.Sleep(AndroidPortraitSettle)
		accel, aerr := sh.Shell("settings get system accelerometer_rotation")
		rot, rerr := sh.Shell("settings get system user_rotation")
		if aerr == nil && rerr == nil && strings.TrimSpace(accel) == "0" && strings.TrimSpace(rot) == "0" {
			return nil
		}
		last = fmt.Errorf("auto-rotate %q, user_rotation %q after writing 0 and 0", strings.TrimSpace(accel), strings.TrimSpace(rot))
	}
	return last
}
