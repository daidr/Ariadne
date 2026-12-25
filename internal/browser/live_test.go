package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestUserChromeURLs(t *testing.T) {
	for _, raw := range []string{"chrome://version", "chrome://settings/privacy", "chrome://flags/#enable-gpu", "chrome://history/?q=test", "CHROME://gpu/"} {
		if !validUserURL(raw) || ValidURL(raw) {
			t.Errorf("expected user-only navigation for %q", raw)
		}
	}
	for _, raw := range []string{"chrome://", "chrome:///settings", "chrome:settings", "chrome://quit", "chrome://RESTART/", "chrome://crash/browser", "chrome://gpu:8080", "chrome://x@settings", "chrome-untrusted://newtab", "file:///home/", "javascript:alert(1)"} {
		if validUserURL(raw) {
			t.Errorf("unexpected URL allowed: %q", raw)
		}
	}
}

func TestInitialTabAndChromeNavigation(t *testing.T) {
	if testing.Short() || installed() == "" {
		t.Skip("requires local Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	pages := New(ctx, t.TempDir(), nil)
	defer pages.Close(context.Background())
	const id = "project/empty"
	request := func(a UserAction) {
		t.Helper()
		if _, err := pages.User(ctx, id, a); err != nil {
			t.Fatal(a.Name, err)
		}
	}
	onlyTab := func() Tab {
		t.Helper()
		state, err := pages.State(ctx, id)
		if err != nil || len(state.Tabs) != 1 || state.Agent != "" {
			t.Fatal(state, err)
		}
		return state.Tabs[0]
	}
	request(UserAction{Name: "ensureTab"})
	tab := onlyTab()
	if tab.URL != "about:blank" || tab.CreatedBy != "user" {
		t.Fatal(tab)
	}
	request(UserAction{Name: "open", TabID: tab.ID, URL: "chrome://version"})
	request(UserAction{Name: "ensureTab"})
	if current := onlyTab(); current.ID != tab.ID || current.URL != "chrome://version/" {
		t.Fatal(current)
	}
	request(UserAction{Name: "close", TabID: tab.ID})
	request(UserAction{Name: "ensureTab"})
	if current := onlyTab(); current.ID == tab.ID || current.URL != "about:blank" {
		t.Fatal(current)
	}
}

func TestPhoneTabMetrics(t *testing.T) {
	if testing.Short() || installed() == "" {
		t.Skip("requires local Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	pages := New(ctx, t.TempDir(), nil)
	defer pages.Close(context.Background())
	const id = "project/phone"
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><button>OK</button>`)
	}))
	defer site.Close()
	phone := UserAction{Name: "ensureTab", Width: 390, Height: 743, Mobile: true, Touch: true, DPR: 3}
	for _, dpr := range []float64{-1, 0.2, 5} {
		bad := phone
		bad.DPR = dpr
		if _, err := pages.User(ctx, id, bad); err == nil {
			t.Fatalf("accepted DPR %v", dpr)
		}
	}
	result, err := pages.User(ctx, id, phone)
	if err != nil {
		t.Fatal(err)
	}
	tab := result.Text
	for _, a := range []UserAction{{Name: "ensureTab"}, {Name: "open", TabID: tab, URL: site.URL}} {
		if _, err := pages.User(ctx, id, a); err != nil {
			t.Fatal(err)
		}
	}
	state, err := pages.State(ctx, id)
	if err != nil || len(state.Tabs) != 1 || state.Tabs[0].Width != 390 || state.Tabs[0].Height != 743 || state.Tabs[0].DPR != 3 || !state.Tabs[0].Touch || !state.Tabs[0].Mobile {
		t.Fatal(state, err)
	}
	value, err := pages.Do(ctx, id, Action{Name: "evaluate", TabID: tab, Script: "[innerWidth,innerHeight,devicePixelRatio,navigator.maxTouchPoints].join(':')"})
	if err != nil || !strings.Contains(value.Text, "390:743:3:5") {
		t.Fatal(value, err)
	}
}

func TestSharedTabsLiveControlAndCapture(t *testing.T) {
	if testing.Short() || installed() == "" {
		t.Skip("requires local Chromium")
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>Live</title><button style="cursor:pointer;width:150px;height:80px" onclick="this.textContent='Clicked'">Press</button><input autofocus/><div style="width:2500px;height:2000px"></div>`)
	}))
	defer site.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	pages := New(ctx, t.TempDir(), nil)
	defer pages.Close(context.Background())
	const id = "project/thread"
	agent := func(a Action) Result {
		t.Helper()
		r, err := pages.Do(ctx, id, a)
		if err != nil {
			t.Fatal(a.Name, err)
		}
		return r
	}
	user := func(a UserAction) Result {
		t.Helper()
		r, err := pages.User(ctx, id, a)
		if err != nil {
			t.Fatal(a.Name, err)
		}
		return r
	}
	agent(Action{Name: "open", URL: site.URL, Width: 800, Height: 600})
	state, err := pages.State(ctx, id)
	if err != nil || len(state.Tabs) != 1 || state.Agent == "" {
		t.Fatal(state, err)
	}
	first := state.Agent
	agent(Action{Name: "evaluate", Script: "localStorage.setItem('test','shared')"})
	second := user(UserAction{Name: "new", URL: site.URL}).Text
	if second == "" || first == second {
		t.Fatal(second)
	}
	if r := agent(Action{Name: "evaluate", TabID: second, Script: "localStorage.getItem('test')"}); !strings.HasPrefix(r.Text, `"shared"`) {
		t.Fatal("tabs do not share storage", r.Text)
	}
	agent(Action{Name: "switch", TabID: first})
	const other = "project/other"
	if _, err := pages.Do(ctx, other, Action{Name: "open", URL: site.URL, Width: 800, Height: 600}); err != nil {
		t.Fatal(err)
	}
	if r, err := pages.Do(ctx, other, Action{Name: "evaluate", Script: "localStorage.getItem('test')"}); err != nil || !strings.HasPrefix(r.Text, "null") {
		t.Fatal("storage leaked across conversations", r.Text, err)
	}
	if _, err = pages.User(ctx, other, UserAction{Name: "close", TabID: first}); err == nil {
		t.Fatal("cross-conversation access")
	}
	pages.ClosePage(other)
	if r := agent(Action{Name: "snapshot"}); !strings.Contains(r.Text, first) {
		t.Fatal(r.Text)
	}
	frames, stop, err := pages.Watch(ctx, id, first)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	frame := func() {
		t.Helper()
		select {
		case b := <-frames:
			if !bytes.HasPrefix(b, []byte{255, 216}) {
				t.Fatal("not a JPEG")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("missing live frame")
		}
	}
	frame()
	if result := agent(Action{Name: "tabs"}); !strings.Contains(result.Text, `"viewed":true`) {
		t.Fatal(result.Text)
	}
	agent(Action{Name: "switch", TabID: second})
	waiting := make(chan error, 1)
	go func() {
		_, err := pages.Do(ctx, id, Action{Name: "wait", TabID: first, Text: "Clicked", Millis: 5000})
		waiting <- err
	}()
	// Observe the wait starting before the user clicks.
	for {
		state, err := pages.State(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if state.Agent == first {
			break
		}
		select {
		case err := <-waiting:
			t.Fatal("wait ended before user input", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	for _, name := range []string{"mousePressed", "mouseReleased"} {
		user(UserAction{Name: name, TabID: first, X: 40, Y: 30, Button: "left", Clicks: 1})
	}
	if err := <-waiting; err != nil {
		t.Fatal("user input blocked by wait", err)
	}
	if state, err := pages.State(ctx, id); err != nil || state.Tabs[0].UserActive || state.Tabs[1].UserActive {
		t.Fatal("clicking alone must not imply takeover", state, err)
	}
	agent(Action{Name: "evaluate", TabID: second, Script: "document.title='Other'"})
	agent(Action{Name: "snapshot", TabID: first})
	frame()
	capture := user(UserAction{Name: "capture", TabID: first, X: 40, Y: 30})
	if !strings.Contains(capture.Text, `"tag":"button"`) || !bytes.HasPrefix(capture.Data, []byte{255, 216}) {
		t.Fatal(capture.Text)
	}
	if got := user(UserAction{Name: "mouseMoved", TabID: first, X: 40, Y: 30}).Text; got != "pointer" {
		t.Fatal("cursor", got)
	}
	user(UserAction{Name: "mouseMoved", TabID: first, X: 41, Y: 30})
	agent(Action{Name: "evaluate", Script: `(()=>{const e=document.querySelector('input');e.value='selection example';e.focus();e.setSelectionRange(0,9)})()`})
	if got := user(UserAction{Name: "selection", TabID: first}).Text; !strings.Contains(got, `"text":"selection"`) {
		t.Fatal(got)
	}
	agent(Action{Name: "evaluate", Script: `(()=>{const e=document.querySelector('input');e.type='password';e.select()})()`})
	if got := user(UserAction{Name: "selection", TabID: first}).Text; !strings.Contains(got, `"text":""`) {
		t.Fatal("password selection must be private")
	}
	agent(Action{Name: "evaluate", Script: `document.querySelector('input').style.cssText='position:fixed;top:10px;left:200px;width:100px;height:48px'`})
	checkKeyboard := func(x float64, want string) {
		t.Helper()
		if got := user(UserAction{Name: "keyboard", TabID: first, X: x, Y: 30}).Text; got != want {
			t.Fatalf("keyboard at x=%v: got %q, want %q", x, got, want)
		}
	}
	checkKeyboard(40, "false")
	checkKeyboard(220, "true")
	checkMap := func(want int) {
		t.Helper()
		got := user(UserAction{Name: "keyboardMap", TabID: first}).Text
		var boxes [][4]float64
		if err := json.Unmarshal([]byte(got), &boxes); err != nil || len(boxes) != want {
			t.Fatalf("expected %d visible text fields, got %s", want, got)
		}
		if want > 0 && (boxes[0][0] > 220 || boxes[0][2] <= 220 || boxes[0][1] > 30 || boxes[0][3] <= 30) {
			t.Fatalf("input missing from keyboard map: %s", got)
		}
	}
	checkMap(1)
	agent(Action{Name: "evaluate", Script: `document.querySelector('input').readOnly=true`})
	checkKeyboard(220, "false")
	checkMap(0)
	user(UserAction{Name: "mouseWheel", TabID: first, X: 40, Y: 30, DeltaY: 100})
	user(UserAction{Name: "mouseWheel", TabID: first, X: 40, Y: 30, DeltaX: 80})
	if got := agent(Action{Name: "evaluate", Script: `new Promise(resolve=>{let n=0;function check(){if(scrollX>0&&scrollY>0||++n>40)resolve(scrollX>0&&scrollY>0);else setTimeout(check,20)}check()})`}); !strings.HasPrefix(got.Text, "true") {
		t.Fatal("wheel did not scroll on both axes", got.Text)
	}
	if r := agent(Action{Name: "snapshot"}); !strings.Contains(r.Text, "Clicked") {
		t.Fatal(r.Text)
	}
	agent(Action{Name: "switch", TabID: second})
	user(UserAction{Name: "text", TabID: second, Text: "hello"})
	view := pages.WatchControl(id, second)
	defer view.Close()
	// Wait for earlier short actions to expire. Reading a snapshot or moving
	// the user's pointer must never trigger a takeover affordance.
	if <-view.Events() {
		select {
		case active := <-view.Events():
			if active {
				t.Fatal("activity did not end")
			}
		case <-time.After(agentActivityTail + time.Second):
			t.Fatal("activity did not expire")
		}
	}
	agent(Action{Name: "snapshot", TabID: second})
	user(UserAction{Name: "mouseMoved", TabID: second, X: 4, Y: 4})
	select {
	case active := <-view.Events():
		t.Fatal("unexpected activity", active)
	default:
	}
	interrupted := make(chan error, 1)
	go func() {
		_, err := pages.Do(ctx, id, Action{Name: "evaluate", TabID: second, Script: "new Promise(resolve=>setTimeout(resolve,10000))"})
		interrupted <- err
	}()
	select {
	case active := <-view.Events():
		if !active {
			t.Fatal("no activity")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no notification during agent command")
	}
	view.Take(second)
	select {
	case err := <-interrupted:
		if !errors.Is(err, errUserControl) {
			t.Fatal("command not interrupted", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("takeover queued behind agent command")
	}
	otherView := pages.WatchControl(id, second)
	otherView.Close()
	agent(Action{Name: "evaluate", TabID: first, Script: "1"})
	if state, err := pages.State(ctx, id); err != nil || !state.Tabs[1].UserActive {
		t.Fatal("lost takeover", state, err)
	}
	for _, name := range []string{"close", "snapshot", "click"} {
		if _, err := pages.Do(ctx, id, Action{Name: name, TabID: second}); !errors.Is(err, errUserControl) {
			t.Fatal("agent accessed a held tab", name, err)
		}
	}
	view.Close()
	agent(Action{Name: "switch", TabID: second})
	agent(Action{Name: "close"})
	if state, _ := pages.State(ctx, id); len(state.Tabs) != 1 || state.Tabs[0].ID != first {
		t.Fatal(state)
	}
	stop()
	user(UserAction{Name: "close", TabID: first})
	if state, _ := pages.State(ctx, id); len(state.Tabs) != 0 {
		t.Fatal(state)
	}
}

func TestSurfaceFrames(t *testing.T) {
	for _, tc := range []struct {
		w, h int
		ok   bool
	}{{758, 369, false}, {1024, 825, false}, {1024, 768, true}, {1536, 1152, true}, {1536, 1066, false}} {
		if surfaceMatches(tc.w, tc.h, 1024, 768) != tc.ok {
			t.Fatal(tc)
		}
	}
	if !surfaceMatches(816, 1266, 390, 844) {
		t.Fatal("mobile padding")
	}
}
