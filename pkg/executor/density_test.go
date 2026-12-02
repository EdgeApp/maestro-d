package executor

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devicelab-dev/maestro-runner/pkg/driver/mock"
)

// densityDriver is the mock driver with a display density it can change.
type densityDriver struct {
	*mock.Driver
	mu      sync.Mutex
	calls   []string
	failSet bool
	block   chan struct{}
}

func (d *densityDriver) SetDisplayDensity(dpi int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, "set "+strconv.Itoa(dpi))
	if d.failSet {
		return errors.New("wm: device offline")
	}
	return nil
}

func (d *densityDriver) ResetDisplayDensity() error {
	if d.block != nil {
		<-d.block
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, "reset")
	return nil
}

func (d *densityDriver) seen() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return strings.Join(d.calls, ", ")
}

func densitySession(t *testing.T, d *densityDriver, env map[string]string) *Session {
	t.Helper()
	s, err := NewSession(context.Background(), d, RunnerConfig{OutputDir: t.TempDir(), Env: env}, SessionConfig{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestDisplayDensity_SetResetAndSessionEnd(t *testing.T) {
	for _, c := range []struct {
		name  string
		steps []string
		want  string // the driver calls, steps then cleanup
	}{
		{"nothing set", nil, ""},
		{"set", []string{"setDisplayDensity: 420"}, "set 420, reset"},
		{"set from a variable", []string{"setDisplayDensity:\n  density: ${DPI}"}, "set 320, reset"},
		{"reset by the flow", []string{"setDisplayDensity: 420", "resetDisplayDensity"}, "set 420, reset"},
		{"reset, then set again", []string{"setDisplayDensity: 420", "resetDisplayDensity", "setDisplayDensity: 480"}, "set 420, reset, set 480, reset"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := &densityDriver{Driver: mock.New(mock.Config{Platform: "android"})}
			s := densitySession(t, d, map[string]string{"DPI": "320"})
			for _, y := range c.steps {
				if out := s.Execute(context.Background(), mustStep(t, y)); !out.Success {
					t.Fatalf("%s: %+v", y, out)
				}
			}
			s.Cleanup(context.Background())
			s.Cleanup(context.Background()) // nothing more
			if got := d.seen(); got != c.want {
				t.Errorf("calls = %q, want %q", got, c.want)
			}
		})
	}
}

// A set that failed may have applied: the session's end still resets it.
func TestDisplayDensity_FailedSetIsStillReset(t *testing.T) {
	d := &densityDriver{Driver: mock.New(mock.Config{Platform: "android"}), failSet: true}
	s := densitySession(t, d, nil)
	if out := s.Execute(context.Background(), mustStep(t, "setDisplayDensity: 420")); out.Success {
		t.Fatal("a failed wm density succeeded")
	}
	s.Cleanup(context.Background())
	if got := d.seen(); got != "set 420, reset" {
		t.Errorf("calls = %q", got)
	}
}

func TestDisplayDensity_BadValueIsUsage(t *testing.T) {
	d := &densityDriver{Driver: mock.New(mock.Config{Platform: "android"})}
	s := densitySession(t, d, map[string]string{"DPI": "huge"})
	out := s.Execute(context.Background(), mustStep(t, "setDisplayDensity: ${DPI}"))
	if out.Success || out.Code != codeUsage {
		t.Fatalf("outcome = %+v", out)
	}
	if d.seen() != "" {
		t.Errorf("calls = %q", d.seen())
	}
}

func TestDisplayDensity_UnsupportedDriver(t *testing.T) {
	s, err := NewSession(context.Background(), mock.New(mock.Config{Platform: "ios"}), RunnerConfig{OutputDir: t.TempDir()}, SessionConfig{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	out := s.Execute(context.Background(), mustStep(t, "setDisplayDensity: 420"))
	if out.Success || out.Code != codeUnsupported || !strings.Contains(out.Message, "Android") {
		t.Fatalf("outcome = %+v", out)
	}
}

// A reset that hangs is abandoned at the cleanup's bound.
func TestDisplayDensity_CleanupIsBounded(t *testing.T) {
	shortCleanup(t, 50*time.Millisecond)
	block := make(chan struct{})
	defer close(block)
	d := &densityDriver{Driver: mock.New(mock.Config{Platform: "android"})}
	s := densitySession(t, d, nil)
	s.Execute(context.Background(), mustStep(t, "setDisplayDensity: 420"))
	d.block = block
	start := time.Now()
	s.Cleanup(context.Background())
	if time.Since(start) > 2*time.Second {
		t.Fatalf("cleanup took %s", time.Since(start))
	}
}
