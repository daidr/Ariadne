package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/coder/websocket"
	"github.com/daidr/Ariadne/internal/browser"
	"github.com/daidr/Ariadne/internal/domainerr"
)

func (api *API) browserAccess(ctx context.Context, r *http.Request) (string, func() bool, error) {
	if api.options.Browser == nil {
		return "", nil, domainerr.NotFound(r.URL.Path)
	}
	conv, err := api.options.Repository.GetConversation(ctx, r.PathValue("conversationId"))
	if err != nil {
		return "", nil, err
	}
	if conv.Role != "thread" {
		return "", nil, domainerr.NotFound(r.URL.Path)
	}
	id := conv.ProjectID + "/" + conv.ID
	allowed := func() bool {
		project, err := api.options.Repository.GetProjectForRun(ctx, conv.ProjectID)
		return err == nil && !slices.Contains(project.Settings.Tools, "browser")
	}
	if !allowed() {
		return "", nil, domainerr.NotFound(r.URL.Path)
	}
	return id, allowed, nil
}

func (api *API) liveBrowser(w http.ResponseWriter, r *http.Request) error {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	pages := api.options.Browser
	id, allowed, err := api.browserAccess(ctx, r)
	if err != nil {
		return err
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"ariadne.browser", "ariadne.media"}})
	if err != nil {
		return nil
	}
	defer conn.CloseNow()
	if conn.Subprotocol() == "ariadne.media" {
		api.media.socket(ctx, conn, r.Header.Get("Origin"), id)
		return nil
	}
	conn.SetReadLimit(128 << 10)
	write := func(kind websocket.MessageType, data []byte) bool {
		deadline, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		return conn.Write(deadline, kind, data) == nil
	}
	send := func(msg object) bool {
		data, err := json.Marshal(msg)
		return err == nil && write(websocket.MessageText, data)
	}
	commands := make(chan browser.UserAction, 8)
	go func() {
		defer cancel()
		var dialogs *browser.DialogView
		var control *browser.ControlView
		var controlTab string
		var tab string
		defer func() {
			if control != nil {
				control.Close()
			}
			if dialogs != nil {
				dialogs.Close()
			}
		}()
		for {
			kind, data, err := conn.Read(ctx)
			var cmd browser.UserAction
			if err != nil || kind != websocket.MessageText || json.Unmarshal(data, &cmd) != nil {
				return
			}
			// The owner is the preview, independent of media restarts and
			// document visibility. Switching tabs or closing the preview releases it.
			if cmd.Name == "watch" && !cmd.Paused && cmd.TabID != controlTab {
				if control != nil {
					control.Close()
				}
				controlTab = cmd.TabID
				control = pages.WatchControl(id, controlTab)
				if control != nil {
					go func(v *browser.ControlView, tabID string) {
						for active := range v.Events() {
							if !send(object{"name": "agentActivity", "tabId": tabID, "active": active}) {
								cancel()
								return
							}
						}
					}(control, controlTab)
				}
			}
			if cmd.Name == "take" {
				if control != nil {
					control.Take(cmd.TabID)
				}
				continue
			}
			// A navigation or click can synchronously block on a JS dialog.
			// Handle its response outside the ordinary command queue.
			if cmd.Name == "watch" && tab != cmd.TabID {
				if dialogs != nil {
					dialogs.Close()
				}
				tab = cmd.TabID
				dialogs = pages.WatchDialogs(id, tab)
				if dialogs != nil {
					go func(view *browser.DialogView, tab string) {
						for {
							var msg object
							select {
							case <-ctx.Done():
								return
							case d, ok := <-view.Events():
								if !ok {
									return
								}
								msg = object{"name": "dialog", "tabId": tab, "dialog": d}
							case caret, ok := <-view.Carets():
								if !ok {
									return
								}
								msg = object{"name": "caret", "tabId": tab, "caret": caret}
							}
							if !send(msg) {
								cancel()
								return
							}
						}
					}(dialogs, tab)
				}
			}
			if cmd.Name == "answerDialog" {
				if dialogs != nil {
					dialogs.Answer(cmd.TabID, cmd.Request, cmd.Accept, cmd.Text)
				}
				continue
			}
			if (cmd.Name == "mouseMoved" || cmd.Name == "cursor" || cmd.Name == "keyboardMap") && len(commands) >= cap(commands)-1 {
				continue
			}
			select {
			case commands <- cmd:
			case <-ctx.Done():
				return
			}
		}
	}()
	var frames <-chan []byte
	var unwatch func()
	var directCancel context.CancelFunc
	var watchRequest int64
	stopDirect := func() {
		if directCancel != nil {
			directCancel()
			directCancel = nil
		}
	}
	var delta, preview bool
	var lastFrame []byte
	stopFrames := func() {
		lastFrame = nil
		if unwatch != nil {
			unwatch()
			unwatch = nil
			frames = nil
		}
	}
	release := func() {
		stopDirect()
		stopFrames()
	}
	defer release()
	var previous []byte
	var watching string
	refresh := func() bool {
		state, err := pages.State(ctx, id)
		if err != nil {
			return ctx.Err() == nil
		}
		if watching != "" && !slices.ContainsFunc(state.Tabs, func(t browser.Tab) bool { return t.ID == watching }) {
			release()
			watching = ""
		}
		data, _ := json.Marshal(state)
		if bytes.Equal(previous, data) {
			return true
		}
		previous = data
		return write(websocket.MessageText, data)
	}
	if !refresh() {
		return nil
	}
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	check := time.NewTicker(5 * time.Second)
	defer check.Stop()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			if !refresh() {
				return nil
			}
		case <-check.C:
			if !allowed() {
				return nil
			}
		case <-ping.C:
			call, stop := context.WithTimeout(ctx, 5*time.Second)
			err := conn.Ping(call)
			stop()
			if err != nil {
				return nil
			}
		case data := <-frames:
			frame := data
			if delta {
				frame = frameDelta(lastFrame, data)
				lastFrame = data
			}
			if len(frame) > 0 && !write(websocket.MessageBinary, frame) {
				return nil
			}
			if preview {
				// Keep only the initial JPEG while negotiating remote video.
				// A new watch without preview restores continuous fallback.
				frames = nil
				lastFrame = nil
			}
		case cmd := <-commands:
			if cmd.Name == "mediaOffer" || cmd.Name == "mediaReady" {
				if watching == "" || cmd.TabID != watching || cmd.Request != watchRequest {
					continue
				}
				if cmd.Name == "mediaReady" {
					if directCancel != nil {
						stopFrames()
					}
					continue
				}
				stopDirect()
				reply, stop := api.offerMedia(ctx, r, id, cmd)
				directCancel = stop
				if !send(reply) {
					return nil
				}
				continue
			}
			if cmd.Name == "watch" {
				release()
				watchRequest = cmd.Request
				delta, preview = cmd.Delta, cmd.Preview
				watching = cmd.TabID
				if watching != "" {
					frames, unwatch, err = pages.Watch(ctx, id, watching)
					if err != nil {
						watching = ""
						send(object{"error": err.Error(), "name": "watch"})
						continue
					}
				}
				if !send(object{"watching": watching, "request": cmd.Request}) {
					return nil
				}
				continue
			}
			if cmd.Name == "keyboardMap" && (watching == "" || cmd.TabID != watching) {
				continue
			}
			result, err := pages.User(ctx, id, cmd)
			if cmd.Name == "sampleColor" {
				if !send(object{"name": cmd.Name, "tabId": cmd.TabID, "request": cmd.Request, "color": result.Text}) {
					return nil
				}
				continue
			}
			if err != nil {
				if cmd.Name == "keyboardMap" {
					continue
				}
				reply := object{"error": err.Error(), "name": cmd.Name}
				if cmd.Name == "capture" || cmd.Name == "inspect" {
					reply["tabId"], reply["request"] = cmd.TabID, cmd.Request
				}
				if !send(reply) {
					return nil
				}
				continue
			}
			switch cmd.Name {
			case "mouseMoved", "mousePressed", "mouseReleased", "cursor":
				if cmd.Name == "mouseMoved" && cmd.Buttons&1 != 0 {
					continue
				}
				if !send(object{"name": "cursor", "tabId": cmd.TabID, "request": cmd.Request, "cursor": result.Text}) {
					return nil
				}
			case "keyboardMap":
				if !send(object{"name": cmd.Name, "tabId": cmd.TabID, "request": cmd.Request, "boxes": json.RawMessage(result.Text)}) {
					return nil
				}
			case "keyboard":
				if !send(object{"name": cmd.Name, "tabId": cmd.TabID, "request": cmd.Request, "editable": result.Text == "true"}) {
					return nil
				}
			case "selection":
				if !send(object{"name": cmd.Name, "tabId": cmd.TabID, "request": cmd.Request, "selection": json.RawMessage(result.Text)}) {
					return nil
				}
			case "inspect", "capture":
				if !send(object{"name": cmd.Name, "tabId": cmd.TabID, "request": cmd.Request, "info": json.RawMessage(result.Text), "image": result.Data}) {
					return nil
				}
			case "ensureTab", "new", "open", "close", "reload", "back", "forward", "viewport":
				if !refresh() || !send(object{"name": cmd.Name, "created": result.Text}) {
					return nil
				}
			}
		}
	}
}

// Reuse identical JPEG bytes on the ordered, reliable fallback connection.
// Compare against the last transmitted frame, not the last captured one:
// the capture queue intentionally drops frames under load. A full JPEG
// starts with FF D8, a splice starts with 0 and two big-endian byte counts.
func frameDelta(prev, next []byte) []byte {
	n := min(len(prev), len(next))
	if n < 256 {
		return next
	}
	start, end := 0, 0
	for start < n && prev[start] == next[start] {
		start++
	}
	if start == n && len(prev) == len(next) {
		return nil
	}
	for end < n-start && prev[len(prev)-1-end] == next[len(next)-1-end] {
		end++
	}
	if start+end < max(256, len(next)/10) {
		return next
	}
	patch := make([]byte, 9, 9+len(next)-start-end)
	binary.BigEndian.PutUint32(patch[1:], uint32(start))
	binary.BigEndian.PutUint32(patch[5:], uint32(end))
	return append(patch, next[start:len(next)-end]...)
}
