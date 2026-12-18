package agentruntime

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/daidr/Ariadne/sdk"
)

func TestNativePrefixWithDeferredImages(t *testing.T) {
	home := t.TempDir()
	var starts, loaded []int
	failResume := false
	kind := Kind{Name: "native", Persistent: true, Fingerprint: NativeFingerprint, Create: func(dc DriverContext) (Driver, error) {
		starts = append(starts, len(dc.Resume))
		driver := &fakeDriver{ctx: dc}
		if failResume && len(dc.Resume) > 0 {
			driver.startErr = errors.New("missing native session")
		}
		return driver, nil
	}}
	sessions := newTestSessions(t, kind, SessionOptions{DataDir: home})
	req := sdk.Request{Conversation: "native", Messages: []sdk.Message{{Role: "system", Content: "rules"}, user("image")}}
	req.Native = &sdk.NativeInput{ImageKeys: [][]string{nil, {"file:digest"}}}
	req.Native.LoadImages = func(_ context.Context, from int) []sdk.Message {
		loaded = append(loaded, from)
		return slices.Clone(req.Messages[from:])
	}
	appendTurn := func() {
		req.Messages = append(req.Messages, assistant("reply"), user("next"))
		req.Native.ImageKeys = append(req.Native.ImageKeys, nil, nil)
	}
	requireReplay := func() {
		t.Helper()
		before := len(loaded)
		got := parts(sessions, req)
		if len(got) != 1 || got[0].Type != "replay-required" || len(loaded) != before {
			t.Fatalf("expected preflight without loading images, got %+v, loaded %v", got, loaded)
		}
	}
	req.Native.RequireResume = true
	requireReplay()
	if len(starts) != 0 {
		t.Fatal("cold preflight launched an agent")
	}
	req.Native.RequireResume = false
	lastPart(t, parts(sessions, req), "stop")
	req.Native.RequireResume = true
	appendTurn()
	lastPart(t, parts(sessions, req), "stop")
	if err := sessions.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	sessions = newTestSessions(t, kind, SessionOptions{DataDir: home})
	appendTurn()
	lastPart(t, parts(sessions, req), "stop")
	if !slices.Equal(loaded, []int{1, 3, 5}) || len(starts) != 2 || starts[1] == 0 {
		t.Fatalf("loaded %v starts %v", loaded, starts)
	}
	if err := sessions.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	failResume = true
	sessions = newTestSessions(t, kind, SessionOptions{DataDir: home})
	appendTurn()
	requireReplay()
	if len(starts) != 3 || starts[2] == 0 {
		t.Fatalf("failed resume should wait before cold replay %v", starts)
	}
	req.Native.RequireResume = false
	lastPart(t, parts(sessions, req), "stop")
	if loaded[len(loaded)-1] != 1 {
		t.Fatal("cold seed omitted history")
	}
	appendTurn()
	req.Native.RequireResume = true
	req.Native.ImageKeys[1] = []string{"file:changed"}
	requireReplay()
	req.Native.RequireResume = false
	lastPart(t, parts(sessions, req), "stop")
	appendTurn()
	req.Native.RequireResume = true
	req.Native.ImageKeys[1] = nil
	requireReplay()
}

func TestNativeResponseBoundaryAndOrder(t *testing.T) {
	m := newTestSessions(t, Kind{Name: "native", Create: func(dc DriverContext) (Driver, error) {
		return &fakeDriver{ctx: dc, onPrompt: func(f *fakeDriver, _ Input) {
			for _, id := range []string{"a", "write", "b"} {
				dc.Emit(Event{Type: "call-announced", RemoteID: id})
			}
			dc.Emit(Event{Type: "call", Name: "read", ID: "2", RemoteID: "b", StartedAt: 202})
			dc.Emit(Event{Type: "call", Name: "write", ID: "1", RemoteID: "write", StartedAt: 201})
			dc.Emit(Event{Type: "response-complete"})
			go func() {
				// Final RPC arrives after completion and outside the fallback window.
				select {
				case <-f.life.Done():
					return
				case <-time.After(30 * time.Millisecond):
				}
				dc.Emit(Event{Type: "call", Name: "read", ID: "0", RemoteID: "a", StartedAt: 200})
			}()
		}}, nil
	}}, SessionOptions{Quiet: time.Millisecond})
	result := parts(m, sdk.Request{Conversation: "native", Messages: []sdk.Message{user("start")}})
	lastPart(t, result, "tool-calls")
	var ids []string
	for _, part := range result {
		if part.Type == "tool-call" {
			if part.StartedAt != 200+int64(len(ids)) {
				t.Errorf("timestamp detached from call %+v", part)
			}
			ids = append(ids, part.ID)
		}
	}
	if !slices.Equal(ids, []string{"0", "1", "2"}) {
		t.Fatalf("wrong tool order %v", ids)
	}
}
