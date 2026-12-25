package browser

import (
	"context"
	"net/url"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/daidr/Ariadne/internal/textutil"
)

// A page can be suspended inside the very CDP call that triggered the
// dialog. This path must never wait for the session's command guard.
type dialogHub struct {
	mu      sync.Mutex
	next    int64
	viewers map[*DialogView]bool
	pending map[string]*Dialog
}

type Dialog struct {
	ID      int64   `json:"id"`
	Type    string  `json:"type"`
	Origin  string  `json:"origin"`
	Message string  `json:"message"`
	Default string  `json:"default"`
	Picker  *Picker `json:"picker,omitempty"`
	answer  chan dialogAnswer
}

// Do not omit an explicitly empty reply to a prompt with a nonempty default.
type dialogAnswer struct {
	Accept     bool    `json:"accept"`
	PromptText *string `json:"promptText,omitempty"`
}

type DialogView struct {
	hub    *dialogHub
	tab    string
	events chan *Dialog
	carets chan Caret
}

func (pages *Pages) WatchDialogs(id, tab string) *DialogView {
	pages.mu.Lock()
	s := pages.pages[id]
	pages.mu.Unlock()
	if s == nil || tab == "" {
		return nil
	}
	h := &s.dialogs
	h.mu.Lock()
	defer h.mu.Unlock()
	v := &DialogView{hub: h, tab: tab, events: make(chan *Dialog, 1), carets: make(chan Caret, 1)}
	if h.viewers == nil {
		h.viewers = make(map[*DialogView]bool)
	}
	h.viewers[v] = true
	if d := h.pending[tab]; d != nil {
		v.events <- d
	}
	return v
}

func (v *DialogView) Events() <-chan *Dialog { return v.events }

func (v *DialogView) Answer(tab string, id int64, accept bool, text string) {
	h := v.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	d := h.pending[tab]
	if tab != v.tab || !h.viewers[v] || d == nil || d.ID != id {
		return
	}
	answer := dialogAnswer{Accept: accept}
	if (d.Type == "prompt" || d.Picker != nil) && accept {
		answer.PromptText = &text
	}
	h.finish(tab, answer)
}

func (v *DialogView) Close() {
	h := v.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.viewers[v] {
		return
	}
	delete(h.viewers, v)
	close(v.events)
	close(v.carets)
	for other := range h.viewers {
		if other.tab == v.tab {
			return
		}
	}
	// A disconnected viewer must not turn into an implicit confirmation.
	h.finish(v.tab, dialogAnswer{})
}

func (h *dialogHub) publish(tab string, d *Dialog) bool {
	sent := false
	for v := range h.viewers {
		if v.tab != tab {
			continue
		}
		select {
		case <-v.events:
		default:
		}
		v.events <- d
		sent = true
	}
	return sent
}

func (h *dialogHub) finish(tab string, answer dialogAnswer) {
	if d := h.pending[tab]; d != nil {
		delete(h.pending, tab)
		h.publish(tab, nil)
		d.answer <- answer
	}
}

func (h *dialogHub) ask(ctx context.Context, tab string, e page.EventJavascriptDialogOpening, unattended bool) dialogAnswer {
	origin := ""
	if u, err := url.Parse(e.URL); err == nil && u.Host != "" {
		origin = u.Scheme + "://" + u.Host
	}
	d := &Dialog{
		Type: string(e.Type), Origin: origin,
		Message: textutil.HeadUnits(e.Message, 16384),
		Default: textutil.HeadUnits(e.DefaultPrompt, 8192),
	}
	// Retain the existing unattended agent behavior. User confirmations
	// and prompts with no viewer are dismissed.
	return h.present(ctx, tab, d, unattended || d.Type == "alert")
}

func (h *dialogHub) present(ctx context.Context, tab string, d *Dialog, fallback bool) dialogAnswer {
	h.mu.Lock()
	if current := h.pending[tab]; current != nil {
		if current.Picker == nil {
			h.mu.Unlock()
			return dialogAnswer{}
		}
		h.finish(tab, dialogAnswer{})
	}
	h.next++
	d.ID = h.next
	d.answer = make(chan dialogAnswer, 1)
	if !h.publish(tab, d) {
		h.mu.Unlock()
		return dialogAnswer{Accept: fallback}
	}
	if h.pending == nil {
		h.pending = make(map[string]*Dialog)
	}
	h.pending[tab] = d
	h.mu.Unlock()
	select {
	case a := <-d.answer:
		return a
	case <-ctx.Done():
		h.mu.Lock()
		if h.pending[tab] == d {
			h.finish(tab, dialogAnswer{})
		}
		h.mu.Unlock()
		return dialogAnswer{}
	}
}

func (p *Page) handleDialog(ctx context.Context, h *dialogHub, e page.EventJavascriptDialogOpening) {
	// DevTools can dismiss the same dialog independently of the viewer.
	wait, stop := context.WithCancel(ctx)
	closed := chromedp.Events(wait, page.JavascriptDialogClosed)
	go func() {
		for range closed {
			stop()
			return
		}
	}()
	answer := h.ask(wait, p.ID, e, !p.interactive.Load())
	handled := wait.Err() != nil
	stop()
	if handled {
		return
	}
	outcome := "dismissed"
	if answer.Accept {
		outcome = "accepted"
	}
	p.logMu.Lock()
	p.dialogs.add(string(e.Type) + " (" + outcome + "): " + e.Message)
	p.logMu.Unlock()
	req, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, _ = chromium(req, cdp.Command[dialogAnswer, cdp.Empty]{Method: page.CommandHandleJavaScriptDialog}, answer)
}
