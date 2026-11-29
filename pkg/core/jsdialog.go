package core

// maestro-d: a page's JavaScript dialogs (alert, confirm, prompt and the
// beforeunload warning), which only the browser has: the executor asks for
// this interface and answers UNSUPPORTED for any other driver.

import "github.com/devicelab-dev/maestro-runner/pkg/flow"

// JavascriptDialogs is a driver that can read and answer the JavaScript
// dialog open on its page.
type JavascriptDialogs interface {
	JavascriptDialog(step *flow.JavascriptDialogStep) *CommandResult
	AnswerJavascriptDialog(step *flow.AnswerJavascriptDialogStep) *CommandResult
}

// JavascriptDialogInfo is the dialog javascriptDialog answers, in the
// step's data.
type JavascriptDialogInfo struct {
	// Type is alert, confirm, prompt or beforeunload.
	Type string `json:"type"`
	// Message is the text the page gave the dialog (a beforeunload
	// warning's is the browser's own, often empty).
	Message string `json:"message"`
	// DefaultPrompt is the text a prompt starts with.
	DefaultPrompt string `json:"defaultPrompt"`
	// URL is the page that opened it.
	URL string `json:"url"`
}
