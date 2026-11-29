package cdp

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
	"github.com/go-rod/rod/lib/input"
)

// describeRuns renders runs as "K:abc" and "I:🎉" parts for comparison.
func describeRuns(runs []textRun) []string {
	var out []string
	for _, r := range runs {
		if r.isInsert() {
			out = append(out, "I:"+r.text)
			continue
		}
		var b strings.Builder
		for _, k := range r.keys {
			if k == input.Enter {
				b.WriteString("⏎")
				continue
			}
			b.WriteRune(rune(k))
		}
		out = append(out, "K:"+b.String())
	}
	return out
}

func TestSplitTextRuns(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []string
	}{
		{"empty", "", nil},
		{"ascii only", "hello World 123!", []string{"K:hello World 123!"}},
		{"emoji in the middle", "Game day 🎉 12", []string{"K:Game day ", "I:🎉", "K: 12"}},
		{"emoji only", "🎉", []string{"I:🎉"}},
		{"skin tone modifier stays with its emoji", "a👍🏽b", []string{"K:a", "I:👍🏽", "K:b"}},
		{"flag is one insert", "x🇺🇸", []string{"K:x", "I:🇺🇸"}},
		{"zwj family is one insert", "👨‍👩‍👧 ok", []string{"I:👨‍👩‍👧", "K: ok"}},
		{"keycap joins its digit", "1️⃣2", []string{"I:1️⃣", "K:2"}},
		{"combining accent joins its letter", "cafe\u0301!", []string{"K:caf", "I:e\u0301", "K:!"}},
		{"precomposed accent inserted", "café", []string{"K:caf", "I:é"}},
		{"cjk inserted", "ab日本", []string{"K:ab", "I:日本"}},
		{"rune in go-rod's synthetic key range is inserted", "\u0151", []string{"I:\u0151"}},
		{"newline is enter", "a\nb", []string{"K:a⏎b"}},
		{"control character inserted", "a\x01b", []string{"K:a", "I:\x01", "K:b"}},
		{
			"full mixed line",
			"Game day 🎉 12 👍🏽 🇺🇸",
			[]string{"K:Game day ", "I:🎉", "K: 12 ", "I:👍🏽", "K: ", "I:🇺🇸"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := describeRuns(splitTextRuns(tt.text))
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("splitTextRuns(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}

// TestSplitTextRunsRoundTrip checks that the runs carry exactly the input.
func TestSplitTextRunsRoundTrip(t *testing.T) {
	for _, text := range []string{"Game day 🎉 12 👍🏽 🇺🇸", "1️⃣ cafe\u0301 日本 👨‍👩‍👧", "plain"} {
		var b strings.Builder
		for _, r := range splitTextRuns(text) {
			if r.isInsert() {
				b.WriteString(r.text)
				continue
			}
			for _, k := range r.keys {
				b.WriteRune(rune(k))
			}
		}
		if b.String() != text {
			t.Errorf("runs of %q rebuild to %q", text, b.String())
		}
	}
}

func TestKeyForRune(t *testing.T) {
	for _, r := range "aZ0 ~!@#\t\r" {
		if _, ok := keyForRune(r); !ok {
			t.Errorf("keyForRune(%q) should have a key", r)
		}
	}
	for _, r := range []rune{'é', 0x151, 0x1F389, 0x01, 0x7F} {
		if _, ok := keyForRune(r); ok {
			t.Errorf("keyForRune(%U) should have no key", r)
		}
	}
	if k, ok := keyForRune('\n'); !ok || k != input.Enter {
		t.Errorf("keyForRune('\\n') = %v, %v; want Enter", k, ok)
	}
}

func TestRecoverInputPanic(t *testing.T) {
	f := func() (err error) {
		defer recoverInputPanic(&err)
		panic("key not defined")
	}
	err := f()
	if err == nil || !strings.Contains(err.Error(), "key not defined") {
		t.Fatalf("want error naming the panic, got %v", err)
	}

	g := func() (err error) {
		defer recoverInputPanic(&err)
		return errors.New("plain")
	}
	if err := g(); err == nil || err.Error() != "plain" {
		t.Fatalf("an ordinary error must pass through, got %v", err)
	}
}

func TestRecoverInputResult(t *testing.T) {
	f := func() (result *core.CommandResult) {
		defer recoverInputResult(&result, "Failed to input text")
		panic("key not defined")
	}
	r := f()
	if r == nil || r.Success || r.Message != "Failed to input text" || r.Error == nil ||
		!strings.Contains(r.Error.Error(), "key not defined") {
		t.Fatalf("want a failed result naming the panic, got %+v", r)
	}
}

// TestInputTextEmojiBrowser types emoji, a skin-toned emoji and a flag into
// a real input, focused and by selector, and reads back the exact value.
func TestInputTextEmojiBrowser(t *testing.T) {
	const text = "Game day 🎉 12 👍🏽 🇺🇸"

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!DOCTYPE html><html><head><meta charset="utf-8"></head><body>
			<input id="focused" type="text">
			<input id="bysel" type="text">
		</body></html>`)
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	d := newTestDriver(t, ts.URL)
	defer d.Close()

	value := func(id string) string {
		t.Helper()
		v, err := d.page.MustElement("#" + id).Property("value")
		if err != nil {
			t.Fatalf("read #%s value: %v", id, err)
		}
		return v.Str()
	}

	if r := d.Execute(&flow.TapOnStep{Selector: flow.Selector{CSS: "#focused"}}); !r.Success {
		t.Fatalf("tapOn #focused: %s", r.Message)
	}
	if r := d.Execute(&flow.InputTextStep{Text: text}); !r.Success {
		t.Fatalf("inputText into the focused input: %s (%v)", r.Message, r.Error)
	}
	if got := value("focused"); got != text {
		t.Errorf("focused input = %q, want %q", got, text)
	}

	if r := d.Execute(&flow.InputTextStep{Text: text, Selector: flow.Selector{CSS: "#bysel"}}); !r.Success {
		t.Fatalf("inputText by selector: %s (%v)", r.Message, r.Error)
	}
	if got := value("bysel"); got != text {
		t.Errorf("input by selector = %q, want %q", got, text)
	}
}
