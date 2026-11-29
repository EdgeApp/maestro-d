package uiautomator2

import (
	"testing"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

func TestSwipeStartEndPointsAndPercent(t *testing.T) {
	tests := []struct {
		name       string
		start, end string
		want       string
	}{
		{"points on a 390x844 screen", "290,713", "290,300", "input swipe 290 713 290 300 100"},
		{"percent", "50%, 80%", "50%, 20%", "input swipe 195 675 195 168 100"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shell := &MockShellExecutor{}
			d := New(&MockUIA2Client{}, &core.PlatformInfo{ScreenWidth: 390, ScreenHeight: 844}, shell)
			if r := d.swipe(&flow.SwipeStep{Start: tt.start, End: tt.end, Duration: 100}); !r.Success {
				t.Fatalf("swipe failed: %v", r.Error)
			}
			if len(shell.commands) != 1 || shell.commands[0] != tt.want {
				t.Errorf("commands %q, want %q", shell.commands, tt.want)
			}
		})
	}
}

func TestSwipeStartEndRejectsMixedAndOffScreen(t *testing.T) {
	for _, s := range []flow.SwipeStep{{Start: "50%, 713", End: "290, 300"}, {Start: "290, 713", End: "400, 300"}, {Start: "290, 713"}} {
		shell := &MockShellExecutor{}
		d := New(&MockUIA2Client{}, &core.PlatformInfo{ScreenWidth: 390, ScreenHeight: 844}, shell)
		if r := d.swipe(&s); r.Success {
			t.Errorf("swipe %+v succeeded, want an error", s)
		}
		if len(shell.commands) != 0 {
			t.Errorf("swipe %+v ran %q despite the error", s, shell.commands)
		}
	}
}
