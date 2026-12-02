package executor

import (
	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
	"github.com/devicelab-dev/maestro-runner/pkg/tracelog"
)

// redactResult scrubs the text a step typed (flow.TypedTexts) from the
// driver's answer before it reaches a report, an event, a log or the
// caller: drivers echo it ("Entered text: …"), and it may be a password.
// Every occurrence of the text becomes its "<redacted, N chars>"
// placeholder; the rest of the answer is kept.
func redactResult(step flow.Step, r *core.CommandResult) {
	if r == nil {
		return
	}
	secrets := flow.TypedTexts(step)
	if len(secrets) == 0 {
		return
	}
	r.Message = tracelog.RedactIn(r.Message, secrets...)
	if r.Error != nil {
		if msg := tracelog.RedactIn(r.Error.Error(), secrets...); msg != r.Error.Error() {
			r.Error = &redactedError{msg: msg, err: r.Error}
		}
	}
	if s, ok := r.Data.(string); ok {
		r.Data = tracelog.RedactIn(s, secrets...)
	}
	if e := r.Element; e != nil {
		c := *e
		c.Text = tracelog.RedactIn(c.Text, secrets...)
		c.AccessibilityLabel = tracelog.RedactIn(c.AccessibilityLabel, secrets...)
		if len(c.Attributes) > 0 {
			attrs := make(map[string]string, len(c.Attributes))
			for k, v := range c.Attributes {
				attrs[k] = tracelog.RedactIn(v, secrets...)
			}
			c.Attributes = attrs
		}
		r.Element = &c
	}
}

// redactedError is an error whose message had typed text scrubbed from it.
// It unwraps to the driver's error, so errors.Is/As still classify it.
type redactedError struct {
	msg string
	err error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.err }
