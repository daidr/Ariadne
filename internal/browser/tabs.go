package browser

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

// Tab IDs are only resolved inside the owning conversation's Chromium instance.
type Tab struct {
	Document   int64   `json:"document"`
	Touch      bool    `json:"touch"`
	Mobile     bool    `json:"mobile"`
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	URL        string  `json:"url"`
	CreatedBy  string  `json:"createdBy"`
	Width      int     `json:"width"`
	Height     int     `json:"height"`
	DPR        float64 `json:"dpr,omitempty"`
	Viewed     bool    `json:"viewed"`
	UserActive bool    `json:"userActive"`
	LastUser   int64   `json:"lastUser"`
	LastAgent  int64   `json:"lastAgent"`
	Revision   int64   `json:"revision"`
}

type State struct {
	Tabs  []Tab  `json:"tabs"`
	Agent string `json:"agentTabId"`
}

const maxTabs = 12

var errTab = errors.New("tab is closed or unavailable")

func (s *session) find(id string) *Page {
	for _, p := range s.tabs {
		if p.ID == id {
			return p
		}
	}
	return nil
}

func (s *session) add(ctx context.Context, by string, opts ...chromedp.ContextOption) (*Page, error) {
	if len(s.tabs) >= maxTabs {
		return nil, errors.New("close a tab before opening another")
	}
	tab, stop := chromedp.NewContext(s.ctx, opts...)
	cancel := context.AfterFunc(ctx, stop)
	_, err := chromedp.Run(tab, chromedp.Location())
	if !cancel() || err != nil {
		stop()
		if err == nil {
			err = context.Canceled
		}
		return nil, err
	}
	id := string(chromedp.FromContext(tab).Target.TargetID)
	p := &Page{ctx: tab, stop: stop, Tab: Tab{ID: id, CreatedBy: by, Width: 1280, Height: 800, URL: "about:blank"}}
	p.interactive.Store(by == "user")
	p.monitor(tab, &s.dialogs)
	p.installControls(tab, &s.dialogs)
	_, _ = chromium(tab, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
		WorldName: "Ariadne select", Source: selectScript, RunImmediately: new(true),
	})
	s.tabs = append(s.tabs, p)
	// Chromium brings newly created targets to the front. Keep the watched
	// target painting until the viewer explicitly chooses a different tab.
	for _, viewed := range s.tabs {
		if viewed.stream.viewers() > 0 {
			_, _ = chromium(viewed.ctx, page.BringToFront, cdp.Empty{})
			break
		}
	}
	return p, nil
}

func (s *session) removeTab(p *Page) {
	if s.agent == p.ID {
		s.agent = ""
	}
	s.tabs = slices.DeleteFunc(s.tabs, func(t *Page) bool { return t == p })
	p.stop()
}

// Pick up page-created tabs (including target=_blank links), title changes
// and window.close. The allocator's blank anchor is never a user tab.
func (s *session) syncTabs(ctx context.Context) error {
	infos, err := chromedp.Targets(ctx)
	if err != nil {
		return err
	}
	live := map[string]bool{}
	for _, info := range infos {
		if strings.HasPrefix(info.URL, "chrome-extension://") || info.Type != "page" || info.Subtype != "" || info.TargetID == chromedp.FromContext(s.ctx).Target.TargetID {
			continue
		}
		id := string(info.TargetID)
		live[id] = true
		p := s.find(id)
		if p == nil {
			if len(s.tabs) >= maxTabs {
				_, _ = cdp.Call(ctx, chromedp.FromContext(s.ctx).Browser, target.CloseTarget, target.CloseTargetParams{TargetID: info.TargetID})
				continue
			}
			by := "agent"
			if parent := s.find(string(info.OpenerID)); parent != nil && parent.LastUser > parent.LastAgent {
				by = "user"
			}
			p, err = s.add(ctx, by, chromedp.WithTargetID(info.TargetID))
			if err != nil {
				continue
			}
			// Popups otherwise inherit Chromium's platform-dependent default
			// viewport, throwing off the mapping of pointer and annotation pixels.
			if parent := s.find(string(info.OpenerID)); parent != nil {
				p.Width, p.Height, p.Mobile, p.Touch, p.DPR = parent.Width, parent.Height, parent.Mobile, parent.Touch, parent.DPR
			}
			_ = p.viewport(p.ctx, p.metrics())
		}
		if p.URL != info.URL {
			p.Revision++
			p.refs = nil
		}
		p.URL, p.Title = info.URL, info.Title
	}
	for _, p := range slices.Clone(s.tabs) {
		if !live[p.ID] || p.ctx.Err() != nil {
			s.removeTab(p)
		}
	}
	s.lastSync = time.Now()
	return nil
}
func (p *Page) metrics() Action {
	return Action{Width: p.Width, Height: p.Height, Touch: p.Touch, Mobile: p.Mobile, DPR: p.DPR}
}

func (s *session) state() State {
	out := State{Agent: s.agent, Tabs: []Tab{}}
	for _, p := range s.tabs {
		t := p.Tab
		t.Document = p.documentID.Load()
		t.Viewed = p.stream.viewers() > 0
		t.UserActive = s.control.held(p.ID)
		out.Tabs = append(out.Tabs, t)
	}
	return out
}

func (pages *Pages) State(ctx context.Context, id string) (State, error) {
	state := State{Tabs: []Tab{}}
	err := pages.use(ctx, id, false, false, func(call context.Context, s *session) error {
		if time.Since(s.lastSync) > 600*time.Millisecond {
			if err := s.syncTabs(call); err != nil {
				return err
			}
		}
		state = s.state()
		return nil
	})
	if errors.Is(err, errNoPage) {
		err = nil
	}
	return state, err
}

func (pages *Pages) Do(ctx context.Context, id string, a Action) (Result, error) {
	if a.Name == "tabs" {
		state, err := pages.State(ctx, id)
		data, _ := json.Marshal(state)
		return Result{Text: string(data)}, err
	}
	return pages.run(ctx, id, a, false)
}
func (pages *Pages) run(ctx context.Context, id string, a Action, user bool) (out Result, err error) {
	ensure := user && a.Name == "ensureTab"
	create := ensure || a.Name == "new" || a.Name == "open" && a.TabID == ""
	err = pages.use(ctx, id, create, true, func(call context.Context, s *session) error {
		call, cancel := context.WithTimeout(call, 30*time.Second)
		defer cancel()
		// Multiple viewers may have observed an empty conversation. Check
		// again under the session guard before creating the initial tab.
		if ensure && len(s.tabs) != 0 {
			return nil
		}
		by := "agent"
		if user {
			by = "user"
		} else if a.TabID == "" && a.Name != "new" {
			a.TabID = s.agent
		}
		p := s.find(a.TabID)
		if a.Name == "new" || p == nil && create && a.TabID == "" {
			var e error
			p, e = s.add(call, by)
			if e != nil {
				return e
			}
			a.Name = "open"
			if a.URL == "" {
				a.URL = "about:blank"
			}
		}
		if p == nil {
			return errTab
		}
		now := time.Now()
		if !user {
			if readOnly(a.Name) {
				if s.control.held(p.ID) {
					return errUserControl
				}
			} else {
				var interrupt context.CancelCauseFunc
				call, interrupt = context.WithCancelCause(call)
				defer interrupt(nil)
				finish, e := s.control.begin(p.ID, interrupt)
				if e != nil {
					return e
				}
				defer finish()
				p.interactive.Store(false)
			}
			s.agent = p.ID
			p.LastAgent = now.UnixMilli()
		} else {
			if a.Name != "inspect" && a.Name != "sampleColor" && a.Name != "mouseMoved" && a.Name != "cursor" && a.Name != "selection" && a.Name != "keyboard" && a.Name != "keyboardMap" || a.Buttons != 0 {
				p.interactive.Store(true)
				p.LastUser = now.UnixMilli()
				p.refs = nil
				p.Revision++
			}
		}
		if a.Name == "close" {
			s.removeTab(p)
			out.Text = "Closed."
			return nil
		}
		if a.Name == "open" && user && !create {
			a.Mobile, a.Touch, a.DPR = p.Mobile, p.Touch, p.DPR
			if p.device == nil {
				a.Width, a.Height = p.Width, p.Height
			}
		}
		tab, stop := context.WithCancel(p.ctx)
		defer stop()
		drop := context.AfterFunc(call, stop)
		defer drop()
		if user {
			out, err = p.input(tab, a)
			if create {
				out.Text = p.ID
			}
			if a.Name == "open" || a.Name == "back" || a.Name == "forward" || a.Name == "reload" {
				_ = s.syncTabs(call)
			}
			return err
		}
		if a.Name == "switch" {
			out.Text = "Selected."
		} else if a.Name == "wait" {
			// A wait may be waiting for the user themselves. It uses only the
			// tab context, so don't block interactive commands or frame delivery.
			<-s.guard
			out, err = p.act(tab, a)
			s.guard <- struct{}{}
			if err != nil {
				return err
			}
		} else {
			out, err = p.act(tab, a)
			if errors.Is(context.Cause(call), errUserControl) {
				p.refs = nil
				return errUserControl
			}
			if err != nil {
				return err
			}
		}
		_ = s.syncTabs(call)
		out.Text += "\nTab: " + p.ID
		p.decorate(&out)
		return nil
	})
	if !user && a.TabID == "" && a.Name == "close" && errors.Is(err, errNoPage) {
		return Result{Text: "No page was open."}, nil
	}
	return
}
func readOnly(name string) bool {
	switch name {
	case "snapshot", "screenshot", "console", "network", "switch", "wait":
		return true
	}
	return false
}
