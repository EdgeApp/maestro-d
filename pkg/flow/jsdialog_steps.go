package flow

// maestro-d: reading and answering a page's JavaScript dialog (alert,
// confirm, prompt and the beforeunload warning) in the browser.

import (
	"fmt"
	"strings"
)

// JavaScript dialog types, as CDP's Page.javascriptDialogOpening names them.
const (
	JavascriptDialogAlert        = "alert"
	JavascriptDialogConfirm      = "confirm"
	JavascriptDialogPrompt       = "prompt"
	JavascriptDialogBeforeUnload = "beforeunload"
)

// JavascriptDialogTypes lists the dialog types javascriptDialog's type takes.
var JavascriptDialogTypes = []string{JavascriptDialogAlert, JavascriptDialogConfirm, JavascriptDialogPrompt, JavascriptDialogBeforeUnload}

// DefaultJavascriptDialogTimeoutMs is how long javascriptDialog waits for a dialog to open when the step names no timeout.
const DefaultJavascriptDialogTimeoutMs = 2000

// JavascriptDialogStep reads the JavaScript dialog open on the current browser tab, waiting up to timeout (default 2000 ms) for one to open, as data {type, message, defaultPrompt, url}; type is alert, confirm, prompt or beforeunload. It fails when none opens, or when type: names another kind. A dialog stays open for this step while no other step runs, and while openLink, openBrowser, launchApp or back navigates (a beforeunload warning: the navigation waits for answerJavascriptDialog); any other step accepts it first. The browser (cdp) only; other drivers answer UNSUPPORTED.
type JavascriptDialogStep struct {
	BaseStep   `yaml:",inline"`
	DialogType string `yaml:"type"`   // The kind the dialog must be: alert, confirm, prompt or beforeunload (default any)
	Output     string `yaml:"output"` // Variable that receives the dialog as JSON
}

// Describe names the expected kind.
func (s *JavascriptDialogStep) Describe() string {
	if s.DialogType == "" {
		return "javascriptDialog"
	}
	return "javascriptDialog: " + s.DialogType
}

// EffectiveTimeoutMs is how long the step waits for a dialog to open.
func (s *JavascriptDialogStep) EffectiveTimeoutMs() int {
	if s.TimeoutMs > 0 {
		return s.TimeoutMs
	}
	return DefaultJavascriptDialogTimeoutMs
}

// AnswerJavascriptDialogStep accepts (accept: true) or dismisses (accept: false) the JavaScript dialog open on the current browser tab, typing promptText into a prompt first; the bare form is accept or dismiss. Accepting a beforeunload warning lets the navigation that raised it finish, and the step waits for that page to load; dismissing it keeps the page. It fails when no dialog is open, and when promptText is given for a dialog that is not a prompt. The browser (cdp) only; other drivers answer UNSUPPORTED.
type AnswerJavascriptDialogStep struct {
	BaseStep   `yaml:",inline"`
	Accept     *bool  `yaml:"accept"`     // true to accept (OK, Leave), false to dismiss (Cancel, Stay)
	PromptText string `yaml:"promptText"` // The text a prompt answers with (a prompt only)
}

// Accepts reports whether the step accepts the dialog.
func (s *AnswerJavascriptDialogStep) Accepts() bool { return s.Accept != nil && *s.Accept }

// Describe names the answer.
func (s *AnswerJavascriptDialogStep) Describe() string {
	if !s.Accepts() {
		return "answerJavascriptDialog: dismiss"
	}
	if s.PromptText != "" {
		return fmt.Sprintf("answerJavascriptDialog: accept with %q", RedactText(s.PromptText))
	}
	return "answerJavascriptDialog: accept"
}

// ValidateJavascriptDialog checks type: names a dialog kind (a variable is
// checked once expanded).
func ValidateJavascriptDialog(s *JavascriptDialogStep) error {
	t := strings.TrimSpace(s.DialogType)
	if t == "" || strings.Contains(t, "${") {
		return nil
	}
	for _, k := range JavascriptDialogTypes {
		if t == k {
			return nil
		}
	}
	return fmt.Errorf("javascriptDialog type must be one of %s, got %q", strings.Join(JavascriptDialogTypes, ", "), s.DialogType)
}

// answerJavascriptDialogScalar reads answerJavascriptDialog's bare form:
// accept or true, dismiss or false.
func answerJavascriptDialogScalar(v string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "accept", "true":
		return true, nil
	case "dismiss", "false":
		return false, nil
	}
	return false, fmt.Errorf("answerJavascriptDialog expects accept or dismiss, got %q", v)
}

// ValidateAnswerJavascriptDialog checks the map form named accept:.
func ValidateAnswerJavascriptDialog(s *AnswerJavascriptDialogStep) error {
	if s.Accept == nil {
		return fmt.Errorf("answerJavascriptDialog needs accept: true or false")
	}
	return nil
}
