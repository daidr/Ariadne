package browser

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"image/png"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

//go:embed cursor.js
var cursorScript string

//go:embed keyboard.js
var keyboardScript string

//go:embed select.js
var selectScript string

// One CDP subscription per viewed tab. Keep only the newest frame per client.
type screencast struct {
	mu sync.Mutex
	// CaptureScreenshot can restore the previous CDP viewport asynchronously.
	// Never change device metrics while a fallback screenshot is in flight.
	metrics     sync.Mutex
	subscribers map[chan []byte]bool
	peers       map[chan MediaSurface]struct{}
	last        []byte
	cancel      context.CancelFunc
}

func (v *screencast) viewers() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.subscribers) + len(v.peers)
}
func (v *screencast) publish(ctx context.Context, b []byte) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	v.last = b
	for c := range v.subscribers {
		select {
		case <-c:
		default:
		}
		c <- b
	}
}
func (pages *Pages) Watch(ctx context.Context, id, tab string) (<-chan []byte, func(), error) {
	frames := make(chan []byte, 1)
	var stop func()
	err := pages.use(ctx, id, false, true, func(_ context.Context, s *session) error {
		p := s.find(tab)
		if p == nil {
			return errTab
		}
		v := &p.stream
		v.mu.Lock()
		defer v.mu.Unlock()
		if len(v.subscribers) == 0 {
			life, cancel := context.WithCancel(p.ctx)
			v.cancel = cancel
			v.subscribers = make(map[chan []byte]bool)
			if err := v.start(life, p); err != nil {
				cancel()
				return err
			}
		}
		v.subscribers[frames] = true
		if v.last != nil {
			frames <- v.last
		}
		stop = sync.OnceFunc(func() {
			v.mu.Lock()
			defer v.mu.Unlock()
			delete(v.subscribers, frames)
			if len(v.subscribers) == 0 {
				v.cancel()
				v.last = nil
				done, cancel := context.WithTimeout(p.ctx, time.Second)
				defer cancel()
				_, _ = chromium(done, page.StopScreencast, cdp.Empty{})
			}
		})
		return nil
	})
	return frames, stop, err
}

func (v *screencast) start(ctx context.Context, p *Page) error {
	width, height := p.Width, p.Height
	call, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := chromium(call, page.BringToFront, cdp.Empty{}); err != nil {
		return err
	}
	// Size the shared window before starting the JPEG preview, not several
	// hundred milliseconds later when the media session starts.
	sized := resizeSurface(call, width, height) == nil
	events := chromedp.Events(ctx, page.ScreencastFrame)
	go func() {
		var last time.Time
		for e, err := range events {
			if err != nil {
				return
			}
			if _, err = chromium(ctx, page.ScreencastFrameAck, page.ScreencastFrameAckParams{SessionID: e.SessionID}); err != nil {
				return
			}
			// Old compositor buffers and the capture infobar can temporarily
			// change either dimension. Never stretch those frames to fit.
			if sized {
				cfg, err := jpeg.DecodeConfig(bytes.NewReader(e.Data))
				if err != nil || !surfaceMatches(cfg.Width, cfg.Height, width, height) {
					if time.Since(last) > 150*time.Millisecond {
						v.metrics.Lock()
						if ctx.Err() != nil {
							v.metrics.Unlock()
							return
						}
						// Unwatch cancels the subscription, but the browser may
						// still be completing the snapshot. Wait for its reply.
						snapshot, stop := context.WithTimeout(p.ctx, 2*time.Second)
						shot, err := chromium(snapshot, page.CaptureScreenshot, page.CaptureScreenshotParams{Format: "jpeg", Quality: new(int64(96))})
						stop()
						v.metrics.Unlock()
						if err == nil {
							v.publish(ctx, shot.Data)
							last = time.Now()
						}
					}
					continue
				}
			}
			// Limit transport cost while still sending the last frame of short animations.
			if delay := time.Until(last.Add(time.Second / 60)); delay > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(delay):
				}
			}
			v.publish(ctx, e.Data)
			last = time.Now()
		}
	}()
	_, err := chromium(call, page.StartScreencast, page.StartScreencastParams{Format: "jpeg", Quality: new(int64(96)), MaxFramesInFlight: 2, SendLastFrame: new(true)})
	return err
}

// UserAction is an allowlist. The live socket never accepts scripts or raw CDP.
type UserAction struct {
	DPR                  float64  `json:"dpr,omitempty"`
	Accept               bool     `json:"accept"`
	FPS                  int      `json:"fps,omitempty"`
	Codecs               []string `json:"codecs,omitempty"`
	Local                bool     `json:"local"`
	Delta                bool     `json:"delta"`
	Preview              bool     `json:"preview,omitempty"`
	Paused               bool     `json:"paused,omitempty"`
	Touch                bool     `json:"touch"`
	Mobile               bool     `json:"mobile"`
	Request              int64    `json:"request"`
	Name                 string   `json:"name"`
	TabID                string   `json:"tabId"`
	URL                  string   `json:"url"`
	Text                 string   `json:"text"`
	Key                  string   `json:"key"`
	Code                 string   `json:"code"`
	KeyCode              int64    `json:"keyCode"`
	Button               string   `json:"button"`
	Buttons              int64    `json:"buttons"`
	Modifiers            int64    `json:"modifiers"`
	Clicks               int64    `json:"clicks"`
	X, Y, DeltaX, DeltaY float64
	Width, Height        int
}

func ValidURL(raw string) bool {
	if raw == "about:blank" {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && u.Hostname() != "" && (u.Scheme == "http" || u.Scheme == "https") && len(raw) <= 8192
}

// Keep privileged WebUI navigation out of the agent's URL policy.
func validUserURL(raw string) bool {
	if ValidURL(raw) {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "chrome" || len(raw) > 8192 || u.User != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Host)
	for _, ch := range host {
		if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '.') {
			return false
		}
	}
	// Chromium also recognizes process control and deliberate crash/hang
	// commands under chrome://. They are not navigable WebUI pages.
	switch strings.TrimRight(host, ".") {
	case "", "quit", "restart", "kill", "hang", "shorthang", "uithreadhang", "crash", "crashdump",
		"badcastcrash", "inducebrowsercrashforrealz", "inducebrowserdcheckforrealz",
		"inducebrowserheapcorruption", "heapcorruptioncrash", "gpuclean", "gpucrash", "gpuhang",
		"memory-exhaust", "memory-pressure-critical", "memory-pressure-moderate", "blink-oom", "v8-oom":
		return false
	}
	return true
}

func (pages *Pages) User(ctx context.Context, id string, u UserAction) (Result, error) {
	switch u.Name {
	case "ensureTab":
		u.TabID, u.URL = "", "about:blank"
		fallthrough
	case "new", "open", "viewport":
		if u.URL == "" {
			u.URL = "about:blank"
		}
		if !validUserURL(u.URL) {
			return Result{}, errors.New("expected an HTTP, HTTPS or supported chrome:// page")
		}
		if u.Width == 0 && u.Name != "viewport" {
			u.Width = 1280
		}
		if u.Height == 0 && u.Name != "viewport" {
			u.Height = 800
		}
		if u.Width < 320 || u.Width > 3840 || u.Height < 240 || u.Height > 2160 {
			return Result{}, errors.New("invalid viewport")
		}
		if u.DPR != 0 && (!u.Mobile || u.DPR < 1 || u.DPR > 4 || float64(u.Width*u.Height)*u.DPR*u.DPR > 33554432) {
			return Result{}, errors.New("invalid mobile pixel ratio")
		}
	case "close", "back", "forward", "reload", "cursor", "selection", "keyboard", "keyboardMap", "mouseMoved", "mousePressed", "mouseReleased", "mouseWheel", "touchStart", "touchMove", "touchEnd", "touchCancel", "keyDown", "keyUp", "text", "inspect", "capture", "sampleColor":
	default:
		return Result{}, errors.New("invalid browser command")
	}
	if u.Name != "new" && u.Name != "ensureTab" && u.TabID == "" {
		return Result{}, errTab
	}
	return pages.run(ctx, id, Action{Name: u.Name, TabID: u.TabID, URL: u.URL, Text: u.Text, Code: u.Code, Key: u.Key, KeyCode: u.KeyCode, Button: u.Button, Buttons: u.Buttons, ModifierMask: u.Modifiers, Clicks: u.Clicks, X: u.X, Y: u.Y, DeltaX: u.DeltaX, DeltaY: u.DeltaY, Width: u.Width, Height: u.Height, Touch: u.Touch, Mobile: u.Mobile, DPR: u.DPR}, true)
}

func (p *Page) viewport(ctx context.Context, a Action) error {
	p.stream.metrics.Lock()
	defer p.stream.metrics.Unlock()
	// Navigation does not end a DevTools emulation session or reset its DPR.
	if p.device != nil && a.Name == "open" {
		return nil
	}
	w, h := int64(a.Width), int64(a.Height)
	orientation := &emulation.ScreenOrientation{Type: emulation.ScreenOrientationTypePortraitPrimary}
	if w > h {
		orientation.Type = emulation.ScreenOrientationTypeLandscapePrimary
		if a.Mobile {
			orientation.Angle = 90
		}
	}
	_, err := chromium(ctx, emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: w, Height: h, ScreenWidth: w, ScreenHeight: h, DeviceScaleFactor: max(1, a.DPR), ScreenOrientation: orientation, Mobile: a.Mobile})
	if err != nil {
		return err
	}
	p.Width, p.Height, p.Mobile = a.Width, a.Height, a.Mobile
	p.DPR, p.device = a.DPR, nil
	if err := p.resizeCaptures(ctx); err != nil {
		return err
	}
	_, err = chromium(ctx, emulation.SetTouchEmulationEnabled, emulation.SetTouchEmulationEnabledParams{Enabled: a.Touch, MaxTouchPoints: 5})
	if err == nil {
		p.Touch = a.Touch
	}
	return err
}

// The stream uses emulated screen pixels. CDP input uses CSS pixels relative
// to the visual viewport. Mobile sites without a viewport declaration can
// lay out at 980px and shrink to fit. DPR and the viewer zoom are unrelated.
func (p *Page) inputPoint(ctx context.Context, a Action) (float64, float64, error) {
	if !p.Mobile {
		return a.X, a.Y, nil
	}
	layout, err := chromium(ctx, page.GetLayoutMetrics, cdp.Empty{})
	if err != nil {
		return 0, 0, err
	}
	if v := layout.CSSVisualViewport; v != nil && v.Scale > 0 {
		return a.X / v.Scale, a.Y / v.Scale, nil
	}
	return a.X, a.Y, nil
}

func (p *Page) input(ctx context.Context, a Action) (Result, error) {
	switch a.Name {
	case "sampleColor":
		// Only on click. Sample the composited viewport before video encoding.
		// Using the actual PNG dimensions also handles fractional DPR and
		// mobile page scale without document scroll or CDP clip offsets.
		if a.Width != p.Width || a.Height != p.Height || a.X < 0 || a.Y < 0 || a.X > float64(p.Width) || a.Y > float64(p.Height) {
			return Result{}, errors.New("invalid color sample position")
		}
		p.stream.metrics.Lock()
		shot, err := chromium(ctx, page.CaptureScreenshot, page.CaptureScreenshotParams{Format: "png", FromSurface: new(true)})
		p.stream.metrics.Unlock()
		if err != nil {
			return Result{}, err
		}
		img, err := png.Decode(bytes.NewReader(shot.Data))
		if err != nil {
			return Result{}, err
		}
		w, h := img.Bounds().Dx(), img.Bounds().Dy()
		x := min(w-1, int(a.X*float64(w)/float64(p.Width)))
		y := min(h-1, int(a.Y*float64(h)/float64(p.Height)))
		r, g, b, _ := img.At(x, y).RGBA()
		return Result{Text: fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)}, nil
	case "touchStart", "touchMove", "touchEnd", "touchCancel":
		if !p.Touch {
			return Result{}, errors.New("touch emulation is off")
		}
		points := []*input.TouchPoint{}
		if a.Name == "touchStart" || a.Name == "touchMove" {
			x, y, err := p.inputPoint(ctx, a)
			if err != nil {
				return Result{}, err
			}
			points = append(points, &input.TouchPoint{X: x, Y: y})
		}
		_, err := chromium(ctx, input.DispatchTouchEvent, input.DispatchTouchEventParams{Type: input.DispatchTouchEventType(a.Name), TouchPoints: points, Modifiers: a.ModifierMask})
		return Result{}, err
	case "mousePressed", "mouseReleased", "mouseMoved", "mouseWheel":
		x, y, err := p.inputPoint(ctx, a)
		if err != nil {
			return Result{}, err
		}
		params := input.DispatchMouseEventParams{Type: input.DispatchMouseEventType(a.Name), Button: input.MouseButton(a.Button), Buttons: a.Buttons, ClickCount: a.Clicks, Modifiers: a.ModifierMask, X: x, Y: y}
		if a.Name == "mouseWheel" {
			// cdproto omits zero-valued deltas. Chrome requires both axes,
			// including the stationary axis on a single-axis wheel.
			type wheel struct {
				input.DispatchMouseEventParams
				DeltaX float64 `json:"deltaX"`
				DeltaY float64 `json:"deltaY"`
			}
			_, err := chromium(ctx, cdp.Command[wheel, cdp.Empty]{Method: input.CommandDispatchMouseEvent}, wheel{params, a.DeltaX, a.DeltaY})
			return Result{}, err
		}
		_, err = chromium(ctx, input.DispatchMouseEvent, params)
		if err != nil {
			return Result{}, err
		}
		if a.Name == "mouseMoved" && a.Buttons&1 != 0 {
			return Result{}, nil
		}
		fallthrough
	case "cursor":
		call, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
		defer cancel()
		cursor, _ := chromedp.Run(call, chromedp.Evaluate[string](fmt.Sprintf("(%s)(%f,%f)", cursorScript, a.X, a.Y)))
		if len(cursor) > 30 {
			cursor = ""
		}
		return Result{Text: cursor}, nil
	case "keyDown", "keyUp":
		_, err := chromium(ctx, input.DispatchKeyEvent, input.DispatchKeyEventParams{Type: input.DispatchKeyEventType(a.Name), Key: a.Key, Code: a.Code, WindowsVirtualKeyCode: a.KeyCode, Modifiers: a.ModifierMask, Text: a.Text})
		return Result{}, err
	case "text":
		_, err := chromium(ctx, input.InsertText, input.InsertTextParams{Text: a.Text})
		return Result{}, err
	case "keyboardMap":
		call, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
		defer cancel()
		boxes, err := chromedp.Run(call, chromedp.Evaluate[[][4]float64]("("+keyboardScript+")().visible()"))
		if err != nil || len(boxes) > 128 {
			return Result{Text: "[]"}, nil
		}
		data, err := json.Marshal(boxes)
		return Result{Text: string(data)}, err
	case "selection", "keyboard":
		// A touch preflight returns only a boolean, even on password fields.
		script := fmt.Sprintf(`(()=>{
			const v=visualViewport, scale=v.scale
			let x=v.offsetLeft+%f/scale,y=v.offsetTop+%f/scale
			let doc=document, el=doc.elementFromPoint(x,y)
			for(let depth=0;depth<10 && el;depth++){
				if(el.shadowRoot){
					const inner=el.shadowRoot.elementFromPoint(x,y)
					if(!inner||inner===el) break
					el=inner
					continue
				}
				if(el.localName!=='iframe'||!el.contentDocument) break
				const b=el.getBoundingClientRect()
				x=(x-b.left)*el.offsetWidth/b.width-el.clientLeft
				y=(y-b.top)*el.offsetHeight/b.height-el.clientTop
				doc=el.contentDocument
				el=doc.elementFromPoint(x,y)
			}
			if(%t) return (%s)().editable(el)
			const link=el?.closest('a[href]')?.href
			const field=el?.getRootNode().activeElement??doc.activeElement
			let text=''
			if(field?.localName==='input'||field?.localName==='textarea'){
				if(field.type!=='password' && field.selectionStart!=null)
					text=field.value.slice(field.selectionStart,field.selectionEnd)
			}else text=doc.getSelection()?.toString()||''
			return {text:text.slice(0,65536),url:location.href,link:typeof link==='string' && /^https?:\/\//i.test(link)?link.slice(0,8192):''}
		})()`, a.X, a.Y, a.Name == "keyboard", keyboardScript)
		data, err := chromedp.Run(ctx, chromedp.Evaluate[json.RawMessage](script))
		return Result{Text: string(data)}, err
	case "inspect", "capture":
		// Coordinates are CSS pixels in the source viewport, independent of viewer scale.
		// Mobile pages without a viewport meta tag can have a wider layout
		// viewport. Convert both the hit test and its result at the same scale.
		script := fmt.Sprintf(`(()=>{
			const v=visualViewport,s=v.scale,x=v.offsetLeft,y=v.offsetTop
			const e=document.elementFromPoint(x+%f/s,y+%f/s),r=e?.getBoundingClientRect()
			return {url:location.href,width:%d,height:%d,rect:r&&{
				x:(r.x-x)*s,y:(r.y-y)*s,w:r.width*s,h:r.height*s,tag:e.localName
			}}
		})()`, a.X, a.Y, p.Width, p.Height)
		data, err := chromedp.Run(ctx, chromedp.Evaluate[json.RawMessage](script))
		if err != nil {
			return Result{}, err
		}
		result := Result{Text: string(data)}
		if a.Name == "capture" {
			shot, err := chromium(ctx, page.CaptureScreenshot, page.CaptureScreenshotParams{Format: "jpeg", Quality: new(int64(92))})
			if err != nil {
				return Result{}, err
			}
			result.Data = shot.Data
		}
		return result, nil
	default:
		return p.act(ctx, a)
	}
}
