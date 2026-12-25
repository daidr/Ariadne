package browser

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"time"

	"github.com/chromedp/cdproto/page"
	js "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

//go:embed controls.js
var controlsScript string

type Caret struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Height float64 `json:"height"`
}

type Picker struct {
	Kind     string `json:"kind"`
	Value    string `json:"value"`
	Min      string `json:"min"`
	Max      string `json:"max"`
	Step     string `json:"step"`
	Base     string `json:"base"`
	Required bool   `json:"required"`
}

func (v *DialogView) Carets() <-chan Caret { return v.carets }

func (h *dialogHub) moveCaret(tab string, c Caret) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for v := range h.viewers {
		if v.tab != tab {
			continue
		}
		select {
		case <-v.carets:
		default:
		}
		v.carets <- c
	}
}

func (h *dialogHub) cancelPicker(tab string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if d := h.pending[tab]; d != nil && d.Picker != nil {
		h.finish(tab, dialogAnswer{})
	}
}

func (p *Page) installControls(ctx context.Context, hub *dialogHub) {
	// Only the isolated world can request a picker or set the IME position.
	const world = "Ariadne controls"
	const name = "ariadneControl"
	if _, err := chromium(ctx, js.AddBinding, js.AddBindingParams{Name: name, ExecutionContextName: world}); err != nil {
		return
	}
	events := chromedp.Events(ctx, js.BindingCalled)
	go receive(events, func(e js.EventBindingCalled) {
		if e.Name != name || len(e.Payload) > 4096 {
			return
		}
		var msg struct {
			Caret  *Caret  `json:"caret"`
			Picker *Picker `json:"picker"`
			Origin string  `json:"origin"`
			Seq    int     `json:"seq"`
		}
		if json.Unmarshal([]byte(e.Payload), &msg) != nil {
			return
		}
		if msg.Caret != nil {
			hub.moveCaret(p.ID, *msg.Caret)
			return
		}
		if msg.Picker == nil || msg.Seq <= 0 {
			return
		}
		switch msg.Picker.Kind {
		case "date", "time", "datetime-local", "month", "week", "color":
		default:
			return
		}
		d := &Dialog{Type: "picker", Origin: msg.Origin, Picker: msg.Picker}
		// Keep processing caret events while the viewer chooses a value.
		go func() {
			answer := hub.present(ctx, p.ID, d, false)
			if ctx.Err() != nil {
				return
			}
			value, _ := json.Marshal(answer.PromptText)
			call, stop := context.WithTimeout(ctx, 2*time.Second)
			defer stop()
			// Evaluate in the originating frame only. Navigation invalidates the
			// execution context and the script also verifies the original element.
			_, _ = chromium(call, js.Evaluate, js.EvaluateParams{
				ContextID: e.ExecutionContextID, Expression: fmt.Sprintf("globalThis.ariadneFinishPicker?.(%d,%s)", msg.Seq, value),
			})
		}()
	})
	_, _ = chromium(ctx, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
		WorldName: world, Source: controlsScript, RunImmediately: new(true),
	})
}
