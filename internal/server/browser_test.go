package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/daidr/Ariadne/internal/browser"
	"github.com/daidr/Ariadne/internal/core"
)

func TestFrameDelta(t *testing.T) {
	prev := append([]byte{255, 216}, bytes.Repeat([]byte{1}, 6000)...)
	next := append(bytes.Clone(prev[:2300]), 8, 9, 10)
	next = append(next, prev[2600:]...)
	if !bytes.Equal(frameDelta(nil, prev), prev) || frameDelta(prev, prev) != nil {
		t.Fatal("bad initial or duplicate frame")
	}
	delta := frameDelta(prev, next)
	if len(delta) != 12 || delta[0] != 0 {
		t.Fatal(len(delta))
	}
	prefix, suffix := binary.BigEndian.Uint32(delta[1:]), binary.BigEndian.Uint32(delta[5:])
	rebuilt := append(bytes.Clone(prev[:prefix]), delta[9:]...)
	rebuilt = append(rebuilt, prev[len(prev)-int(suffix):]...)
	if !bytes.Equal(rebuilt, next) {
		t.Fatal("changed frame did not round-trip")
	}
	large := bytes.Repeat([]byte{2}, 8000)
	if !bytes.Equal(frameDelta(next, large), large) {
		t.Fatal("expected full replacement")
	}
}

func TestConversationBrowserSocket(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	project, err := repo.CreateProject(ctx, new("Browser"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "One"})
	if err != nil {
		t.Fatal(err)
	}
	pages := browser.New(ctx, t.TempDir(), nil)
	defer pages.Close(context.Background())
	api, err := New(Options{Repository: repo, Token: "secret", Browser: pages})
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	server := httptest.NewServer(api)
	defer server.Close()
	const token = "ariadne.auth.c2VjcmV0"
	conversationID := project.CoordinatorID
	dial := func(auth, origin string, expected int) *websocket.Conn {
		t.Helper()
		header := http.Header{}
		if origin != "" {
			header.Set("Origin", origin)
		}
		c, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/api/conversations/"+conversationID+"/browser", &websocket.DialOptions{Subprotocols: []string{"ariadne.browser", auth}, HTTPHeader: header})
		if resp == nil || resp.StatusCode != expected || (err == nil) != (expected == 101) {
			t.Fatalf("expected %d: %v %v", expected, resp, err)
		}
		return c
	}
	dial(token, "", 404)
	conversationID = thread.ID
	dial("ariadne.auth.invalid", "", 401)
	dial(token, "https://unrelated.invalid", 403)
	c := dial(token, "", 101)
	defer c.CloseNow()
	if c.Subprotocol() != "ariadne.browser" {
		t.Fatal(c.Subprotocol())
	}
	read := func() object {
		t.Helper()
		kind, data, err := c.Read(ctx)
		var m object
		if err != nil || kind != websocket.MessageText || json.Unmarshal(data, &m) != nil {
			t.Fatal(kind, string(data), err)
		}
		return m
	}
	if tabs, ok := read()["tabs"].([]any); !ok || len(tabs) != 0 {
		t.Fatal(tabs)
	}
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"name":"capture","tabId":"missing","request":42}`)); err != nil {
		t.Fatal(err)
	}
	if m := read(); m["error"] == nil || m["name"] != "capture" || m["tabId"] != "missing" || m["request"] != float64(42) {
		t.Fatal(m)
	}
	for _, cmd := range []string{`{"name":"evaluate","script":"alert(1)"}`, `{"name":"new","url":"file:///etc"}`, `{"name":"watch","tabId":"other"}`} {
		if err := c.Write(ctx, websocket.MessageText, []byte(cmd)); err != nil {
			t.Fatal(err)
		}
		if m := read(); m["error"] == nil {
			t.Fatal(m)
		}
	}
	if _, err := repo.SetProjectSettings(ctx, project.ID, object{"tools": []any{"browser"}}, []string{"browser"}); err != nil {
		t.Fatal(err)
	}
	dial(token, "", 404)
}
