package flow

import "github.com/devicelab-dev/maestro-runner/pkg/tracelog"

// TypedTexts returns the text a step types or hands the device in its
// place — inputText's text, setClipboard's text, the promptText an
// answerJavascriptDialog types — which may be a password or a PIN. Reports,
// events and logs never carry it: Describe shows a placeholder instead, and
// the executor scrubs it from the driver's messages (RedactResult). The
// values are read after variable expansion when the step has run.
func TypedTexts(step Step) []string {
	var t string
	switch s := step.(type) {
	case *InputTextStep:
		t = s.Text
	case *SetClipboardStep:
		t = s.Text
	case *AnswerJavascriptDialogStep:
		t = s.PromptText
	}
	if t == "" {
		return nil
	}
	return []string{t}
}

// RedactText is the placeholder that stands for typed text:
// "<redacted, N chars>".
func RedactText(s string) string { return tracelog.RedactText(s) }
