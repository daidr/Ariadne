package browser

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/extensions"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/coder/websocket"
)

//go:embed capture.js
var capture string

//go:embed direct.js
var directSender string

//go:generate clang --target=wasm32 -O3 -msimd128 -nostdlib -Wl,--no-entry -Wl,--export=difference -Wl,--export=__heap_base -Wl,--strip-all -o simd/difference.wasm simd/difference.c
//go:embed simd/difference.wasm
var differenceWasm string

//go:embed hybrid.js
var hybrid string

func surfaceSize(w, h int) (int, int) {
	// Keep the physical dimensions even at 1x, 1.5x and 2x.
	return max(544, (w+3)&^3), max(360, (h+3)&^3)
}

func surfaceMatches(w, h, width, height int) bool {
	sw, sh := surfaceSize(width, height)
	// Rounding physical window bounds can add up to two pixels on Windows.
	closeTo := func(a, b int) bool { return a >= b-2 && a <= b+2 }
	match := func(x, y int) bool {
		return closeTo(w, x) && closeTo(h, y) ||
			closeTo(w, (3*x+1)/2) && closeTo(h, (3*y+1)/2) ||
			closeTo(w, 2*x) && closeTo(h, 2*y)
	}
	return match(width, height) || match(sw, sh)
}

func resizeSurface(ctx context.Context, width, height int) error {
	window, err := chromium(ctx, cdpbrowser.GetWindowForTarget, cdpbrowser.GetWindowForTargetParams{})
	if err != nil {
		return err
	}
	w, h := surfaceSize(width, height)
	_, err = chromium(ctx, cdpbrowser.SetContentsSize, cdpbrowser.SetContentsSizeParams{WindowID: window.WindowID, Width: int64(w), Height: int64(h)})
	return err
}

// MediaSurface describes the encoded surface, including minimum-window padding.
type MediaSurface struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Called under the session guard after changing the emulated viewport. Each
// capture has its own mailbox: a slow peer only needs the latest dimensions.
func (p *Page) resizeCaptures(ctx context.Context) error {
	v := &p.stream
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.peers) == 0 {
		return nil
	}
	if err := resizeSurface(ctx, p.Width, p.Height); err != nil {
		return err
	}
	w, h := surfaceSize(p.Width, p.Height)
	for sizes := range v.peers {
		select {
		case <-sizes:
		default:
		}
		sizes <- MediaSurface{Width: w, Height: h}
	}
	return nil
}

type DirectMedia struct {
	StillDeltas bool
	Reliable    bool // Ordered WebSocket delivery, without cancellable QUIC groups.
	Codecs      []string
	FPS         int
	Packet      func(byte, []byte) bool
	Acks        <-chan uint32
	Stop        func()
}

// Each tab capture has a private, ephemeral loopback ingress. Authenticate
// before accepting any data. No application credentials or secrets in URLs.
func listenCapture(ctx context.Context, pipe DirectMedia, connected, initialized chan struct{}, sizes <-chan MediaSurface) (string, string, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", "", err
	}
	token := rand.Text()
	addr := listener.Addr().String()
	var accepted atomic.Bool
	srv := &http.Server{ReadHeaderTimeout: 3 * time.Second, MaxHeaderBytes: 8192}
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Origin"), "chrome-extension://") || r.Host != addr || accepted.Load() {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/ready" && r.Method == http.MethodPost {
			select {
			case initialized <- struct{}{}:
			default:
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		ws, e := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if e != nil {
			return
		}
		defer ws.CloseNow()
		session, stop := context.WithCancel(ctx)
		defer stop()
		auth, cancel := context.WithTimeout(session, 3*time.Second)
		ws.SetReadLimit(64)
		typ, data, e := ws.Read(auth)
		cancel()
		if e != nil || typ != websocket.MessageText || string(data) != token || !accepted.CompareAndSwap(false, true) {
			return
		}
		defer pipe.Stop()
		close(connected)
		_ = listener.Close()
		ws.SetReadLimit(36 << 20)
		go func() {
			defer stop()
			for {
				select {
				case <-session.Done():
					return
				case size := <-sizes:
					data, _ := json.Marshal(size)
					if ws.Write(session, websocket.MessageText, data) != nil {
						return
					}
				case ack, ok := <-pipe.Acks:
					if !ok || ws.Write(session, websocket.MessageText, []byte(strconv.FormatUint(uint64(ack), 10))) != nil {
						return
					}
				}
			}
		}()
		var remaining int
		for {
			kind, payload, e := ws.Read(session)
			if e != nil || len(payload) == 0 {
				return
			}
			var label byte
			switch {
			case kind == websocket.MessageText:
				var header struct {
					Bytes int `json:"bytes"`
				}
				if remaining != 0 || len(payload) > 8192 || json.Unmarshal(payload, &header) != nil || header.Bytes < 1 || header.Bytes > 36<<20 {
					return
				}
				remaining = header.Bytes
				label = 'h'
			case remaining != 0:
				if len(payload) != remaining {
					return
				}
				label = 'v'
				remaining = 0
			default:
				if len(payload) > 65536 {
					return
				}
				label = 'a'
			}
			if !pipe.Packet(label, payload) {
				return
			}
		}
	})
	context.AfterFunc(ctx, func() { _ = srv.Close(); _ = listener.Close() })
	go func() { _ = srv.Serve(listener) }()
	return "ws://" + addr + "/", token, nil
}

//go:embed atlas.js
var atlasWorker string

//go:embed background.js
var captureBackground string

// Chrome exposes the page and the containing tab as separate targets. Never
// match by title, URL or the active window: duplicate tabs are common.
func captureTarget(ctx context.Context, b *chromedp.Browser, pageID string) (string, error) {
	list, err := cdp.Call(ctx, b, target.GetTargets, target.GetTargetsParams{Filter: target.Filter{{Type: "tab"}}})
	if err != nil {
		return "", err
	}
	for _, info := range list.TargetInfos {
		if info.Type != "tab" {
			continue
		}
		if ownsPage(ctx, b, info.TargetID, pageID) {
			return string(info.TargetID), nil
		}
	}
	return "", errors.New("no tab for inspected page")
}

func ownsPage(ctx context.Context, b *chromedp.Browser, tab target.ID, pageID string) bool {
	call, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	a, err := cdp.Call(call, b, target.AttachToTarget, target.AttachToTargetParams{TargetID: tab, Flatten: new(false)})
	if err != nil {
		return false
	}
	defer func() {
		_, _ = cdp.Call(ctx, b, target.DetachFromTarget, target.DetachFromTargetParams{SessionID: a.SessionID})
	}()
	events := chromedp.BrowserEvents(call, target.ReceivedMessageFromTarget)
	type envelope struct {
		Session target.SessionID `json:"sessionId"`
		Message string           `json:"message"`
	}
	_, err = cdp.Call(call, b, cdp.Command[envelope, cdp.Empty]{Method: "Target.sendMessageToTarget"}, envelope{a.SessionID, `{"id":1,"method":"Target.setAutoAttach","params":{"autoAttach":true,"waitForDebuggerOnStart":false,"flatten":true,"filter":[{"type":"page"}]}}`})
	if err != nil {
		return false
	}
	for e, err := range events {
		if err != nil {
			return false
		}
		if e.SessionID != a.SessionID {
			continue
		}
		var msg struct {
			ID     int
			Method string
			Params struct{ TargetInfo target.Info }
		}
		if json.Unmarshal([]byte(e.Message), &msg) != nil || msg.ID == 1 {
			return false
		}
		if msg.Method == "Target.attachedToTarget" && string(msg.Params.TargetInfo.TargetID) == pageID {
			return true
		}
	}
	return false
}

// The extension runs only inside a temporary, pipe-controlled Chromium
// profile. An action grants tabCapture for one tab without giving arbitrary
// sites permission to reach loopback or exposing a desktop capture prompt.
func (pages *Pages) StartDirect(ctx context.Context, id, tabID string, local bool, pipe DirectMedia) (MediaSurface, error) {
	var p *Page
	var width, height int
	sizes := make(chan MediaSurface, 1)
	err := pages.use(ctx, id, false, true, func(_ context.Context, s *session) error {
		p = s.find(tabID)
		if p == nil {
			return errTab
		}
		width, height = p.Width, p.Height
		call, cancel := context.WithTimeout(p.ctx, 5*time.Second)
		defer cancel()
		if err := resizeSurface(call, width, height); err != nil {
			return err
		}
		p.stream.mu.Lock()
		if p.stream.peers == nil {
			p.stream.peers = make(map[chan MediaSurface]struct{})
		}
		p.stream.peers[sizes] = struct{}{}
		p.stream.mu.Unlock()
		return nil
	})
	if err != nil {
		return MediaSurface{}, err
	}
	life, end := context.WithCancel(p.ctx)
	context.AfterFunc(life, func() {
		p.stream.mu.Lock()
		delete(p.stream.peers, sizes)
		p.stream.mu.Unlock()
	})
	drop := context.AfterFunc(ctx, end)
	call, stop := context.WithTimeout(life, 7*time.Second)
	defer stop()
	ready := false
	defer func() {
		if !ready {
			drop()
			end()
		}
	}()
	b := chromedp.FromContext(p.ctx).Browser
	tab, err := captureTarget(call, b, tabID)
	if err != nil {
		return MediaSurface{}, err
	}
	connected := make(chan struct{})
	initialized := make(chan struct{}, 1)
	address, secret, err := listenCapture(life, pipe, connected, initialized, sizes)
	if err != nil {
		return MediaSurface{}, err
	}
	dir, err := os.MkdirTemp("", "ariadne-capture-*")
	if err != nil {
		return MediaSurface{}, err
	}
	w, h := surfaceSize(width, height)
	fps := 60
	if pipe.FPS >= 110 {
		fps = 120
	}
	codecs, _ := json.Marshal(pipe.Codecs)
	config := fmt.Sprintf("const streamTab = (id, tabId) => sendDirect(id,%d,%d,%t,captureTab,channel=>streamFrames(channel,%t,%t),%q,%q,%s,%d,()=>chrome.runtime.sendMessage({recapture:tabId}))\n", w, h, local, pipe.Reliable, pipe.StillDeltas, address, secret, codecs, fps)
	files := map[string]string{
		"manifest.json":   `{"manifest_version":3,"content_security_policy":{"extension_pages":"script-src 'self' 'wasm-unsafe-eval'; object-src 'self';"},"name":"Ariadne Tab Capture","version":"1","permissions":["tabCapture","offscreen","activeTab"],"host_permissions":["http://127.0.0.1/*"],"action":{},"background":{"service_worker":"background.js"}}`,
		"background.js":   captureBackground + fmt.Sprintf("\nchrome.runtime.onInstalled.addListener(()=>fetch(%q,{method:'POST'}))", strings.Replace(address, "ws:", "http:", 1)+"ready"),
		"atlas.js":        atlasWorker,
		"difference.wasm": differenceWasm,
		"capture.html":    `<!doctype html><script src="capture.js"></script>`,
		"capture.js":      capture + "\n" + hybrid + "\n" + directSender + "\n" + config + `chrome.runtime.onMessage.addListener(({stream,tabId})=>{if(stream)streamTab(stream,tabId).catch(()=>window.close())})`,
	}
	for name, data := range files {
		if err = os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			_ = os.RemoveAll(dir)
			return MediaSurface{}, err
		}
	}
	ext, err := cdp.Call(call, b, extensions.LoadUnpacked, extensions.LoadUnpackedParams{Path: dir})
	if err != nil {
		_ = os.RemoveAll(dir)
		return MediaSurface{}, err
	}
	cleanup := func() {
		done, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _ = cdp.Call(done, b, extensions.Uninstall, extensions.UninstallParams{ID: ext.ID})
		_ = os.RemoveAll(dir)
	}
	defer func() {
		if !ready {
			cleanup()
		}
	}()
	select {
	case <-initialized:
	case <-call.Done():
		return MediaSurface{}, call.Err()
	}
	_, err = cdp.Call(call, b, extensions.TriggerAction, extensions.TriggerActionParams{ID: ext.ID, TargetID: tab})
	if err != nil {
		return MediaSurface{}, err
	}
	select {
	case <-call.Done():
		return MediaSurface{}, fmt.Errorf("capture connection: %w", call.Err())
	case <-connected:
	}
	ready = true
	context.AfterFunc(life, func() {
		drop()
		cleanup()
		pipe.Stop()
	})
	return MediaSurface{Width: w, Height: h}, nil
}
