package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLivePickersAndCaret(t *testing.T) {
	if testing.Short() || installed() == "" {
		t.Skip("requires local Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><style>body{margin:0}input,textarea{margin:0 0 0 150px;display:block;width:240px;height:50px;box-sizing:border-box;font:16px monospace}textarea{height:110px}</style>
 <input type=date value="2026-12-25" min="2026-12-01" max="2026-12-31">
 <input type=time value="10:00" step="900">
 <input type=color value="#7788aa">
 <input type=datetime-local>
 <input type=month>
 <input type=week>
 <input value="sample text"><textarea>line one
line two</textarea>
 <div contenteditable style="margin-left:180px;height:50px;font:20px monospace">some words</div>
 <iframe style="margin-left:100px;transform-origin:top left;transform:scale(1.5);border:0" srcdoc="<input style='margin-left:50px;font:16px monospace' value='embedded'>"></iframe>
 <div style="height:1000px"></div>
 <script>document.title='';document.addEventListener('input',()=>document.title='input');document.addEventListener('change',e=>document.title+=':'+e.target.value)</script>`)
	}))
	defer site.Close()
	pages := New(ctx, t.TempDir(), nil)
	defer pages.Close(context.Background())
	const id = "project/controls"
	tab, err := pages.User(ctx, id, UserAction{Name: "new", URL: site.URL})
	if err != nil {
		t.Fatal(err)
	}
	v := pages.WatchDialogs(id, tab.Text)
	defer v.Close()
	action := func(a UserAction) {
		t.Helper()
		a.TabID = tab.Text
		if _, err := pages.User(ctx, id, a); err != nil {
			t.Fatal(err)
		}
	}
	click := func(x, y float64) {
		t.Helper()
		action(UserAction{Name: "mousePressed", Button: "left", Clicks: 1, Buttons: 1, X: x, Y: y})
		action(UserAction{Name: "mouseReleased", Button: "left", Clicks: 1, X: x, Y: y})
	}
	for i, c := range []struct{ kind, value string }{{"date", "2026-12-30"}, {"time", "12:45"}, {"color", "#ff8800"}, {"datetime-local", "2026-12-24T09:15"}, {"month", "2026-12"}, {"week", "2026-W48"}} {
		click(374, 25+50*float64(i))
		var d *Dialog
		for d == nil {
			select {
			case d = <-v.Events():
			case <-time.After(2 * time.Second):
				t.Fatal(c.kind, "did not open")
			}
		}
		if d.Picker == nil || d.Picker.Kind != c.kind {
			t.Fatal(d)
		}
		if i == 0 && (d.Picker.Value != "2026-12-25" || d.Picker.Min != "2026-12-01") {
			t.Fatal(d.Picker)
		}
		v.Answer(tab.Text, d.ID, true, c.value)
		for j := 0; ; j++ {
			s, err := pages.State(ctx, id)
			if err != nil || len(s.Tabs) != 1 {
				t.Fatal(err, s)
			}
			if s.Tabs[0].Title == "input:"+c.value {
				break
			}
			if j > 25 {
				t.Fatal(c.kind, s)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	wait := func(minY, maxY, minX float64) Caret {
		t.Helper()
		timeout := time.After(2 * time.Second)
		for {
			select {
			case c := <-v.Carets():
				if c.Y >= minY && c.Y < maxY && c.Height > 0 && c.X >= minX {
					return c
				}
			case <-timeout:
				t.Fatal("missing caret", minY)
			}
		}
	}
	click(175, 325)
	start := wait(300, 350, 0)
	if start.X < 150 || start.X > 195 || start.Y > 350 {
		t.Fatal(start)
	}
	action(UserAction{Name: "text", Text: "abcd"})
	// Focus and pointerup may each report the original position before
	// Chromium paints the inserted text.
	wait(300, 350, start.X+20)
	click(184, 382)
	multi := wait(350, 460, 0)
	if multi.X < 150 || multi.X > 205 || multi.Y < 366 {
		t.Fatal(multi)
	}
	click(220, 470)
	if c := wait(460, 510, 0); c.X < 200 || c.X > 231 {
		t.Fatal("rich text", c)
	}
	click(226, 540)
	frame := wait(510, 570, 0)
	if frame.X < 211 || frame.X > 245 || frame.Height < 20 {
		t.Fatal("frame", frame)
	}
	action(UserAction{Name: "mouseWheel", X: 60, Y: 360, DeltaY: 200})
	scrolled := wait(310, 355, 0)
	if diff := frame.Y - scrolled.Y; diff < 198 || diff > 202 {
		t.Fatal("scroll", frame, scrolled)
	}
}
