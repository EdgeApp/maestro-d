package cdp

import (
	"testing"

	"github.com/go-rod/rod/lib/launcher/flags"
)

func TestBaseLauncherKeepsCoveredAndBackgroundPagesRunning(t *testing.T) {
	for _, headless := range []bool{true, false} {
		l := baseLauncher(headless)
		for _, name := range []string{
			"disable-background-timer-throttling",
			"disable-backgrounding-occluded-windows",
			"disable-renderer-backgrounding",
		} {
			if !l.Has(flags.Flag(name)) {
				t.Errorf("headless=%v: launcher lacks --%s", headless, name)
			}
		}
	}
}
