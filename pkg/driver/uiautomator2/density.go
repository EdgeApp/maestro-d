package uiautomator2

// maestro-d: setDisplayDensity and resetDisplayDensity (core.DisplayDensityController).

import (
	"fmt"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
)

// SetDisplayDensity sets the display density with wm density over adb.
func (d *Driver) SetDisplayDensity(dpi int) error {
	if d.device == nil {
		return fmt.Errorf("setDisplayDensity needs adb access to the device")
	}
	return core.SetAndroidDensity(d.device, dpi)
}

// ResetDisplayDensity puts the physical display density back.
func (d *Driver) ResetDisplayDensity() error {
	if d.device == nil {
		return fmt.Errorf("resetDisplayDensity needs adb access to the device")
	}
	return core.ResetAndroidDensity(d.device)
}

var _ core.DisplayDensityController = (*Driver)(nil)
