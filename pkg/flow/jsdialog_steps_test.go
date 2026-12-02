package flow

import (
	"strings"
	"testing"
)

func TestJavascriptDialogSteps_Parse(t *testing.T) {
	s, err := ParseStep([]byte("javascriptDialog"), "t")
	if d, ok := s.(*JavascriptDialogStep); err != nil || !ok || d.DialogType != "" || d.EffectiveTimeoutMs() != DefaultJavascriptDialogTimeoutMs || d.Type() != StepJavascriptDialog || d.Describe() != "javascriptDialog" {
		t.Fatalf("%#v %v", s, err)
	}
	s, err = ParseStep([]byte("javascriptDialog: beforeunload"), "t")
	if d, ok := s.(*JavascriptDialogStep); err != nil || !ok || d.DialogType != "beforeunload" || d.Describe() != "javascriptDialog: beforeunload" {
		t.Fatalf("%#v %v", s, err)
	}
	s, err = ParseStep([]byte("javascriptDialog:\n  type: prompt\n  timeout: 500\n  output: dialog\n  optional: true"), "t")
	if d, ok := s.(*JavascriptDialogStep); err != nil || !ok || d.DialogType != "prompt" || d.EffectiveTimeoutMs() != 500 || d.Output != "dialog" || !d.IsOptional() {
		t.Fatalf("%#v %v", s, err)
	}
	if s, err := ParseStep([]byte("javascriptDialog: ${KIND}"), "t"); err != nil || s.(*JavascriptDialogStep).DialogType != "${KIND}" {
		t.Fatalf("a variable type: %v", err)
	}

	for y, accept := range map[string]bool{
		"answerJavascriptDialog: accept":           true,
		"answerJavascriptDialog: Dismiss":          false,
		"answerJavascriptDialog: true":             true,
		"answerJavascriptDialog: false":            false,
		"answerJavascriptDialog:\n  accept: false": false,
	} {
		s, err := ParseStep([]byte(y), "t")
		a, ok := s.(*AnswerJavascriptDialogStep)
		if err != nil || !ok || a.Accepts() != accept || a.Type() != StepAnswerJavascriptDialog {
			t.Fatalf("%q: %#v %v", y, s, err)
		}
	}
	s, err = ParseStep([]byte("answerJavascriptDialog:\n  accept: true\n  promptText: Grace"), "t")
	if a, ok := s.(*AnswerJavascriptDialogStep); err != nil || !ok || !a.Accepts() || a.PromptText != "Grace" || a.Describe() != `answerJavascriptDialog: accept with "<redacted, 5 chars>"` {
		t.Fatalf("%#v %v", s, err)
	}
}

func TestJavascriptDialogSteps_Refused(t *testing.T) {
	for y, want := range map[string]string{
		"javascriptDialog: popup":                    `javascriptDialog type must be one of alert, confirm, prompt, beforeunload, got "popup"`,
		"javascriptDialog:\n  type: [x]":             "cannot unmarshal",
		"answerJavascriptDialog: maybe":              `answerJavascriptDialog expects accept or dismiss, got "maybe"`,
		"answerJavascriptDialog:\n  promptText: Ada": "answerJavascriptDialog needs accept: true or false",
		"answerJavascriptDialog":                     "answerJavascriptDialog needs accept: true or false",
		"answerJavascriptDialog:\n  accept: [x]":     "cannot unmarshal",
	} {
		if _, err := ParseStep([]byte(y), "t"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", y, err, want)
		}
	}
}

func TestStepTypes_IncludeJavascriptDialogSteps(t *testing.T) {
	for _, s := range []StepType{StepJavascriptDialog, StepAnswerJavascriptDialog} {
		if !IsStepType(string(s)) {
			t.Errorf("%s not a step type", s)
		}
		found := false
		for _, k := range StepTypes() {
			found = found || k == s
		}
		if !found {
			t.Errorf("%s missing from StepTypes", s)
		}
	}
}
