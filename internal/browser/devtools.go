package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"regexp"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

// Read the matching Chromium distribution's built-in frontend through the
// allocator's private anchor. Never evaluate a resource fetch in a user tab.
const toolsBase = "devtools://devtools/bundled/"
const toolsAnchor = toolsBase + "application_tokens.css"

var assetName = regexp.MustCompile(`^[a-zA-Z0-9_@./-]+\.(js|css|json|svg|png|webp|woff2?|wasm|gif|avif)$`)

func (pages *Pages) DevToolsAsset(ctx context.Context, id, name string) ([]byte, error) {
	if !fs.ValidPath(name) || !assetName.MatchString(name) || len(name) > 512 {
		return nil, fs.ErrNotExist
	}
	var anchor context.Context
	err := pages.use(ctx, id, false, false, func(call context.Context, s *session) error {
		anchor = s.ctx
		if !s.toolsReady {
			if _, err := chromedp.Run(call, chromedp.Navigate(toolsAnchor)); err != nil {
				return err
			}
			s.toolsReady = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	call, cancel := context.WithTimeout(anchor, 10*time.Second)
	defer cancel()
	drop := context.AfterFunc(ctx, cancel)
	defer drop()
	url, _ := json.Marshal(toolsBase + name)
	script := `(async()=>{
  if(location.href!=="` + toolsAnchor + `")return ""
  const r=await fetch(` + string(url) + `,{redirect:"error"})
  if(!r.ok)return ""
  const blob=await r.blob()
  return new Promise((resolve,reject)=>{
   const reader=new FileReader()
   reader.onload=()=>resolve(reader.result.split(",")[1])
   reader.onerror=reject
   reader.readAsDataURL(blob)
  })
 })()`
	encoded, err := chromedp.Run(call, chromedp.Evaluate[string](script, chromedp.EvalAwaitPromise))
	if err != nil {
		return nil, err
	}
	if encoded == "" {
		return nil, fs.ErrNotExist
	}
	return base64.StdEncoding.DecodeString(encoded)
}

// A nested session gives the embedded frontend its own command IDs and
// subscriptions without exposing the browser pipe or a remote debugging port.
type Inspector struct {
	pages    *Pages
	id, tab  string
	original Action
	ctx      context.Context
	cancel   context.CancelFunc
	browser  *chromedp.Browser
	session  target.SessionID
	messages chan string
}

func (pages *Pages) Inspect(ctx context.Context, id, tab string) (*Inspector, error) {
	var inspector *Inspector
	err := pages.use(ctx, id, false, true, func(call context.Context, s *session) error {
		p := s.find(tab)
		if p == nil {
			return errTab
		}
		b := chromedp.FromContext(s.ctx).Browser
		a, err := cdp.Call(call, b, target.AttachToTarget, target.AttachToTargetParams{TargetID: target.ID(p.ID), Flatten: new(false)})
		if err != nil {
			return err
		}
		life, cancel := context.WithCancel(p.ctx)
		inspector = &Inspector{pages: pages, id: id, tab: tab, ctx: life, cancel: cancel, browser: b, session: a.SessionID, messages: make(chan string, 16)}
		events := chromedp.BrowserEvents(life, target.ReceivedMessageFromTarget)
		go func() {
			defer cancel()
			for event, err := range events {
				if err != nil {
					return
				}
				if event.SessionID == a.SessionID {
					select {
					case inspector.messages <- event.Message:
					case <-life.Done():
						return
					}
				}
			}
		}()
		return nil
	})
	return inspector, err
}
func (i *Inspector) Messages() <-chan string { return i.messages }
func (i *Inspector) Done() <-chan struct{}   { return i.ctx.Done() }
func (i *Inspector) Close() {
	i.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	_, _ = cdp.Call(ctx, i.browser, target.DetachFromTarget, target.DetachFromTargetParams{SessionID: i.session})
	cancel()
	// Detachment may time out, but the primary session still needs its own
	// window to finish any pending screenshot and restore the desktop.
	reset, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	_ = i.emulate(reset, "Emulation.clearDeviceMetricsOverride", nil)
}

// Chrome normally scales the inspected view into a native window. Ariadne
// captures the complete logical viewport and scales it once on the viewer.
// Keep the metrics in the page's existing CDP session so input, captures and
// the agent all observe the same geometry. Device UA still belongs to DevTools.
func (i *Inspector) emulate(ctx context.Context, method string, params json.RawMessage) error {
	return i.pages.use(ctx, i.id, false, false, func(call context.Context, s *session) error {
		p := s.find(i.tab)
		if p == nil {
			return errTab
		}
		tab, cancel := context.WithTimeout(p.ctx, 5*time.Second)
		defer cancel()
		drop := context.AfterFunc(call, cancel)
		defer drop()
		if method == "Emulation.clearDeviceMetricsOverride" {
			if p.device != i {
				return nil
			}
			p.refs = nil
			p.Revision++
			return p.viewport(tab, i.original)
		}
		if i.ctx.Err() != nil {
			return i.ctx.Err()
		}
		original := p.metrics()
		if p.device != nil {
			original = p.device.original
		}
		switch method {
		case "Emulation.setTouchEmulationEnabled":
			var t emulation.SetTouchEmulationEnabledParams
			if json.Unmarshal(params, &t) != nil {
				return errors.New("invalid touch settings")
			}
			if !t.Enabled && p.device != i {
				return nil
			}
			if _, err := chromium(tab, emulation.SetTouchEmulationEnabled, t); err != nil {
				return err
			}
			p.Touch = t.Enabled
		case "Emulation.setDeviceMetricsOverride":
			var m emulation.SetDeviceMetricsOverrideParams
			if json.Unmarshal(params, &m) != nil {
				return errors.New("invalid device metrics")
			}
			if m.Width == 0 {
				m.Width = m.ScreenWidth
			}
			if m.Height == 0 {
				m.Height = m.ScreenHeight
			}
			if m.DeviceScaleFactor == 0 {
				m.DeviceScaleFactor = 1
			}
			if min(m.Width, m.Height) < 1 || max(m.Width, m.Height) > 3840 || m.Width*m.Height > 3840*2160 ||
				m.DeviceScaleFactor < 0.1 || m.DeviceScaleFactor > 10 || float64(m.Width*m.Height)*m.DeviceScaleFactor*m.DeviceScaleFactor > 33554432 {
				return errors.New("invalid viewport or device scale factor")
			}
			m.DontSetVisibleSize, m.Scale, m.Viewport = nil, 0, nil
			p.stream.metrics.Lock()
			defer p.stream.metrics.Unlock()
			if _, err := chromium(tab, emulation.SetDeviceMetricsOverride, m); err != nil {
				return err
			}
			p.Width, p.Height, p.Mobile, p.DPR = int(m.Width), int(m.Height), m.Mobile, m.DeviceScaleFactor
			if err := p.resizeCaptures(tab); err != nil {
				return err
			}
		}
		i.original, p.device = original, i
		p.refs = nil
		p.Revision++
		return nil
	})
}

func (i *Inspector) Send(ctx context.Context, data []byte) error {
	var cmd struct {
		ID      int64           `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params,omitempty"`
		Session string          `json:"sessionId,omitempty"`
	}
	if json.Unmarshal(data, &cmd) != nil || cmd.Method == "" {
		return errors.New("invalid inspector command")
	}
	if cmd.Session == "" {
		switch cmd.Method {
		case "Emulation.setDeviceMetricsOverride", "Emulation.clearDeviceMetricsOverride", "Emulation.setTouchEmulationEnabled", "Emulation.setEmitTouchEventsForMouse":
			// The viewer already forwards real touch events. Mouse-to-touch
			// conversion would synthesize a second gesture.
			reply := map[string]any{"id": cmd.ID}
			if cmd.Method != "Emulation.setEmitTouchEventsForMouse" {
				if err := i.emulate(ctx, cmd.Method, cmd.Params); err != nil {
					reply["error"] = map[string]any{"code": -32602, "message": err.Error()}
				}
			}
			if reply["error"] == nil {
				reply["result"] = struct{}{}
			}
			raw, _ := json.Marshal(reply)
			select {
			case i.messages <- string(raw):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			case <-i.ctx.Done():
				return i.ctx.Err()
			}
		}
	}
	// Do not let a frontend attach to another target or reconfigure the browser.
	domain, _, _ := strings.Cut(cmd.Method, ".")
	switch cmd.Method {
	case "Target.setAutoAttach", "Target.getTargetInfo", "Browser.getVersion":
	default:
		if domain == "Extensions" || domain == "Target" || domain == "Browser" || domain == "SystemInfo" || domain == "Tethering" || cmd.Method == "Page.startScreencast" || cmd.Method == "Page.stopScreencast" {
			reply, _ := json.Marshal(map[string]any{"id": cmd.ID, "sessionId": cmd.Session, "error": map[string]any{"code": -32601, "message": "Not available for this tab"}})
			select {
			case i.messages <- string(reply):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			case <-i.ctx.Done():
				return i.ctx.Err()
			}
		}
	}
	// Re-encode the validated envelope so duplicate method keys cannot disagree.
	msg, _ := json.Marshal(cmd)
	type envelope struct {
		Session target.SessionID `json:"sessionId"`
		Message string           `json:"message"`
	}
	_, err := cdp.Call(ctx, i.browser, cdp.Command[envelope, cdp.Empty]{Method: "Target.sendMessageToTarget"}, envelope{i.session, string(msg)})
	return err
}
