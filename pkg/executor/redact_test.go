package executor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
	"github.com/devicelab-dev/maestro-runner/pkg/report"
)

// secretPW is a stand-in password; no report, event or log may carry it.
const secretPW = "Tr0ub4dor&3"

// echoingDriver answers text steps the way real drivers do: it echoes the
// typed text in its message, its error and the element it typed into.
func echoingDriver(fail bool) *mockDriver {
	return &mockDriver{executeFunc: func(step flow.Step) *core.CommandResult {
		var text string
		switch s := step.(type) {
		case *flow.InputTextStep:
			text = s.Text
		case *flow.SetClipboardStep:
			text = s.Text
		default:
			return &core.CommandResult{Success: true}
		}
		elem := &core.ElementInfo{ID: "password", Text: text, Attributes: map[string]string{"value": text, "class": "EditText"}}
		if fail {
			return &core.CommandResult{Success: false, Error: fmt.Errorf("failed to input text %q: %w", text, errSentinel),
				Message: "Failed to input text: " + text, Element: elem}
		}
		return &core.CommandResult{Success: true, Message: "Entered text: " + text, Element: elem, Data: text}
	}}
}

var errSentinel = errors.New("sentinel")

// filesHolding lists the files under dir whose bytes contain s.
func filesHolding(t *testing.T, dir, s string) []string {
	t.Helper()
	var hits []string
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		if b, _ := os.ReadFile(p); strings.Contains(string(b), s) {
			hits = append(hits, p)
		}
		return nil
	})
	return hits
}

func TestRedactResult(t *testing.T) {
	r := echoingDriver(true).Execute(&flow.InputTextStep{Text: secretPW})
	redactResult(&flow.InputTextStep{Text: secretPW}, r)
	ph := "<redacted, 11 chars>"
	if r.Message != "Failed to input text: "+ph {
		t.Errorf("Message = %q", r.Message)
	}
	if strings.Contains(r.Error.Error(), secretPW) || !strings.Contains(r.Error.Error(), ph) {
		t.Errorf("Error = %q", r.Error)
	}
	if !errors.Is(r.Error, errSentinel) {
		t.Errorf("the redacted error no longer unwraps to the driver's")
	}
	if r.Element.Text != ph || r.Element.Attributes["value"] != ph || r.Element.Attributes["class"] != "EditText" || r.Element.ID != "password" {
		t.Errorf("Element = %+v", r.Element)
	}

	// A step that types nothing keeps its answer as it is.
	tap := &core.CommandResult{Success: true, Message: "Tapped " + secretPW}
	redactResult(&flow.TapOnStep{}, tap)
	if tap.Message != "Tapped "+secretPW {
		t.Errorf("tapOn message changed: %q", tap.Message)
	}
	redactResult(&flow.InputTextStep{Text: secretPW}, nil) // no panic
}

// A top-level flow (executeStep) writes no typed text to its report, even
// when the text came from a variable and the step failed.
func TestRunner_RedactsTypedTextInReports(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("fail=%v", fail), func(t *testing.T) {
			dir := t.TempDir()
			runner := New(echoingDriver(fail), RunnerConfig{OutputDir: dir, Artifacts: ArtifactNever,
				Env: map[string]string{"PW": secretPW}, Device: report.Device{ID: "test"}, DriverName: "mock"})
			f, err := flow.Parse([]byte("appId: com.test\n---\n- inputText: ${PW}\n- setClipboard: \""+secretPW+"\"\n- runFlow:\n    commands:\n      - inputText: ${PW}\n"), "pw.yaml")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := runner.Run(context.Background(), []flow.Flow{*f}); err != nil {
				t.Fatal(err)
			}
			if hits := filesHolding(t, dir, secretPW); len(hits) > 0 {
				t.Errorf("typed text written to %v", hits)
			}
			// JSON reports escape the placeholder's angle brackets.
			if hits := filesHolding(t, dir, "redacted, "); len(hits) == 0 {
				t.Errorf("no file records the placeholder")
			}
		})
	}
}

// A daemon session (executeLocked → executeNestedStep) returns and writes
// no typed text, and keeps the step's other fields.
func TestSession_RedactsTypedText(t *testing.T) {
	dir := t.TempDir()
	s, err := NewSession(context.Background(), echoingDriver(false), RunnerConfig{OutputDir: dir, Artifacts: ArtifactNever,
		Env: map[string]string{"PW": secretPW}}, SessionConfig{Name: "redact"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	out := s.Execute(context.Background(), mustStep(t, "inputText: ${PW}"))
	if !out.Success {
		t.Fatalf("inputText failed: %+v", out)
	}
	ph := "<redacted, 11 chars>"
	if out.Message != "Entered text: "+ph || out.Element == nil || out.Element.Text != ph || out.Element.ID != "password" {
		t.Errorf("outcome = %+v (element %+v)", out, out.Element)
	}
	if strings.Contains(out.Description, secretPW) || strings.Contains(fmt.Sprint(out.Data), secretPW) {
		t.Errorf("outcome carries the text: %q %v", out.Description, out.Data)
	}
	s.Close()
	if hits := filesHolding(t, dir, secretPW); len(hits) > 0 {
		t.Errorf("typed text written to %v", hits)
	}
}
