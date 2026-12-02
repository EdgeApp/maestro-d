package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
	"github.com/go-rod/rod"
	rodcdp "github.com/go-rod/rod/lib/cdp"
	"github.com/go-rod/rod/lib/proto"
)

// dialogTransport is networkTransport (a fake CDP) that also shows
// dialogs: open emits Page.javascriptDialogOpening, and
// Page.handleJavaScriptDialog answers the dialog showing, or fails as
// Chrome does when none is. onNavigate, when set, answers Page.navigate;
// blockShots makes Page.captureScreenshot wait for its context.
type dialogTransport struct {
	*networkTransport
	dmu        sync.Mutex
	showing    bool
	answers    []proto.PageHandleJavaScriptDialog
	answered   chan proto.PageHandleJavaScriptDialog
	onNavigate func(ctx context.Context) ([]byte, error)
	blockShots bool
}

func (f *dialogTransport) Call(ctx context.Context, session, method string, params interface{}) ([]byte, error) {
	switch method {
	case "Page.handleJavaScriptDialog":
		raw, _ := json.Marshal(params)
		var req proto.PageHandleJavaScriptDialog
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		f.dmu.Lock()
		if !f.showing {
			f.dmu.Unlock()
			return nil, errors.New("No dialog is showing")
		}
		f.showing = false
		f.answers = append(f.answers, req)
		f.dmu.Unlock()
		f.answered <- req
		return []byte(`{}`), nil
	case "Page.navigate":
		if f.onNavigate != nil {
			return f.onNavigate(ctx)
		}
	case "Page.captureScreenshot":
		if f.blockShots {
			<-ctx.Done()
			return nil, ctx.Err()
		}
	}
	return f.networkTransport.Call(ctx, session, method, params)
}

// open shows a dialog on page.
func (f *dialogTransport) open(t *testing.T, page *rod.Page, kind proto.PageDialogType, message, defaultPrompt string) {
	t.Helper()
	f.dmu.Lock()
	f.showing = true
	f.dmu.Unlock()
	f.emit(t, page, &proto.PageJavascriptDialogOpening{URL: "https://app.example.test/board", Type: kind, Message: message, DefaultPrompt: defaultPrompt})
}

// answer waits for the next Page.handleJavaScriptDialog.
func (f *dialogTransport) answer(t *testing.T) proto.PageHandleJavaScriptDialog {
	t.Helper()
	select {
	case a := <-f.answered:
		return a
	case <-time.After(3 * time.Second):
		t.Fatal("no Page.handleJavaScriptDialog")
	}
	return proto.PageHandleJavaScriptDialog{}
}

func (f *dialogTransport) answerCount() int {
	f.dmu.Lock()
	defer f.dmu.Unlock()
	return len(f.answers)
}

func fakeDialogDriver(t *testing.T) (*Driver, *dialogTransport) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	f := &dialogTransport{
		networkTransport: &networkTransport{events: make(chan *rodcdp.Event, 64), failures: make(map[string]error)},
		answered:         make(chan proto.PageHandleJavaScriptDialog, 8),
	}
	b := rod.New().Context(ctx).NoDefaultDevice().Client(f)
	if err := b.Connect(); err != nil {
		t.Fatal(err)
	}
	p, err := b.PageFromTarget("fixture-page")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); close(f.events) })
	d := &Driver{browser: b, page: p, stopCh: make(chan struct{}), tabLabels: make(map[string]*rod.Page)}
	d.watchDialogs(p)
	return d, f
}

func dialogData(t *testing.T, r *core.CommandResult) core.JavascriptDialogInfo {
	t.Helper()
	info, ok := r.Data.(core.JavascriptDialogInfo)
	if !ok {
		t.Fatalf("data = %#v", r.Data)
	}
	return info
}

func TestJavascriptDialogReadsAndAnswersAPrompt(t *testing.T) {
	d, f := fakeDialogDriver(t)
	f.open(t, d.page, proto.PageDialogTypePrompt, "Name?", "Ada")

	r := d.JavascriptDialog(readDialogStep("", 2000))
	want := core.JavascriptDialogInfo{Type: "prompt", Message: "Name?", DefaultPrompt: "Ada", URL: "https://app.example.test/board"}
	if !r.Success || dialogData(t, r) != want {
		t.Fatalf("javascriptDialog = %+v %v", r.Data, r.Error)
	}
	if r := d.JavascriptDialog(readDialogStep("prompt", 0)); !r.Success {
		t.Fatalf("the right type: %v", r.Error)
	}
	if r := d.JavascriptDialog(readDialogStep("beforeunload", 0)); r.Success || !strings.Contains(r.Error.Error(), `the open dialog is a prompt ("Name?"), not a beforeunload`) {
		t.Fatalf("the wrong type: %+v", r)
	}

	r = d.Execute(answerStep(true, "Grace")) // through Execute too, which leaves it open
	if !r.Success || r.Message != `Accepted the prompt dialog ("Name?")` || dialogData(t, r) != want {
		t.Fatalf("answer = %+v %v", r, r.Error)
	}
	if a := f.answer(t); !a.Accept || a.PromptText != "Grace" {
		t.Fatalf("sent %+v", a)
	}
	r = d.AnswerJavascriptDialog(answerStep(false, ""))
	if r.Success || !strings.Contains(r.Error.Error(), "answerJavascriptDialog: no JavaScript dialog is open on this tab") {
		t.Fatalf("a second answer: %+v", r)
	}
	if f.answerCount() != 1 {
		t.Fatal("a second answer reached Chrome")
	}
}

func TestJavascriptDialogFailsClearly(t *testing.T) {
	d, f := fakeDialogDriver(t)
	start := time.Now()
	r := d.JavascriptDialog(readDialogStep("", 50))
	if r.Success || r.Error.Error() != "javascriptDialog: no JavaScript dialog opened within 50ms" {
		t.Fatalf("none open: %+v", r)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("waited past its timeout")
	}
	if r := d.AnswerJavascriptDialog(&flow.AnswerJavascriptDialogStep{}); r.Success || !strings.Contains(r.Error.Error(), "needs accept") {
		t.Fatalf("no accept: %+v", r)
	}

	f.open(t, d.page, proto.PageDialogTypeConfirm, "Sure?", "")
	if r := d.JavascriptDialog(readDialogStep("confirm", 2000)); !r.Success {
		t.Fatal(r.Error)
	}
	r = d.AnswerJavascriptDialog(answerStep(true, "text"))
	if r.Success || r.Error.Error() != "answerJavascriptDialog: promptText answers a prompt, and the open dialog is a confirm" {
		t.Fatalf("promptText on a confirm: %+v", r)
	}
	if f.answerCount() != 0 {
		t.Fatal("refused answer reached Chrome")
	}
}

func TestJavascriptDialogAnswerFailure(t *testing.T) {
	d, f := fakeDialogDriver(t)
	f.open(t, d.page, proto.PageDialogTypeAlert, "Saved", "")
	if r := d.JavascriptDialog(readDialogStep("alert", 2000)); !r.Success {
		t.Fatal(r.Error)
	}
	f.dmu.Lock()
	f.showing = false // Chrome lost it
	f.dmu.Unlock()
	r := d.AnswerJavascriptDialog(answerStep(true, ""))
	if r.Success || r.Error.Error() != "answerJavascriptDialog: No dialog is showing" {
		t.Fatalf("answer = %+v", r)
	}
}

func TestJavascriptDialogAcceptedByOtherSteps(t *testing.T) {
	d, f := fakeDialogDriver(t)

	// Held between steps, then accepted before a step that does not
	// answer dialogs.
	f.open(t, d.page, proto.PageDialogTypeConfirm, "Leave?", "")
	if r := d.JavascriptDialog(readDialogStep("", 2000)); !r.Success {
		t.Fatal(r.Error)
	}
	if r := d.Execute(&flow.SetClipboardStep{BaseStep: flow.BaseStep{StepType: flow.StepSetClipboard}, Text: "x"}); !r.Success {
		t.Fatal(r.Error)
	}
	if a := f.answer(t); !a.Accept {
		t.Fatalf("sent %+v", a)
	}
	r := d.JavascriptDialog(readDialogStep("", 20))
	if r.Success || !strings.Contains(r.Error.Error(), `the last one, a confirm ("Leave?"), was accepted automatically by setClipboard`) {
		t.Fatalf("after: %+v", r)
	}
	r = d.AnswerJavascriptDialog(answerStep(true, ""))
	if r.Success || !strings.Contains(r.Error.Error(), "accepted automatically by setClipboard") {
		t.Fatalf("answer after: %+v", r)
	}

	// Opened while such a step runs: accepted at once.
	end := d.beginStep(&flow.TapOnStep{BaseStep: flow.BaseStep{StepType: flow.StepTapOn}, Selector: flow.Selector{Text: "Delete"}})
	f.open(t, d.page, proto.PageDialogTypeAlert, "Deleted", "")
	if a := f.answer(t); !a.Accept {
		t.Fatalf("sent %+v", a)
	}
	end()
	if d.openDialog(d.page) != nil {
		t.Fatal("an accepted dialog stayed open")
	}
	// acceptAlert still succeeds for it, once, as it always did.
	if r := d.Execute(&flow.AcceptAlertStep{}); !r.Success || r.Message != "Accepted alert" {
		t.Fatalf("acceptAlert = %+v", r)
	}
	if r := d.Execute(&flow.DismissAlertStep{}); r.Success || r.Message != "No alert to dismiss" {
		t.Fatalf("dismissAlert with none = %+v", r)
	}

	// After the step, dialogs are held again.
	f.open(t, d.page, proto.PageDialogTypeConfirm, "Again?", "")
	if r := d.JavascriptDialog(readDialogStep("confirm", 2000)); !r.Success {
		t.Fatal(r.Error)
	}
	if r := d.Execute(&flow.DismissAlertStep{}); !r.Success || r.Message != "Dismissed alert" {
		t.Fatalf("dismissAlert = %+v", r)
	}
	if a := f.answer(t); a.Accept {
		t.Fatalf("sent %+v", a)
	}
}

func TestJavascriptDialogClosedElsewhere(t *testing.T) {
	d, f := fakeDialogDriver(t)
	f.open(t, d.page, proto.PageDialogTypeAlert, "Hi", "")
	if r := d.JavascriptDialog(readDialogStep("", 2000)); !r.Success {
		t.Fatal(r.Error)
	}
	f.emit(t, d.page, &proto.PageJavascriptDialogClosed{Result: true})
	awaitNetwork(t, func() bool { return d.openDialog(d.page) == nil })
}

// beforeUnloadNavigation makes Page.navigate raise a beforeunload warning
// and wait for its answer: accepted, it navigates; dismissed, it fails as
// Chrome reports a cancelled navigation.
func beforeUnloadNavigation(t *testing.T, d *Driver, f *dialogTransport) chan bool {
	t.Helper()
	answered := make(chan bool, 1)
	f.onNavigate = func(ctx context.Context) ([]byte, error) {
		f.open(t, d.page, proto.PageDialogTypeBeforeunload, "", "")
		select {
		case a := <-f.answered:
			answered <- a.Accept
			if a.Accept {
				return []byte(`{"frameId":"fixture-frame"}`), nil
			}
			return []byte(`{"frameId":"fixture-frame","errorText":"net::ERR_ABORTED"}`), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return answered
}

func TestBeforeUnloadHoldsTheNavigation(t *testing.T) {
	steps := map[string]flow.Step{
		"openLink":    &flow.OpenLinkStep{BaseStep: flow.BaseStep{StepType: flow.StepOpenLink}, Link: "https://app.example.test/next"},
		"openBrowser": &flow.OpenBrowserStep{BaseStep: flow.BaseStep{StepType: flow.StepOpenBrowser}, URL: "https://app.example.test/next"},
		"launchApp":   &flow.LaunchAppStep{BaseStep: flow.BaseStep{StepType: flow.StepLaunchApp}, AppID: "https://app.example.test/next"},
	}
	for name, step := range steps {
		for _, accept := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/accept=%v", name, accept), func(t *testing.T) {
				d, f := fakeDialogDriver(t)
				answered := beforeUnloadNavigation(t, d, f)
				start := time.Now()
				r := d.Execute(step)
				if !r.Success || r.Message != `A beforeunload dialog ("") is open: the navigation to https://app.example.test/next waits for answerJavascriptDialog` {
					t.Fatalf("%s = %+v", name, r)
				}
				if time.Since(start) > 2*time.Second {
					t.Fatalf("%s took %s with the dialog open", name, time.Since(start))
				}
				if info := dialogData(t, r); info.Type != "beforeunload" {
					t.Fatalf("data %+v", info)
				}
				if r := d.JavascriptDialog(readDialogStep("beforeunload", 0)); !r.Success {
					t.Fatal(r.Error)
				}
				r = d.AnswerJavascriptDialog(answerStep(accept, ""))
				if accept && (!r.Success || r.Message != `Accepted the beforeunload dialog (""); the navigation to https://app.example.test/next finished`) {
					t.Fatalf("accept = %+v", r)
				}
				if !accept && (!r.Success || r.Message != `Dismissed the beforeunload dialog (""); the navigation to https://app.example.test/next was dropped and the page stayed`) {
					t.Fatalf("dismiss = %+v", r)
				}
				if got := <-answered; got != accept {
					t.Fatalf("Chrome got accept=%v", got)
				}
			})
		}
	}
}

func TestBeforeUnloadLeftOpenIsAcceptedByTheNextStep(t *testing.T) {
	d, f := fakeDialogDriver(t)
	answered := beforeUnloadNavigation(t, d, f)
	if r := d.Execute(&flow.OpenLinkStep{BaseStep: flow.BaseStep{StepType: flow.StepOpenLink}, Link: "https://app.example.test/next"}); !r.Success {
		t.Fatal(r.Error)
	}
	// A navigation that does not raise one finishes as before.
	f.onNavigate = nil
	r := d.Execute(&flow.OpenLinkStep{BaseStep: flow.BaseStep{StepType: flow.StepOpenLink}, Link: "https://app.example.test/other"})
	if !r.Success || r.Message != "Opened https://app.example.test/other" {
		t.Fatalf("openLink = %+v", r)
	}
	if !<-answered {
		t.Fatal("the warning was dismissed")
	}
}

func TestBeforeUnloadNavigationFailures(t *testing.T) {
	saved := navAfterAcceptWait
	defer func() { navAfterAcceptWait = saved }()

	// An accepted navigation that does not finish in time fails the answer.
	d, f := fakeDialogDriver(t)
	navAfterAcceptWait = 50 * time.Millisecond
	f.onNavigate = func(ctx context.Context) ([]byte, error) {
		f.open(t, d.page, proto.PageDialogTypeBeforeunload, "", "")
		<-ctx.Done()
		return nil, ctx.Err()
	}
	// back runs history.back() in the page, which the fake answers at once:
	// with no dialog it finishes as before.
	if r := d.Execute(&flow.BackStep{BaseStep: flow.BaseStep{StepType: flow.StepBack}}); !r.Success || r.Message != "Navigated back" {
		t.Fatalf("back = %+v", r)
	}
	r := d.Execute(&flow.OpenLinkStep{BaseStep: flow.BaseStep{StepType: flow.StepOpenLink}, Link: "https://app.example.test/slow"})
	if !r.Success {
		t.Fatal(r.Error)
	}
	r = d.AnswerJavascriptDialog(answerStep(true, ""))
	if r.Success || r.Error.Error() != "answerJavascriptDialog: the navigation to https://app.example.test/slow did not finish within 50ms of the dialog's answer" {
		t.Fatalf("slow = %+v", r)
	}

	// An accepted navigation that fails fails the answer.
	d, f = fakeDialogDriver(t)
	f.onNavigate = func(ctx context.Context) ([]byte, error) {
		f.open(t, d.page, proto.PageDialogTypeBeforeunload, "", "")
		<-f.answered
		return []byte(`{"frameId":"fixture-frame","errorText":"net::ERR_NAME_NOT_RESOLVED"}`), nil
	}
	if r := d.Execute(&flow.OpenLinkStep{BaseStep: flow.BaseStep{StepType: flow.StepOpenLink}, Link: "https://nowhere.test/"}); !r.Success {
		t.Fatal(r.Error)
	}
	r = d.AnswerJavascriptDialog(answerStep(true, ""))
	if r.Success || !strings.Contains(r.Error.Error(), "the navigation to https://nowhere.test/ failed: navigation failed: net::ERR_NAME_NOT_RESOLVED") {
		t.Fatalf("failed = %+v", r)
	}

	// A navigation that fails with no dialog fails its step, as before.
	d, f = fakeDialogDriver(t)
	f.onNavigate = func(context.Context) ([]byte, error) {
		return []byte(`{"frameId":"fixture-frame","errorText":"net::ERR_NAME_NOT_RESOLVED"}`), nil
	}
	r = d.Execute(&flow.OpenLinkStep{BaseStep: flow.BaseStep{StepType: flow.StepOpenLink}, Link: "https://nowhere.test/"})
	if r.Success || r.Message != "Failed to open https://nowhere.test/" {
		t.Fatalf("no dialog = %+v", r)
	}
}

func TestScreenshotAndHierarchyWhileADialogIsHeld(t *testing.T) {
	saved := heldDialogReadTimeout
	heldDialogReadTimeout = 50 * time.Millisecond
	defer func() { heldDialogReadTimeout = saved }()
	d, f := fakeDialogDriver(t)
	f.blockShots = true
	f.open(t, d.page, proto.PageDialogTypeBeforeunload, "", "")
	if r := d.JavascriptDialog(readDialogStep("", 2000)); !r.Success {
		t.Fatal(r.Error)
	}
	_, err := d.Screenshot()
	if err == nil || !strings.Contains(err.Error(), "screenshot while a beforeunload dialog is open (answer it with answerJavascriptDialog)") {
		t.Fatalf("screenshot err = %v", err)
	}
	if _, err := d.Hierarchy(); err != nil {
		t.Fatalf("hierarchy: %v", err)
	}
	f.fail("Accessibility.getFullAXTree", errors.New("timed out"))
	if _, err := d.Hierarchy(); err == nil || !strings.Contains(err.Error(), "hierarchy while a beforeunload dialog is open") {
		t.Fatalf("hierarchy err = %v", err)
	}
	if heldDialogError("x", nil, errors.New("e")).Error() != "e" || heldDialogError("x", &core.JavascriptDialogInfo{}, nil) != nil {
		t.Fatal("heldDialogError passes through")
	}
}

func TestJavascriptDialogsPerTab(t *testing.T) {
	d, f := fakeDialogDriver(t)
	first := d.page
	d.watchDialogs(first) // once per page
	other, err := d.browser.PageFromTarget("other-page")
	if err != nil {
		t.Fatal(err)
	}
	d.watchDialogs(other)
	f.open(t, other, proto.PageDialogTypeAlert, "On the other tab", "")
	awaitNetwork(t, func() bool { return d.openDialog(other) != nil })
	if d.openDialog(first) != nil {
		t.Fatal("the dialog landed on the first tab")
	}
	if r := d.JavascriptDialog(readDialogStep("", 20)); r.Success {
		t.Fatal("read another tab's dialog")
	}
	d.page = other
	if r := d.JavascriptDialog(readDialogStep("alert", 0)); !r.Success {
		t.Fatal(r.Error)
	}
	d.forgetDialogs(other)
	if d.openDialog(other) != nil {
		t.Fatal("forgotten tab kept its dialog")
	}
	if d.openDialog(nil) != nil || d.takeAutoAccepted(nil) != nil {
		t.Fatal("nil page")
	}
	d.watchDialogs(nil)
	d.page = nil
	if r := d.AnswerJavascriptDialog(answerStep(true, "")); r.Success {
		t.Fatal("answered with no page")
	}
}

func TestJavascriptDialogDescribe(t *testing.T) {
	yes := true
	for step, want := range map[flow.Step]string{
		readDialogStep("", 0):             "javascriptDialog",
		readDialogStep("beforeunload", 0): "javascriptDialog: beforeunload",
		answerStep(false, ""):             "answerJavascriptDialog: dismiss",
		answerStep(true, ""):              "answerJavascriptDialog: accept",
		&flow.AnswerJavascriptDialogStep{Accept: &yes, PromptText: "Ada"}: `answerJavascriptDialog: accept with "<redacted, 3 chars>"`,
	} {
		if got := step.Describe(); got != want {
			t.Errorf("Describe = %q, want %q", got, want)
		}
	}
}
