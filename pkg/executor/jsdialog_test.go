package executor

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

type dialogDriver struct {
	mockDriver
	read     []*flow.JavascriptDialogStep
	answered []*flow.AnswerJavascriptDialogStep
	result   *core.CommandResult
}

func (h *dialogDriver) JavascriptDialog(s *flow.JavascriptDialogStep) *core.CommandResult {
	h.read = append(h.read, s)
	if h.result != nil {
		return h.result
	}
	return &core.CommandResult{Success: true, Data: core.JavascriptDialogInfo{Type: "beforeunload", URL: "https://app.example.test/"}}
}

func (h *dialogDriver) AnswerJavascriptDialog(s *flow.AnswerJavascriptDialogStep) *core.CommandResult {
	h.answered = append(h.answered, s)
	return &core.CommandResult{Success: true}
}

// javascriptDialog and answerJavascriptDialog reach a driver that has them,
// through a wrapper and in a nested flow, with variables expanded and the
// dialog stored in output; any other driver answers UNSUPPORTED.
func TestJavascriptDialog_DriverSupport(t *testing.T) {
	var clip []string
	h := &dialogDriver{mockDriver: mockDriver{platformFunc: platform("web", false), executeFunc: func(s flow.Step) *core.CommandResult {
		if c, ok := s.(*flow.SetClipboardStep); ok {
			clip = append(clip, c.Text)
		}
		return &core.CommandResult{Success: true}
	}}}
	s := deviceSession(t, wrappedDriver{h}, SessionConfig{Env: map[string]string{"KIND": "beforeunload", "NAME": "Ada"}})
	for _, y := range []string{
		"javascriptDialog:\n  type: ${KIND}\n  output: dialog",
		"setClipboard: ${dialog}",
		"answerJavascriptDialog:\n  accept: true\n  promptText: ${NAME}",
		"runFlow:\n  commands:\n    - javascriptDialog\n    - answerJavascriptDialog: dismiss",
	} {
		if out := s.Execute(context.Background(), mustStep(t, y)); !out.Success {
			t.Fatalf("%s: %+v %+v", y, out, out.Error)
		}
	}
	if len(h.read) != 2 || h.read[0].DialogType != "beforeunload" || len(h.answered) != 2 || h.answered[0].PromptText != "Ada" || !h.answered[0].Accepts() || h.answered[1].Accepts() {
		t.Fatalf("read %+v answered %+v", h.read, h.answered)
	}
	var got core.JavascriptDialogInfo
	if len(clip) != 1 || json.Unmarshal([]byte(clip[0]), &got) != nil || got.Type != "beforeunload" || got.URL != "https://app.example.test/" {
		t.Fatalf("output = %q", clip)
	}

	// A type that expands to no dialog kind is USAGE.
	s = deviceSession(t, h, SessionConfig{Env: map[string]string{"KIND": "popup"}})
	out := s.Execute(context.Background(), mustStep(t, "javascriptDialog: ${KIND}"))
	if out.Success || out.Code != codeUsage || !strings.Contains(out.Error.Message, "javascriptDialog type must be one of alert, confirm, prompt, beforeunload") {
		t.Fatalf("usage: %+v %+v", out, out.Error)
	}
	// A failure is the driver's, and stores nothing.
	h.result = &core.CommandResult{Success: false, Message: "no JavaScript dialog opened within 2000ms"}
	if out := s.Execute(context.Background(), mustStep(t, "javascriptDialog:\n  output: d2")); out.Success {
		t.Fatalf("failure: %+v", out)
	}

	for _, p := range []string{"android", "ios", "macos"} {
		d, ran := recorder(p)
		s := deviceSession(t, d, SessionConfig{})
		for _, y := range []string{"javascriptDialog", "answerJavascriptDialog: accept"} {
			out := s.Execute(context.Background(), mustStep(t, y))
			if out.Success || out.Code != codeUnsupported || !strings.Contains(out.Error.Message, "has no JavaScript dialogs; only the browser does") || len(*ran) != 0 {
				t.Fatalf("%s %s: %+v %+v", p, y, out, out.Error)
			}
		}
	}
}
