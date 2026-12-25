package browser

import (
	"context"
	"errors"
	"sync"
	"time"
)

// An individual click may finish before the next state poll. Keep its
// takeover affordance visible briefly, including between consecutive actions.
const agentActivityTail = 2500 * time.Millisecond

var errUserControl = errors.New("the user took control of this tab; wait until they switch tabs or close the preview")

// Independent of session.guard: an in-flight CDP command may be waiting
// for the very user who is trying to interrupt it.
type controlHub struct {
	mu      sync.Mutex
	actions map[string]*agentAction
	viewers map[*ControlView]bool // true only for the viewer that took control
}

type agentAction struct {
	cancel context.CancelCauseFunc
	timer  *time.Timer
}

type ControlView struct {
	hub    *controlHub
	tab    string
	events chan bool
}

func (pages *Pages) WatchControl(id, tab string) *ControlView {
	pages.mu.Lock()
	s := pages.pages[id]
	pages.mu.Unlock()
	if s == nil || tab == "" {
		return nil
	}
	h := &s.control
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.viewers == nil {
		h.viewers = make(map[*ControlView]bool)
	}
	v := &ControlView{hub: h, tab: tab, events: make(chan bool, 1)}
	h.viewers[v] = false
	v.events <- h.actions[tab] != nil
	return v
}

func (v *ControlView) Events() <-chan bool { return v.events }

func (h *controlHub) publish(tab string, active bool) {
	for v := range h.viewers {
		if v.tab != tab {
			continue
		}
		select {
		case <-v.events:
		default:
		}
		v.events <- active
	}
}

func (h *controlHub) held(tab string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.heldLocked(tab)
}
func (h *controlHub) heldLocked(tab string) bool {
	for v, held := range h.viewers {
		if held && v.tab == tab {
			return true
		}
	}
	return false
}

func (v *ControlView) Close() {
	h := v.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.viewers[v]; ok {
		delete(h.viewers, v)
		close(v.events)
	}
}

func (v *ControlView) Take(tab string) {
	h := v.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.viewers[v]; !ok || tab != v.tab {
		return
	}
	if a := h.actions[tab]; a != nil {
		h.viewers[v] = true
		delete(h.actions, tab)
		if a.timer != nil {
			a.timer.Stop()
		} else {
			a.cancel(errUserControl)
		}
		h.publish(tab, false)
	}
}

func (h *controlHub) begin(tab string, cancel context.CancelCauseFunc) (func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.heldLocked(tab) {
		return nil, errUserControl
	}
	if h.actions == nil {
		h.actions = make(map[string]*agentAction)
	}
	if prev := h.actions[tab]; prev != nil && prev.timer != nil {
		prev.timer.Stop()
	}
	a := &agentAction{cancel: cancel}
	h.actions[tab] = a
	h.publish(tab, true)
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.actions[tab] != a {
			return
		}
		a.cancel = nil
		a.timer = time.AfterFunc(agentActivityTail, func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.actions[tab] == a {
				delete(h.actions, tab)
				h.publish(tab, false)
			}
		})
	}, nil
}
