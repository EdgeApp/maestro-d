package cdp

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

// dialogTestServer serves a page that warns before it unloads once its
// button was clicked (Chrome shows beforeunload only after a user gesture),
// and a second page to navigate to.
func dialogTestServer() *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!DOCTYPE html><html><body>
			<button id="edit" onclick="window.dirty = true; document.getElementById('state').textContent = 'queued'">Edit</button>
			<p id="state">clean</p>
			<script>
			window.addEventListener('beforeunload', (e) => { if (window.dirty) { e.preventDefault(); e.returnValue = ''; } });
			</script>
		</body></html>`)
	})
	mux.HandleFunc("/next", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!DOCTYPE html><html><body><p>Next page</p></body></html>`)
	})
	return httptest.NewServer(mux)
}

func answerStep(accept bool, text string) *flow.AnswerJavascriptDialogStep {
	return &flow.AnswerJavascriptDialogStep{BaseStep: flow.BaseStep{StepType: flow.StepAnswerJavascriptDialog}, Accept: &accept, PromptText: text}
}

func readDialogStep(kind string, timeoutMs int) *flow.JavascriptDialogStep {
	return &flow.JavascriptDialogStep{BaseStep: flow.BaseStep{StepType: flow.StepJavascriptDialog, TimeoutMs: timeoutMs}, DialogType: kind}
}

func pageURL(t *testing.T, d *Driver) string {
	t.Helper()
	info, err := d.page.Info()
	if err != nil {
		t.Fatal(err)
	}
	return info.URL
}

// TestBeforeUnloadRealChrome raises a beforeunload warning with openLink
// on a real headless Chrome, reads it, dismisses it (the page stays), then
// raises it again and accepts it (the next page loads); then the same with
// back.
func TestBeforeUnloadRealChrome(t *testing.T) {
	ts := dialogTestServer()
	defer ts.Close()
	d := newTestDriver(t, ts.URL)
	defer d.Close()

	if r := d.Execute(&flow.TapOnStep{BaseStep: flow.BaseStep{StepType: flow.StepTapOn}, Selector: flow.Selector{Text: "Edit"}}); !r.Success {
		t.Fatalf("tap: %v %s", r.Error, r.Message)
	}
	start := time.Now()
	r := d.Execute(&flow.OpenLinkStep{BaseStep: flow.BaseStep{StepType: flow.StepOpenLink}, Link: ts.URL + "/next"})
	if !r.Success || !strings.Contains(r.Message, "beforeunload") {
		t.Fatalf("openLink: %v %s", r.Error, r.Message)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("openLink took %s", time.Since(start))
	}
	r = d.JavascriptDialog(readDialogStep(flow.JavascriptDialogBeforeUnload, 0))
	info, _ := r.Data.(core.JavascriptDialogInfo)
	if !r.Success || info.Type != "beforeunload" || !strings.HasPrefix(info.URL, ts.URL) {
		t.Fatalf("javascriptDialog: %v %+v", r.Error, r.Data)
	}
	// A screenshot with the warning open answers, or fails naming it,
	// within its bound instead of hanging.
	start = time.Now()
	if _, err := d.Screenshot(); err != nil && !strings.Contains(err.Error(), "beforeunload dialog is open") {
		t.Fatalf("screenshot: %v", err)
	}
	if time.Since(start) > heldDialogReadTimeout+2*time.Second {
		t.Fatalf("screenshot took %s", time.Since(start))
	}
	t.Logf("screenshot with the warning open took %s", time.Since(start))
	start = time.Now()
	if r = d.AnswerJavascriptDialog(answerStep(false, "")); !r.Success {
		t.Fatalf("dismiss: %v", r.Error)
	}
	t.Logf("dismiss took %s: %s", time.Since(start), r.Message)
	if u := pageURL(t, d); strings.HasSuffix(u, "/next") {
		t.Fatalf("dismissed, yet the page is %s", u)
	}
	if r := d.AnswerJavascriptDialog(answerStep(true, "")); r.Success || !strings.Contains(r.Error.Error(), "no JavaScript dialog is open") {
		t.Fatalf("a second answer: %+v", r)
	}

	r = d.Execute(&flow.OpenLinkStep{BaseStep: flow.BaseStep{StepType: flow.StepOpenLink}, Link: ts.URL + "/next"})
	if !r.Success || !strings.Contains(r.Message, "beforeunload") {
		t.Fatalf("openLink again: %v %s", r.Error, r.Message)
	}
	if r = d.AnswerJavascriptDialog(answerStep(true, "")); !r.Success || !strings.Contains(r.Message, "finished") {
		t.Fatalf("accept: %v %s", r.Error, r.Message)
	}
	if u := pageURL(t, d); !strings.HasSuffix(u, "/next") {
		t.Fatalf("accepted, yet the page is %s", u)
	}

	// back: from the warning page, dirtied again, to /next.
	if r := d.Execute(&flow.OpenLinkStep{BaseStep: flow.BaseStep{StepType: flow.StepOpenLink}, Link: ts.URL + "/"}); !r.Success || strings.Contains(r.Message, "dialog") {
		t.Fatalf("openLink /: %v %s", r.Error, r.Message)
	}
	if r := d.Execute(&flow.TapOnStep{BaseStep: flow.BaseStep{StepType: flow.StepTapOn}, Selector: flow.Selector{Text: "Edit"}}); !r.Success {
		t.Fatalf("tap: %v %s", r.Error, r.Message)
	}
	back := &flow.BackStep{BaseStep: flow.BaseStep{StepType: flow.StepBack}}
	if r = d.Execute(back); !r.Success || !strings.Contains(r.Message, "beforeunload") {
		t.Fatalf("back: %v %s", r.Error, r.Message)
	}
	if r = d.AnswerJavascriptDialog(answerStep(false, "")); !r.Success {
		t.Fatalf("dismiss back: %v", r.Error)
	}
	if u := pageURL(t, d); strings.HasSuffix(u, "/next") {
		t.Fatalf("dismissed back, yet the page is %s", u)
	}
	if r = d.Execute(back); !r.Success || !strings.Contains(r.Message, "beforeunload") {
		t.Fatalf("back again: %v %s", r.Error, r.Message)
	}
	if r = d.AnswerJavascriptDialog(answerStep(true, "")); !r.Success {
		t.Fatalf("accept back: %v", r.Error)
	}
	if u := pageURL(t, d); !strings.HasSuffix(u, "/next") {
		t.Fatalf("accepted back, yet the page is %s", u)
	}
}

// TestPromptAndAutoAcceptRealChrome answers a prompt with text, and shows a
// dialog left open is accepted by the next step that does not answer
// dialogs.
func TestPromptAndAutoAcceptRealChrome(t *testing.T) {
	ts := dialogTestServer()
	defer ts.Close()
	d := newTestDriver(t, ts.URL)
	defer d.Close()

	eval := func(script string) *core.CommandResult {
		return d.Execute(&flow.EvalBrowserScriptStep{BaseStep: flow.BaseStep{StepType: flow.StepEvalBrowserScript}, Script: script})
	}
	if r := eval(`setTimeout(() => { window.answer = prompt('Name?', 'Ada') }, 50); return 'ok'`); !r.Success {
		t.Fatal(r.Error)
	}
	r := d.JavascriptDialog(readDialogStep("", 3000))
	info, _ := r.Data.(core.JavascriptDialogInfo)
	if !r.Success || info.Type != "prompt" || info.Message != "Name?" || info.DefaultPrompt != "Ada" {
		t.Fatalf("javascriptDialog: %v %+v", r.Error, r.Data)
	}
	if r := d.JavascriptDialog(readDialogStep("confirm", 0)); r.Success || !strings.Contains(r.Error.Error(), "not a confirm") {
		t.Fatalf("type mismatch: %+v", r)
	}
	if r := d.AnswerJavascriptDialog(answerStep(true, "Grace")); !r.Success {
		t.Fatal(r.Error)
	}
	if r := eval(`return String(window.answer)`); r.Data != "Grace" {
		t.Fatalf("prompt answered %v", r.Data)
	}

	if r := eval(`setTimeout(() => { window.ok = confirm('Sure?') }, 50); return 'ok'`); !r.Success {
		t.Fatal(r.Error)
	}
	if r := d.JavascriptDialog(readDialogStep("confirm", 3000)); !r.Success {
		t.Fatal(r.Error)
	}
	// Not a dialog step: it accepts the confirm first, as before.
	if r := eval(`return String(window.ok)`); r.Data != "true" {
		t.Fatalf("confirm left as %v", r.Data)
	}
	if r := d.JavascriptDialog(readDialogStep("", 100)); r.Success || !strings.Contains(r.Error.Error(), "accepted automatically") {
		t.Fatalf("after auto-accept: %+v", r)
	}
}
