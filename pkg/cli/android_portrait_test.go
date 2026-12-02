package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
)

// rotationShell keeps the two rotation settings; its first user_rotation
// write is followed by auto-rotate turning back on, as a UiAutomation
// shutdown does.
type rotationShell struct {
	accel, rot string
	restored   bool
	log        []string
}

func (s *rotationShell) Shell(cmd string) (string, error) {
	s.log = append(s.log, cmd)
	switch cmd {
	case "settings put system accelerometer_rotation 0":
		s.accel = "0"
	case "settings put system user_rotation 0":
		s.rot = "0"
		if !s.restored {
			s.restored, s.accel = true, "1"
		}
	case "settings get system accelerometer_rotation":
		return s.accel, nil
	case "settings get system user_rotation":
		return s.rot, nil
	}
	return "", nil
}

// A detach stops the instrumentation first, then leaves auto-rotate off and
// the screen in portrait, even when the shutdown turned auto-rotate on.
func TestPortraitAfterCleanup(t *testing.T) {
	prev := core.AndroidPortraitSettle
	core.AndroidPortraitSettle = time.Millisecond
	defer func() { core.AndroidPortraitSettle = prev }()

	sh := &rotationShell{accel: "1", rot: "1"}
	stopped := false
	portraitAfter(func() { stopped = true; sh.log = append(sh.log, "stop") }, sh)()
	if !stopped || sh.log[0] != "stop" {
		t.Fatalf("cleanup did not run first: %v", sh.log)
	}
	if sh.accel != "0" || sh.rot != "0" {
		t.Errorf("auto-rotate %s, user_rotation %s; want 0 and 0 (%s)", sh.accel, sh.rot, strings.Join(sh.log, "; "))
	}
	portraitAfter(nil, &rotationShell{})() // a nil cleanup is fine
}
