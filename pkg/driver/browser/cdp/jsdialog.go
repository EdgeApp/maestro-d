package cdp

// maestro-d: a page's JavaScript dialogs (alert, confirm, prompt and the
// beforeunload warning). A dialog blocks the page's script, and every CDP
// call that runs script, until it is answered, so each page's
// Page.javascriptDialogOpening is watched from the moment the page is set
// up and the latest dialog is kept per page.
//
// A dialog that opens while no step runs, during javascriptDialog,
// answerJavascriptDialog, acceptAlert or dismissAlert, or while openLink,
// openBrowser, launchApp or back navigates, stays open for those steps to
// read and answer. A navigation step that raises a beforeunload warning
// returns with the warning open and its navigation still waiting in the
// background; answering the warning lets it finish. Any other step accepts
// an open dialog before it starts, and accepts the dialogs that open while
// it runs, as the driver always did, so a flow that never answers a dialog
// is not blocked by one.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

// dialogMode is what happens to a dialog as it opens.
type dialogMode int

const (
	dialogsHeld     dialogMode = iota // kept open for the dialog steps
	dialogsAccepted                   // accepted at once: a step that does not answer dialogs is running
)

// How long an answered beforeunload warning's navigation may take to
// finish: accepted, the page loads; dismissed, the navigation is dropped.
var (
	navAfterAcceptWait  = 30 * time.Second
	navAfterDismissWait = 5 * time.Second
)

// heldDialogReadTimeout bounds a screenshot or hierarchy read while a
// dialog is held, which Chrome may not answer until the dialog closes.
var heldDialogReadTimeout = 3 * time.Second

// pendingNavigation is a navigation a held dialog is holding up.
type pendingNavigation struct {
	what   string // "the navigation to https://…", "the back navigation"
	done   chan struct{}
	err    error
	cancel context.CancelFunc
}

// pageDialogs is one page's dialog state.
type pageDialogs struct {
	page    *rod.Page
	watched bool                       // its dialog events are subscribed
	open    *core.JavascriptDialogInfo // the dialog held open, unanswered
	opened  chan struct{}              // closed (and replaced) when a dialog opens
	nav     *pendingNavigation         // the navigation the open dialog holds up
	// auto is the last dialog accepted automatically, and autoStep the
	// step it opened during, until an acceptAlert, dismissAlert or answer
	// takes it.
	auto     *core.JavascriptDialogInfo
	autoStep string
}

// dialogTracker is the driver's dialog state, keyed by page.
type dialogTracker struct {
	mu    sync.Mutex
	pages map[proto.TargetTargetID]*pageDialogs
	mode  dialogMode
	step  string // the running step that accepts dialogs, for the log
}

// pageLocked returns page's state, making it on first use. t.mu is held.
func (t *dialogTracker) pageLocked(page *rod.Page) *pageDialogs {
	if t.pages == nil {
		t.pages = make(map[proto.TargetTargetID]*pageDialogs)
	}
	pd := t.pages[page.TargetID]
	if pd == nil {
		pd = &pageDialogs{page: page, opened: make(chan struct{})}
		t.pages[page.TargetID] = pd
	}
	return pd
}

// watchDialogs subscribes to page's dialogs, once per page.
func (d *Driver) watchDialogs(page *rod.Page) {
	if page == nil {
		return
	}
	t := &d.dialogs
	t.mu.Lock()
	pd := t.pageLocked(page)
	if pd.watched {
		t.mu.Unlock()
		return
	}
	pd.watched = true
	t.mu.Unlock()
	d.watchFileChoosers(page) // maestro-d: every tab set up here intercepts its file choosers too
	wait := page.EachEvent(
		func(e *proto.PageJavascriptDialogOpening) bool {
			d.dialogOpened(page, e)
			return false
		},
		func(e *proto.PageJavascriptDialogClosed) bool {
			d.dialogClosed(page)
			return false
		},
	)
	go wait()
}

// dialogOpened keeps the dialog open, or accepts it while a step that
// does not answer dialogs runs.
func (d *Driver) dialogOpened(page *rod.Page, e *proto.PageJavascriptDialogOpening) {
	info := &core.JavascriptDialogInfo{Type: string(e.Type), Message: e.Message, DefaultPrompt: e.DefaultPrompt, URL: e.URL}
	t := &d.dialogs
	t.mu.Lock()
	pd := t.pageLocked(page)
	if t.mode == dialogsAccepted {
		pd.auto, pd.autoStep = info, t.step
		step := t.step
		t.mu.Unlock()
		log.Printf("[browser] accepting a %s dialog (%q) that opened during %s", info.Type, info.Message, step)
		if err := (proto.PageHandleJavaScriptDialog{Accept: true}).Call(page); err != nil {
			log.Printf("[browser] failed to accept the %s dialog: %v", info.Type, err)
		}
		return
	}
	pd.open = info
	close(pd.opened)
	pd.opened = make(chan struct{})
	t.mu.Unlock()
	log.Printf("[browser] a %s dialog (%q) is open, held for javascriptDialog and answerJavascriptDialog", info.Type, info.Message)
}

// dialogClosed forgets a dialog that closed without an answer from here
// (the page went away, or the dialog step answered it already).
func (d *Driver) dialogClosed(page *rod.Page) {
	t := &d.dialogs
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pageLocked(page).open = nil
}

// isDialogStep reports whether step reads or answers a dialog, and so
// leaves an open one alone.
func isDialogStep(step flow.Step) bool {
	switch step.(type) {
	case *flow.AcceptAlertStep, *flow.DismissAlertStep, *flow.JavascriptDialogStep, *flow.AnswerJavascriptDialogStep:
		return true
	}
	return false
}

// isHoldingNavigation reports whether step navigates the page and returns
// once a dialog holds the navigation up.
func isHoldingNavigation(step flow.Step) bool {
	switch step.(type) {
	case *flow.OpenLinkStep, *flow.OpenBrowserStep, *flow.LaunchAppStep, *flow.BackStep:
		return true
	}
	return false
}

// beginStep sets what happens to dialogs while step runs, first accepting
// any dialog held open when step does not answer dialogs. The returned
// func goes back to holding dialogs, between steps.
func (d *Driver) beginStep(step flow.Step) func() {
	if isDialogStep(step) {
		return func() {}
	}
	mode := dialogsAccepted
	if isHoldingNavigation(step) {
		mode = dialogsHeld
	}
	d.acceptHeldDialogs(step.Describe(), mode)
	return func() {
		t := &d.dialogs
		t.mu.Lock()
		t.mode, t.step = dialogsHeld, ""
		t.mu.Unlock()
	}
}

// acceptHeldDialogs switches to mode, then accepts every dialog held open
// and lets the navigations they held up finish, as a step that does not
// answer dialogs always found them.
func (d *Driver) acceptHeldDialogs(stepName string, mode dialogMode) {
	t := &d.dialogs
	t.mu.Lock()
	t.mode, t.step = mode, stepName
	type held struct {
		page *rod.Page
		info *core.JavascriptDialogInfo
		nav  *pendingNavigation
	}
	var all []held
	for _, pd := range t.pages {
		if pd.open == nil {
			continue
		}
		all = append(all, held{pd.page, pd.open, pd.nav})
		pd.auto, pd.autoStep = pd.open, stepName
		pd.open, pd.nav = nil, nil
	}
	t.mu.Unlock()
	for _, h := range all {
		log.Printf("[browser] accepting the %s dialog (%q) left open before %s", h.info.Type, h.info.Message, stepName)
		if err := (proto.PageHandleJavaScriptDialog{Accept: true}).Call(h.page); err != nil {
			log.Printf("[browser] failed to accept the %s dialog: %v", h.info.Type, err)
		}
		if h.nav != nil {
			if err := finishNavigation(h.nav, true); err != nil {
				log.Printf("[browser] %v", err)
			}
		}
	}
}

// openDialog returns the dialog held open on page, if any.
func (d *Driver) openDialog(page *rod.Page) *core.JavascriptDialogInfo {
	t := &d.dialogs
	t.mu.Lock()
	defer t.mu.Unlock()
	if page == nil || t.pages[page.TargetID] == nil {
		return nil
	}
	return t.pages[page.TargetID].open
}

// readPage is the page for a screenshot or hierarchy read: bounded while
// a dialog is held, so the read fails instead of hanging.
func (d *Driver) readPage() (*rod.Page, *core.JavascriptDialogInfo) {
	page := d.page
	if info := d.openDialog(page); info != nil {
		return page.Timeout(heldDialogReadTimeout), info
	}
	return page, nil
}

// heldDialogError explains a read that failed while a dialog was held.
func heldDialogError(what string, info *core.JavascriptDialogInfo, err error) error {
	if info == nil || err == nil {
		return err
	}
	return fmt.Errorf("%s while a %s dialog is open (answer it with answerJavascriptDialog): %w", what, info.Type, err)
}

// navigateHoldingDialogs runs navigate on page in the background and
// returns when it finishes, or as soon as a dialog opens on the page (a
// beforeunload warning): the navigation then waits for the dialog's
// answer. what names the navigation, done is the message of one that
// finished and failed the message of one that failed.
func (d *Driver) navigateHoldingDialogs(page *rod.Page, what, done, failed string, navigate func(*rod.Page) error) *core.CommandResult {
	d.watchDialogs(page)
	t := &d.dialogs
	t.mu.Lock()
	pd := t.pageLocked(page)
	opened := pd.opened
	t.mu.Unlock()

	ctx, cancel := context.WithCancel(page.GetContext())
	np := page.Context(ctx)
	nav := &pendingNavigation{what: what, done: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(nav.done)
		nav.err = d.navigateAndWait(np, func() error { return navigate(np) })
	}()

	finished := func() *core.CommandResult {
		cancel()
		if nav.err != nil {
			return errorResult(nav.err, failed)
		}
		return successResult(done, nil)
	}
	select {
	case <-nav.done:
		return finished()
	case <-opened:
	}
	t.mu.Lock()
	info := pd.open
	if info != nil {
		pd.nav = nav
	}
	t.mu.Unlock()
	if info == nil { // closed already: nothing holds the navigation
		<-nav.done
		return finished()
	}
	res := successResult(fmt.Sprintf("A %s dialog (%q) is open: %s waits for answerJavascriptDialog", info.Type, info.Message, what), nil)
	res.Data = *info
	return res
}

// finishNavigation waits for a navigation its dialog's answer released.
// An accepted one must finish loading; a dismissed one is dropped.
func finishNavigation(nav *pendingNavigation, accepted bool) error {
	wait := navAfterDismissWait
	if accepted {
		wait = navAfterAcceptWait
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-nav.done:
	case <-timer.C:
		nav.cancel()
		if accepted {
			return fmt.Errorf("%s did not finish within %s of the dialog's answer", nav.what, wait)
		}
		return nil
	}
	nav.cancel()
	if accepted && nav.err != nil {
		return fmt.Errorf("%s failed: %w", nav.what, nav.err)
	}
	return nil
}

// JavascriptDialog answers the dialog open on the current tab, waiting up
// to the step's timeout for one to open.
func (d *Driver) JavascriptDialog(step *flow.JavascriptDialogStep) *core.CommandResult {
	page := d.page
	d.watchDialogs(page)
	t := &d.dialogs
	deadline := time.NewTimer(time.Duration(step.EffectiveTimeoutMs()) * time.Millisecond)
	defer deadline.Stop()
	for {
		t.mu.Lock()
		pd := t.pageLocked(page)
		info, opened, auto, autoStep := pd.open, pd.opened, pd.auto, pd.autoStep
		t.mu.Unlock()
		if info != nil {
			if step.DialogType != "" && info.Type != step.DialogType {
				return errorResult(fmt.Errorf("javascriptDialog: the open dialog is a %s (%q), not a %s", info.Type, info.Message, step.DialogType), "")
			}
			res := successResult(fmt.Sprintf("A %s dialog is open: %q", info.Type, info.Message), nil)
			res.Data = *info
			return res
		}
		select {
		case <-opened:
		case <-deadline.C:
			return errorResult(fmt.Errorf("javascriptDialog: no JavaScript dialog opened within %dms%s", step.EffectiveTimeoutMs(), autoHint(auto, autoStep)), "")
		}
	}
}

// autoHint names the last dialog accepted automatically, for a step that
// found none open.
func autoHint(auto *core.JavascriptDialogInfo, step string) string {
	if auto == nil {
		return ""
	}
	return fmt.Sprintf("; the last one, a %s (%q), was accepted automatically by %s", auto.Type, auto.Message, step)
}

// errNoDialog is the error of an answer with no dialog to answer.
var errNoDialog = errors.New("no JavaScript dialog is open")

// AnswerJavascriptDialog accepts or dismisses the dialog open on the
// current tab, then lets a navigation it held up finish.
func (d *Driver) AnswerJavascriptDialog(step *flow.AnswerJavascriptDialogStep) *core.CommandResult {
	if err := flow.ValidateAnswerJavascriptDialog(step); err != nil {
		return errorResult(err, "")
	}
	page := d.page
	t := &d.dialogs
	t.mu.Lock()
	var info, auto *core.JavascriptDialogInfo
	var autoStep string
	if page != nil {
		pd := t.pageLocked(page)
		info, auto, autoStep = pd.open, pd.auto, pd.autoStep
	}
	t.mu.Unlock()
	if info == nil {
		return errorResult(fmt.Errorf("answerJavascriptDialog: %w on this tab%s", errNoDialog, autoHint(auto, autoStep)), "")
	}
	if step.PromptText != "" && info.Type != flow.JavascriptDialogPrompt {
		return errorResult(fmt.Errorf("answerJavascriptDialog: promptText answers a prompt, and the open dialog is a %s", info.Type), "")
	}
	accept := step.Accepts()
	msg, err := d.answerDialog(page, info, accept, step.PromptText)
	if err != nil {
		return errorResult(fmt.Errorf("answerJavascriptDialog: %w", err), "")
	}
	res := successResult(msg, nil)
	res.Data = *info
	return res
}

// answerDialog answers the dialog info held open on page, then waits for
// the navigation it held up. It returns the step's message.
func (d *Driver) answerDialog(page *rod.Page, info *core.JavascriptDialogInfo, accept bool, promptText string) (string, error) {
	if err := (proto.PageHandleJavaScriptDialog{Accept: accept, PromptText: promptText}).Call(page); err != nil {
		return "", err
	}
	t := &d.dialogs
	t.mu.Lock()
	pd := t.pageLocked(page)
	if pd.open == info {
		pd.open = nil
	}
	nav := pd.nav
	pd.nav, pd.auto, pd.autoStep = nil, nil, ""
	t.mu.Unlock()

	verb := "Dismissed"
	if accept {
		verb = "Accepted"
	}
	msg := fmt.Sprintf("%s the %s dialog (%q)", verb, info.Type, info.Message)
	if nav == nil {
		return msg, nil
	}
	if err := finishNavigation(nav, accept); err != nil {
		return "", err
	}
	if accept {
		return msg + "; " + nav.what + " finished", nil
	}
	return msg + "; " + nav.what + " was dropped and the page stayed", nil
}

// takeAutoAccepted returns and forgets the last dialog page accepted
// automatically.
func (d *Driver) takeAutoAccepted(page *rod.Page) *core.JavascriptDialogInfo {
	t := &d.dialogs
	t.mu.Lock()
	defer t.mu.Unlock()
	if page == nil || t.pages[page.TargetID] == nil {
		return nil
	}
	pd := t.pages[page.TargetID]
	auto := pd.auto
	pd.auto, pd.autoStep = nil, ""
	return auto
}

// forgetDialogs drops a closed page's dialog state.
func (d *Driver) forgetDialogs(page *rod.Page) {
	t := &d.dialogs
	t.mu.Lock()
	defer t.mu.Unlock()
	if pd := t.pages[page.TargetID]; pd != nil {
		if pd.nav != nil {
			pd.nav.cancel()
		}
		delete(t.pages, page.TargetID)
	}
}
