package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
)

func TestDialogViewOwnershipAndDisconnect(t *testing.T) {
	s := new(session)
	pages := &Pages{pages: map[string]*session{"one": s, "two": {}}}
	view := pages.WatchDialogs("one", "tab")
	other := pages.WatchDialogs("two", "tab")
	defer other.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	answer := make(chan dialogAnswer, 1)
	ask := func() {
		answer <- s.dialogs.ask(ctx, "tab", page.EventJavascriptDialogOpening{URL: "https://user:pw@example.test:8443/private?q=1", Type: "prompt", DefaultPrompt: "default"}, false)
	}
	next := func(v *DialogView) *Dialog {
		t.Helper()
		select {
		case d := <-v.Events():
			return d
		case <-ctx.Done():
			t.Fatal("missing dialog")
			return nil
		}
	}
	go ask()
	first := next(view)
	if first.Origin != "https://example.test:8443" || first.Default != "default" {
		t.Fatal(first)
	}
	second := pages.WatchDialogs("one", "tab")
	if next(second) != first {
		t.Fatal("pending prompt lost")
	}
	other.Answer("tab", first.ID, true, "wrong conversation")
	view.Answer("other", first.ID, true, "wrong tab")
	view.Answer("tab", first.ID+1, true, "stale")
	second.Answer("tab", first.ID, true, "")
	view.Answer("tab", first.ID, true, "late")
	if next(view) != nil {
		t.Fatal("other viewer still sees the prompt")
	}
	view.Close()
	if a := <-answer; !a.Accept || a.PromptText == nil || *a.PromptText != "" {
		t.Fatal(a)
	}
	if next(second) != nil {
		t.Fatal("dialog not cleared")
	}
	go ask()
	if next(second).ID == first.ID {
		t.Fatal("reused dialog ID")
	}
	second.Answer("tab", first.ID, true, "stale")
	second.Close()
	if a := <-answer; a.Accept || a.PromptText != nil || ctx.Err() != nil {
		t.Fatal("last viewer should dismiss", a, ctx.Err())
	}
}

func TestLiveDialogsAndPicker(t *testing.T) {
	if testing.Short() || installed() == "" {
		t.Skip("requires local Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><style>button,select{display:block;width:180px;height:40px}</style>
 <button onclick="alert('hello');document.title=JSON.stringify([confirm('continue?'),prompt('your text','initial'),prompt('cancel me')])">ask</button>
 <select onchange="document.title=this.value"><option>first</option><option disabled>second</option><option>third</option></select>`)
	}))
	defer site.Close()
	pages := New(ctx, t.TempDir(), nil)
	defer pages.Close(context.Background())
	const id = "project/dialogs"
	tab, err := pages.User(ctx, id, UserAction{Name: "new", URL: site.URL})
	if err != nil {
		t.Fatal(err)
	}
	v := pages.WatchDialogs(id, tab.Text)
	defer v.Close()
	click := func(y float64) error {
		for _, name := range []string{"mousePressed", "mouseReleased"} {
			_, err := pages.User(ctx, id, UserAction{Name: name, TabID: tab.Text, Button: "left", Clicks: 1, X: 40, Y: y})
			if err != nil {
				return err
			}
		}
		return nil
	}
	done := make(chan error, 1)
	go func() { done <- click(20) }()
	for _, expected := range []struct {
		kind, msg string
		accept    bool
	}{{"alert", "hello", true}, {"confirm", "continue?", false}, {"prompt", "your text", true}, {"prompt", "cancel me", false}} {
		var d *Dialog
		for d == nil {
			select {
			case d = <-v.Events():
			case <-ctx.Done():
				t.Fatal("missing", expected)
			}
		}
		if d.Type != expected.kind || d.Message != expected.msg || d.Origin != site.URL {
			t.Fatal(d)
		}
		v.Answer(tab.Text, d.ID, expected.accept, "")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	checkTitle := func(want string) {
		t.Helper()
		for range 30 {
			s, err := pages.State(ctx, id)
			if err != nil || len(s.Tabs) != 1 {
				t.Fatal(s, err)
			}
			if s.Tabs[0].Title == want {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		s, _ := pages.State(ctx, id)
		t.Fatalf("expected title %q, got %+v", want, s)
	}
	checkTitle(`[false,"",null]`)
	if err := click(60); err != nil {
		t.Fatal(err)
	}
	// The in-page picker puts keyboard focus on an option. ArrowDown must
	// skip the disabled entry, and normal selection must fire change.
	for _, k := range []struct {
		key  string
		code int64
	}{{"ArrowDown", 40}, {"Enter", 13}} {
		for _, name := range []string{"keyDown", "keyUp"} {
			if _, err := pages.User(ctx, id, UserAction{Name: name, TabID: tab.Text, Key: k.key, Code: k.key, KeyCode: k.code}); err != nil {
				t.Fatal(err)
			}
		}
	}
	checkTitle("third")
}
