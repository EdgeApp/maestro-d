package cdp

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/go-rod/rod/lib/input"
)

// textRun is a stretch of inputText's text sent one way: as key presses
// (keys) or through CDP Input.insertText (text).
type textRun struct {
	keys []input.Key
	text string
}

// isInsert reports whether the run goes through Input.insertText.
func (r textRun) isInsert() bool { return r.text != "" }

// keyForRune returns the go-rod key that types r, and whether there is one.
// Only ASCII has keys on go-rod's US layout: its key table also holds
// synthetic codes from 256 up (keyCode + (location+1)*256) for named keys,
// so a rune such as U+0151 must not be looked up there or it would press an
// unrelated key. A newline is typed as Enter.
func keyForRune(r rune) (input.Key, bool) {
	if r == '\n' {
		return input.Enter, true
	}
	if r > unicode.MaxASCII {
		return 0, false
	}
	k := input.Key(r)
	if !keyDefined(k) {
		return 0, false
	}
	return k, true
}

// keyDefined reports whether go-rod knows k, which Key.Info answers by
// panicking "key not defined".
func keyDefined(k input.Key) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	_ = k.Info()
	return true
}

// extendsPrevious reports whether r joins the character before it into one
// grapheme: combining marks, variation selectors, the zero-width joiner, the
// keycap mark, emoji skin-tone modifiers and tag characters. A key-typeable
// rune followed by one ("1️⃣", "é") is inserted with it, so the
// grapheme reaches the page whole.
func extendsPrevious(r rune) bool {
	switch {
	case unicode.Is(unicode.Mn, r), unicode.Is(unicode.Me, r), unicode.Is(unicode.Mc, r):
		return true
	case r >= 0xFE00 && r <= 0xFE0F, r >= 0xE0100 && r <= 0xE01EF: // variation selectors
		return true
	case r == 0x200D: // zero-width joiner
		return true
	case r >= 0x1F3FB && r <= 0x1F3FF: // emoji modifiers
		return true
	case r >= 0xE0020 && r <= 0xE007F: // tags
		return true
	}
	return false
}

// splitTextRuns splits text into alternating runs of key presses and
// inserted text. Characters with a key are typed as keys; everything else
// (emoji, accented letters, CJK, flags, ZWJ sequences, a key character that a
// following mark or modifier extends) is gathered into insert runs, so a
// multi-rune grapheme is never split across runs.
func splitTextRuns(text string) []textRun {
	runes := []rune(text)
	var runs []textRun
	var keys []input.Key
	var insert strings.Builder

	flushKeys := func() {
		if len(keys) > 0 {
			runs = append(runs, textRun{keys: keys})
			keys = nil
		}
	}
	flushInsert := func() {
		if insert.Len() > 0 {
			runs = append(runs, textRun{text: insert.String()})
			insert.Reset()
		}
	}

	for i, r := range runes {
		k, ok := keyForRune(r)
		if ok && i+1 < len(runes) && extendsPrevious(runes[i+1]) {
			ok = false
		}
		if ok {
			flushInsert()
			keys = append(keys, k)
			continue
		}
		flushKeys()
		insert.WriteRune(r)
	}
	flushKeys()
	flushInsert()
	return runs
}

// typeText sends text to the focused element: key runs through
// Keyboard.Type, insert runs through Page.InsertText. A panic from go-rod is
// returned as an error rather than crashing the step.
func (d *Driver) typeText(text string) (err error) {
	defer recoverInputPanic(&err)
	for _, run := range splitTextRuns(text) {
		if run.isInsert() {
			if err := d.page.InsertText(run.text); err != nil {
				return err
			}
			continue
		}
		if err := d.page.Keyboard.Type(run.keys...); err != nil {
			return err
		}
	}
	return nil
}

// recoverInputPanic turns a panic in an input path into *err. Use it as
// `defer recoverInputPanic(&err)` in a function with a named error result.
func recoverInputPanic(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("browser input failed: %v", r)
	}
}

// recoverInputResult turns a panic in an input step into a failed result
// with msg. Use it as `defer recoverInputResult(&result, msg)` in a step
// with a named *core.CommandResult result.
func recoverInputResult(result **core.CommandResult, msg string) {
	if r := recover(); r != nil {
		*result = errorResult(fmt.Errorf("browser input failed: %v", r), msg)
	}
}
