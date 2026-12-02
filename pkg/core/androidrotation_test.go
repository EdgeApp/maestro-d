package core

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// settingsShell is a device whose system settings live in a map. restore,
// when set, runs after each write the way a UiAutomation shutdown does,
// turning auto-rotate back on, until it has run restoreTimes times.
type settingsShell struct {
	settings     map[string]string
	commands     []string
	restoreTimes int
	failPut      bool
}

func (s *settingsShell) Shell(cmd string) (string, error) {
	s.commands = append(s.commands, cmd)
	f := strings.Fields(cmd)
	switch {
	case len(f) == 5 && f[1] == "put":
		if s.failPut {
			return "", errors.New("adb: device offline")
		}
		s.settings[f[3]] = f[4]
		if f[3] == "user_rotation" && s.restoreTimes > 0 {
			s.restoreTimes--
			s.settings["accelerometer_rotation"] = "1"
		}
		return "", nil
	case len(f) == 4 && f[1] == "get":
		return s.settings[f[3]] + "\n", nil
	}
	return "", nil
}

func TestSetAndroidUserRotationWritesBoth(t *testing.T) {
	sh := &settingsShell{settings: map[string]string{"accelerometer_rotation": "1"}}
	if err := SetAndroidUserRotation(sh, 1); err != nil {
		t.Fatal(err)
	}
	if sh.settings["accelerometer_rotation"] != "0" || sh.settings["user_rotation"] != "1" {
		t.Errorf("settings = %v", sh.settings)
	}
	if err := SetAndroidUserRotation(sh, 4); err == nil {
		t.Error("rotation 4 accepted")
	}
}

func TestLockAndroidPortraitRewritesAfterRestore(t *testing.T) {
	prev := AndroidPortraitSettle
	AndroidPortraitSettle = time.Millisecond
	defer func() { AndroidPortraitSettle = prev }()

	sh := &settingsShell{settings: map[string]string{"accelerometer_rotation": "1", "user_rotation": "1"}, restoreTimes: 1}
	if err := LockAndroidPortrait(sh); err != nil {
		t.Fatal(err)
	}
	if sh.settings["accelerometer_rotation"] != "0" || sh.settings["user_rotation"] != "0" {
		t.Errorf("settings = %v", sh.settings)
	}

	// A restore that keeps winning is reported, after three tries.
	sh = &settingsShell{settings: map[string]string{}, restoreTimes: 10}
	if err := LockAndroidPortrait(sh); err == nil || !strings.Contains(err.Error(), "auto-rotate") {
		t.Errorf("err = %v", err)
	}
	sh = &settingsShell{settings: map[string]string{}, failPut: true}
	if err := LockAndroidPortrait(sh); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Errorf("err = %v", err)
	}
}

type densityShell struct {
	out      string
	commands []string
}

func (s *densityShell) Shell(cmd string) (string, error) {
	s.commands = append(s.commands, cmd)
	return s.out, nil
}

func TestAndroidDensityCommands(t *testing.T) {
	sh := &densityShell{}
	if err := SetAndroidDensity(sh, 420); err != nil {
		t.Fatal(err)
	}
	if err := ResetAndroidDensity(sh); err != nil {
		t.Fatal(err)
	}
	if strings.Join(sh.commands, "; ") != "wm density 420; wm density reset" {
		t.Errorf("commands = %v", sh.commands)
	}
	// wm's own failure, with adb exiting 0, is an error.
	sh.out = "Error: SecurityException: Shell does not have permission"
	if err := SetAndroidDensity(sh, 420); err == nil || !strings.Contains(err.Error(), "SecurityException") {
		t.Errorf("err = %v", err)
	}
}
