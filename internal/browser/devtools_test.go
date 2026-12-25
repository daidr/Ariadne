package browser

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestEmbeddedDevTools(t *testing.T) {
	if testing.Short() || installed() == "" || strings.Contains(installed(), "headless-shell") {
		t.Skip("requires full Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	pages := New(ctx, t.TempDir(), nil)
	defer pages.Close(context.Background())
	const id = "project/debug"
	tab, err := pages.User(ctx, id, UserAction{Name: "new"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pages.DevToolsAsset(ctx, id, "../outside.js"); err == nil {
		t.Fatal("unexpected asset")
	}
	asset, err := pages.DevToolsAsset(ctx, id, "entrypoints/devtools_app/devtools_app.js")
	if err != nil || len(asset) == 0 {
		t.Fatal("missing bundled frontend", err)
	}
	if _, err := pages.Inspect(ctx, "project/other", tab.Text); err == nil {
		t.Fatal("cross-thread debugging")
	}
	conn, err := pages.Inspect(ctx, id, tab.Text)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if conn.ctx.Err() == nil {
			conn.Close()
		}
	}()
	query := func(request, expected string) {
		t.Helper()
		if err := conn.Send(ctx, []byte(request)); err != nil {
			t.Fatal(err)
		}
		for {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-conn.Done():
				t.Fatal("inspector closed")
			case msg := <-conn.Messages():
				var reply struct{ ID int }
				if json.Unmarshal([]byte(msg), &reply) != nil || reply.ID == 0 {
					continue
				}
				if !strings.Contains(msg, expected) {
					t.Fatal(msg)
				}
				return
			}
		}
	}
	query(`{"id":1,"method":"Runtime.evaluate","params":{"expression":"6 * 7"}}`, `"value":42`)
	query(`{"id":2,"method":"Target.getTargets"}`, `"code":-32601`)
	query(`{"id":3,"method":"DOM.getDocument"}`, `"nodeName":"#document"`)
	state, err := pages.State(ctx, id)
	if err != nil || len(state.Tabs) != 1 || state.Tabs[0].ID != tab.Text {
		t.Fatal("anchor leaked", state, err)
	}
	// Chrome sends zero dimensions when the scaled preview fits in its
	// placeholder. The stream must still use the unscaled screen dimensions.
	// Use integral compositor bounds at both 1.5x and 2x (456 * 2.5 = 1140)
	// so rounding cannot expose a background column at the sampled corner.
	query(`{"id":4,"method":"Emulation.setDeviceMetricsOverride","params":{"width":0,"height":0,"screenWidth":456,"screenHeight":720,"scale":0.7,"deviceScaleFactor":2.5,"dontSetVisibleSize":true,"mobile":true}}`, `"result"`)
	query(`{"id":5,"method":"Emulation.setTouchEmulationEnabled","params":{"enabled":true,"maxTouchPoints":1}}`, `"result"`)
	// Chromium can expose 1.5 * float32(2.5 / 1.5) at compositor scale 1.5.
	query(`{"id":6,"method":"Runtime.evaluate","params":{"expression":"[screen.width,screen.height,Math.fround(devicePixelRatio),navigator.maxTouchPoints].join(':')"}}`, `"value":"456:720:2.5:1"`)
	query(`{"id":7,"method":"Emulation.setDeviceMetricsOverride","params":{"width":99999,"height":720,"deviceScaleFactor":3}}`, `"code":-32602`)
	device, err := pages.State(ctx, id)
	if err != nil || len(device.Tabs) != 1 || device.Tabs[0].Width != 456 || device.Tabs[0].Height != 720 || device.Tabs[0].DPR != 2.5 || !device.Tabs[0].Mobile || !device.Tabs[0].Touch {
		t.Fatal("unexpected device state", device, err)
	}
	// Without a viewport meta tag the CSS layout is wider than the emulated
	// screen. Hit the same visible button via both Mobile input modes.
	query(`{"id":12,"method":"Runtime.evaluate","params":{"expression":"document.body.innerHTML='<button style=position:fixed;left:40%;top:40%;width:20%;height:20%>hit</button>'; window.hits=[]; document.querySelector('button').onpointerdown=e=>hits.push(e.pointerType); visualViewport.scale<1"}}`, `"value":true`)
	press := func(names ...string) {
		t.Helper()
		for _, name := range names {
			if _, err := pages.User(ctx, id, UserAction{Name: name, TabID: tab.Text, X: 228, Y: 360, Button: "left", Clicks: 1}); err != nil {
				t.Fatal(name, err)
			}
		}
	}
	press("touchStart", "touchEnd")
	query(`{"id":13,"method":"Emulation.setTouchEmulationEnabled","params":{"enabled":false}}`, `"result"`)
	press("mousePressed", "mouseReleased")
	query(`{"id":14,"method":"Runtime.evaluate","params":{"expression":"hits.join(',')"}}`, `"value":"touch,mouse"`)
	query(`{"id":11,"method":"Runtime.evaluate","params":{"expression":"document.head.innerHTML='<meta name=viewport content=width=device-width>'; document.body.style='margin:0;height:2200px;background:#3286cc';document.body.innerHTML='<div style=position:fixed;right:0;bottom:0;width:32px;height:32px;background:#d26049></div>';scrollTo(0,350);scrollY"}}`, `"value":350`)
	for _, point := range []struct {
		x, y float64
		want string
	}{{12.5, 20, "#3286cc"}, {450, 714, "#d26049"}, {456, 720, "#d26049"}} {
		got, err := pages.User(ctx, id, UserAction{Name: "sampleColor", TabID: tab.Text, X: point.x, Y: point.y, Width: 456, Height: 720})
		if err != nil || got.Text != point.want || len(got.Data) != 0 {
			t.Fatalf("sample %+v: %q, %v", point, got.Text, err)
		}
	}
	query(`{"id":8,"method":"Emulation.clearDeviceMetricsOverride"}`, `"result"`)
	query(`{"id":9,"method":"Runtime.evaluate","params":{"expression":"[screen.width,screen.height,Math.fround(devicePixelRatio),navigator.maxTouchPoints].join(':')"}}`, `"value":"1280:800:1:0"`)
	query(`{"id":10,"method":"Emulation.setDeviceMetricsOverride","params":{"width":393,"height":852,"deviceScaleFactor":3,"mobile":true}}`, `"result"`)
	conn.Close()
	restored, err := pages.State(ctx, id)
	if err != nil || len(restored.Tabs) != 1 || restored.Tabs[0].Width != 1280 || restored.Tabs[0].Height != 800 || restored.Tabs[0].DPR != 0 || restored.Tabs[0].Touch {
		t.Fatal("inspector left a device override", restored, err)
	}
}
