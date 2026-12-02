package uiautomator2

import (
	"testing"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
)

type densityRec struct{ commands []string }

func (r *densityRec) Shell(cmd string) (string, error) {
	r.commands = append(r.commands, cmd)
	return "", nil
}

func TestDisplayDensity(t *testing.T) {
	sh := &densityRec{}
	var c core.DisplayDensityController = &Driver{device: sh}
	if err := c.SetDisplayDensity(320); err != nil {
		t.Fatal(err)
	}
	if err := c.ResetDisplayDensity(); err != nil {
		t.Fatal(err)
	}
	if len(sh.commands) != 2 || sh.commands[0] != "wm density 320" || sh.commands[1] != "wm density reset" {
		t.Errorf("commands = %v", sh.commands)
	}
	none := &Driver{}
	if none.SetDisplayDensity(320) == nil || none.ResetDisplayDensity() == nil {
		t.Error("a driver without adb changed the density")
	}
}
