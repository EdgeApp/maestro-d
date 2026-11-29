package executor

// maestro-d: javascriptDialog and answerJavascriptDialog, for a driver that
// has a page's JavaScript dialogs (core.JavascriptDialogs: the browser).
// Anything else answers UNSUPPORTED.

import (
	"encoding/json"
	"fmt"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

func (fr *FlowRunner) executeJavascriptDialogStep(step flow.Step) *core.CommandResult {
	h, ok := core.Unwrap(fr.driver).(core.JavascriptDialogs)
	if !ok {
		return unsupportedResult(fmt.Sprintf("%s: the %s driver has no JavaScript dialogs; only the browser does", step.Type(), driverPlatform(fr.driver)))
	}
	switch s := step.(type) {
	case *flow.JavascriptDialogStep:
		if err := flow.ValidateJavascriptDialog(s); err != nil {
			return errorResult(&UsageError{Err: err})
		}
		res := h.JavascriptDialog(s)
		if res.Success && s.Output != "" {
			if raw, err := json.Marshal(res.Data); err == nil {
				fr.script.SetVariable(s.Output, string(raw))
			}
		}
		return res
	case *flow.AnswerJavascriptDialogStep:
		return h.AnswerJavascriptDialog(s)
	}
	return unsupportedResult(fmt.Sprintf("%s is not a JavaScript dialog step", step.Describe()))
}
