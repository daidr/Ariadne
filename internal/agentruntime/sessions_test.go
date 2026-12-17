package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daidr/Ariadne/sdk"
)

type fakeDriver struct {
	ctx             DriverContext
	life            context.Context
	mu              sync.Mutex
	inputs          []Input
	efforts         []string
	outputs         []ToolOutput
	closed, discard bool
	startErr        error
	onPrompt        func(*fakeDriver, Input)
}

func (f *fakeDriver) Start(ctx context.Context) error { f.life = ctx; return f.startErr }
func (f *fakeDriver) Prompt(ctx context.Context, input Input, effort string) error {
	f.mu.Lock()
	f.inputs = append(f.inputs, input)
	f.efforts = append(f.efforts, effort)
	f.mu.Unlock()
	if f.onPrompt != nil {
		f.onPrompt(f, input)
	} else {
		f.ctx.Emit(Event{Type: "text", Text: "reply"})
		f.ctx.Emit(Event{Type: "done"})
	}
	return nil
}
func (f *fakeDriver) Close(ctx context.Context, discard bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	f.discard = discard
	return nil
}
func (f *fakeDriver) Checkpoint() (json.RawMessage, error) {
	return json.RawMessage(`{"threadId":"saved-thread"}`), nil
}

func newTestSessions(t *testing.T, kind Kind, options SessionOptions) *Sessions {
	t.Helper()
	if options.DataDir == "" {
		options.DataDir = t.TempDir()
	}
	if options.Quiet == 0 {
		options.Quiet = 5 * time.Millisecond
	}
	m, err := NewSessions(kind, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := m.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	return m
}
func parts(m *Sessions, request sdk.Request) []sdk.Part {
	return collectParts(m, context.Background(), request)
}
func collectParts(m *Sessions, ctx context.Context, request sdk.Request) []sdk.Part {
	result := []sdk.Part{}
	for part := range m.Stream(ctx, nil, request) {
		result = append(result, part)
	}
	return result
}
func lastPart(t *testing.T, items []sdk.Part, reason string) {
	t.Helper()
	if len(items) == 0 || items[len(items)-1].Reason != reason {
		t.Fatalf("wanted finish %s, got %#v", reason, items)
	}
}
func user(text string) sdk.Message      { return sdk.Message{Role: "user", Content: text} }
func assistant(text string) sdk.Message { return sdk.Message{Role: "assistant", Content: text} }

func TestSessionReuseAndHistoryChanges(t *testing.T) {
	var drivers []*fakeDriver
	m := newTestSessions(t, Kind{Name: "fake", MutableEffort: true, Fingerprint: NativeFingerprint, Create: func(ctx DriverContext) (Driver, error) {
		f := &fakeDriver{ctx: ctx}
		drivers = append(drivers, f)
		return f, nil
	}}, SessionOptions{})
	request := sdk.Request{Conversation: "conversation", Model: "default", Effort: "low", Messages: []sdk.Message{{Role: "system", Content: "initial"}, user("first")}}
	lastPart(t, parts(m, request), "stop")
	if drivers[0].life.Err() != nil {
		t.Fatal("process lifetime ended with its first stream")
	}
	request.Messages = append(request.Messages, assistant("reply"), user("second"))
	request.Effort = "high"
	lastPart(t, parts(m, request), "stop")
	if len(drivers) != 1 || drivers[0].inputs[1].Text != "second" || drivers[0].efforts[1] != "high" {
		t.Fatalf("session not reused: %#v", drivers)
	}
	request.Messages[0].Content = "changed"
	request.Messages = append(request.Messages, assistant("reply"), user("third"))
	lastPart(t, parts(m, request), "stop")
	if len(drivers) != 1 || !strings.HasPrefix(drivers[0].inputs[2].Text, UpdatedInstructions("changed")) {
		t.Fatal("changed instructions lost continuation")
	}
	request.Messages[1].Content = "edited first message"
	request.Messages = append(request.Messages, assistant("reply"), user("fourth"))
	lastPart(t, parts(m, request), "stop")
	if len(drivers) != 2 || !drivers[0].closed || !drivers[0].discard || !strings.Contains(drivers[1].inputs[0].Text, "edited first message") {
		t.Fatal("edited history did not create a fresh session")
	}
	if _, err := os.Stat(drivers[0].ctx.Directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("closed session directory remains: %v", err)
	}
}

func TestSessionToolContinuationAndArrivingMessage(t *testing.T) {
	var driver *fakeDriver
	output := make(chan ToolOutput, 1)
	m := newTestSessions(t, Kind{Name: "fake", Fingerprint: NativeFingerprint, Create: func(ctx DriverContext) (Driver, error) {
		driver = &fakeDriver{ctx: ctx, onPrompt: func(f *fakeDriver, _ Input) {
			go func() {
				result := f.ctx.Tools.Call(f.life, "read", map[string]any{"path": "中文"})
				output <- result
				f.ctx.Emit(Event{Type: "text", Text: "after tool"})
				f.ctx.Emit(Event{Type: "done"})
			}()
		}}
		return driver, nil
	}}, SessionOptions{})
	request := sdk.Request{Conversation: "tools", Messages: []sdk.Message{user("read")}, Tools: []sdk.Tool{{Name: "read"}}}
	first := parts(m, request)
	lastPart(t, first, "tool-calls")
	var call sdk.ToolCall
	for _, part := range first {
		if part.Type == "tool-call" {
			call = sdk.ToolCall{ID: part.ID, Name: part.Name, Arguments: part.Arguments}
		}
	}
	if call.ID == "" || driver.life.Err() != nil {
		t.Fatal("missing pending call or dead process")
	}
	request.Messages = append(request.Messages, sdk.Message{Role: "assistant", ToolCalls: []sdk.ToolCall{call}}, sdk.Message{Role: "tool", ToolCallID: call.ID, Content: "result", Images: []sdk.Image{{MIME: "image/png", Data: "old"}}}, sdk.Message{Role: "user", Content: "also this", Images: []sdk.Image{{MIME: "image/png", Data: "new"}}})
	lastPart(t, parts(m, request), "stop")
	result := <-output
	if !strings.Contains(result.Content, "<arrived_meanwhile>\nalso this\n</arrived_meanwhile>") || len(result.Images) != 2 || result.IsError {
		t.Fatalf("bad tool delivery: %#v", result)
	}
	if len(driver.inputs) != 1 || driver.ctx.System != PlaceNote {
		t.Fatal("tool result incorrectly started another turn or omitted workspace instructions")
	}
	if driver.ctx.Tools.Call == nil {
		t.Fatal("tools missing")
	}
}

func TestSessionCheckpointResumeAndFailedResume(t *testing.T) {
	home := t.TempDir()
	var drivers []*fakeDriver
	failResume := false
	kind := Kind{Name: "fake", Persistent: true, Fingerprint: NativeFingerprint, Create: func(ctx DriverContext) (Driver, error) {
		f := &fakeDriver{ctx: ctx}
		if failResume && len(ctx.Resume) > 0 {
			f.startErr = errors.New("missing remote thread")
		}
		drivers = append(drivers, f)
		return f, nil
	}}
	m := newTestSessions(t, kind, SessionOptions{DataDir: home})
	request := sdk.Request{Conversation: "saved", Messages: []sdk.Message{user("first")}}
	lastPart(t, parts(m, request), "stop")
	if err := m.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if drivers[0].discard {
		t.Fatal("successful idle session was discarded on shutdown")
	}
	m = newTestSessions(t, kind, SessionOptions{DataDir: home})
	request.Messages = append(request.Messages, assistant("reply"), user("second"))
	lastPart(t, parts(m, request), "stop")
	if len(drivers[1].ctx.Resume) == 0 || drivers[1].inputs[0].Text != "second" {
		t.Fatal("checkpoint not resumed with only new input")
	}
	if err := m.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	failResume = true
	m = newTestSessions(t, kind, SessionOptions{DataDir: home})
	request.Messages = append(request.Messages, assistant("reply"), user("third"))
	lastPart(t, parts(m, request), "stop")
	if len(drivers) != 4 || !drivers[2].closed || len(drivers[3].ctx.Resume) > 0 || !strings.Contains(drivers[3].inputs[0].Text, "<history>") {
		t.Fatal("failed resume did not retry with native history")
	}
}

func TestSessionCancellationAndEarlyConsumerRelease(t *testing.T) {
	var driver *fakeDriver
	started := make(chan struct{}, 1)
	m := newTestSessions(t, Kind{Name: "fake", Create: func(ctx DriverContext) (Driver, error) {
		driver = &fakeDriver{ctx: ctx, onPrompt: func(f *fakeDriver, _ Input) { started <- struct{}{}; f.ctx.Emit(Event{Type: "text", Text: "first"}) }}
		return driver, nil
	}}, SessionOptions{})
	request := sdk.Request{Conversation: "cancel", Messages: []sdk.Message{user("go")}}
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan []sdk.Part, 1)
	go func() { finished <- collectParts(m, ctx, request) }()
	<-started
	cancel()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("cancelled stream did not exit")
	}
	if m.Count() != 0 || !driver.closed || driver.life.Err() == nil {
		t.Fatal("cancelled session retained resources")
	}
	for range m.Stream(context.Background(), nil, request) {
		break
	}
	if m.Count() != 0 || !driver.closed {
		t.Fatal("early iterator termination retained session")
	}
	if entries, err := os.ReadDir(filepath.Join(m.options.DataDir, "sessions")); err != nil || len(entries) != 0 {
		t.Fatalf("session directories leaked: %v %v", entries, err)
	}
}

func TestSessionActiveConversationsNeverQueueAtIdleLimit(t *testing.T) {
	started := make(chan string, 20)
	var mu sync.Mutex
	drivers := []*fakeDriver{}
	m := newTestSessions(t, Kind{Name: "fake", Create: func(ctx DriverContext) (Driver, error) {
		f := &fakeDriver{ctx: ctx, onPrompt: func(f *fakeDriver, input Input) { started <- input.Text }}
		mu.Lock()
		drivers = append(drivers, f)
		mu.Unlock()
		return f, nil
	}}, SessionOptions{MaxIdle: 2})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var running sync.WaitGroup
	for i := range 20 {
		running.Add(1)
		go func() {
			defer running.Done()
			collectParts(m, ctx, sdk.Request{Conversation: strings.Repeat("c", i+1), Messages: []sdk.Message{user("start")}})
		}()
	}
	for range 20 {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("active conversation queued behind idle limit")
		}
	}
	if m.Count() != 20 {
		t.Fatalf("active sessions %d", m.Count())
	}
	// Duplicate requests fail promptly and leave the original conversation alive.
	duplicate := parts(m, sdk.Request{Conversation: "c", Messages: []sdk.Message{user("duplicate")}})
	lastPart(t, duplicate, "error")
	if m.Count() != 20 {
		t.Fatal("duplicate request removed another running session")
	}
	cancel()
	running.Wait()
	if m.Count() != 0 {
		t.Fatal("active sessions not released after cancellation")
	}
	mu.Lock()
	defer mu.Unlock()
	for _, f := range drivers {
		if !f.closed {
			t.Fatal("driver leaked")
		}
	}
}

func TestSessionIdleEvictionAndExpiry(t *testing.T) {
	var drivers []*fakeDriver
	m := newTestSessions(t, Kind{Name: "fake", Create: func(ctx DriverContext) (Driver, error) {
		f := &fakeDriver{ctx: ctx}
		drivers = append(drivers, f)
		return f, nil
	}}, SessionOptions{MaxIdle: 2, Idle: time.Millisecond})
	for _, key := range []string{"one", "two", "three"} {
		lastPart(t, parts(m, sdk.Request{Conversation: key, Messages: []sdk.Message{user(key)}}), "stop")
	}
	if m.Count() != 2 || !drivers[0].closed || drivers[0].discard {
		t.Fatal("idle LRU not suspended")
	}
	m.mu.Lock()
	for _, s := range m.pool {
		s.lastUsed = time.Now().Add(-time.Hour)
	}
	m.mu.Unlock()
	m.reap()
	if m.Count() != 0 || !drivers[1].closed || !drivers[2].closed {
		t.Fatal("idle expiry did not release sessions")
	}
}

func TestSessionQueueLimitsAndRelease(t *testing.T) {
	q := newEventQueue()
	for range 10000 {
		if !q.push(Event{Type: "alive"}) {
			t.Fatal("alive coalescing failed")
		}
	}
	if len(q.items) != 1 {
		t.Fatal("alive messages accumulated")
	}
	q.limit = 2
	q.push(Event{Type: "text", Text: "one"})
	q.push(Event{Type: "text", Text: "two"})
	if !errors.Is(q.err, errQueueLimit) || len(q.items) != 0 || q.bytes != 0 {
		t.Fatal("queue overflow retained events")
	}
	q = newEventQueue()
	q.maxSize = 128
	q.push(Event{Type: "text", Text: "a"})
	if !errors.Is(q.err, errQueueLimit) {
		t.Fatal("byte limit missing")
	}
	m := newTestSessions(t, Kind{Name: "fake", Create: func(ctx DriverContext) (Driver, error) {
		return &fakeDriver{ctx: ctx, onPrompt: func(f *fakeDriver, _ Input) {
			for range 600 {
				f.ctx.Emit(Event{Type: "text", Text: "x"})
			}
		}}, nil
	}}, SessionOptions{})
	result := parts(m, sdk.Request{Conversation: "overflow", Messages: []sdk.Message{user("start")}})
	lastPart(t, result, "error")
	if m.Count() != 0 {
		t.Fatal("overflow session retained")
	}
}

func TestSessionCachePresence(t *testing.T) {
	for _, cache := range []*int64{nil, new(int64)} {
		m := newTestSessions(t, Kind{Name: "fake", Create: func(ctx DriverContext) (Driver, error) {
			return &fakeDriver{ctx: ctx, onPrompt: func(f *fakeDriver, _ Input) {
				f.ctx.Emit(Event{Type: "usage", Usage: Usage{Input: 20, Cached: cache, CacheWrite: cache}})
				f.ctx.Emit(Event{Type: "done"})
			}}, nil
		}}, SessionOptions{})
		result := parts(m, sdk.Request{Conversation: "cache", Messages: []sdk.Message{user("start")}})
		found := false
		for _, part := range result {
			if part.Type == "usage" {
				found = true
				if (part.Cached == nil) != (cache == nil) || (part.CacheWrite == nil) != (cache == nil) {
					t.Fatalf("cache presence lost: %+v", part)
				}
			}
		}
		if !found {
			t.Fatal("missing usage")
		}
	}
}

func TestSessionCacheCoverage(t *testing.T) {
	for _, tt := range []struct {
		name    string
		next    Usage
		missing bool
	}{
		{"input without hits", Usage{Input: 5}, true},
		{"output only", Usage{Output: 5}, false},
		{"context only", Usage{ContextInput: new(int64(1500))}, false},
		{"zero input", Usage{InputReported: true}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestSessions(t, Kind{Name: "fake", Create: func(ctx DriverContext) (Driver, error) {
				return &fakeDriver{ctx: ctx, onPrompt: func(f *fakeDriver, _ Input) {
					f.ctx.Emit(Event{Type: "usage", Usage: Usage{Input: 10, Cached: new(int64)}})
					f.ctx.Emit(Event{Type: "usage", Usage: tt.next})
					f.ctx.Emit(Event{Type: "done"})
				}}, nil
			}}, SessionOptions{})
			result := parts(m, sdk.Request{Conversation: "cache-coverage", Messages: []sdk.Message{user("start")}})
			for _, part := range result {
				if part.Type == "usage" {
					if part.Cached == nil || *part.Cached != 0 || part.MissingCache != tt.missing {
						t.Fatalf("unexpected merged cache usage: %+v", part)
					}
					return
				}
			}
			t.Fatal("missing usage")
		})
	}
}

func TestBillingDeltasAndSettlements(t *testing.T) {
	input := Usage{Input: 100, Cached: new(int64(40))}
	output := Usage{Output: 20}
	var step Usage
	step.addDelta(input)
	step.addDelta(output)
	if step.PartialUsage || step.MissingCache || !step.InputReported || !step.OutputReported {
		t.Fatalf("a split update should be complete: %+v", step)
	}
	var pending Usage
	pending.AddSettlement(input)
	pending.AddSettlement(output)
	pending.AddSettlement(step)
	if !pending.PartialUsage || !pending.MissingCache || pending.Input != 200 || pending.Output != 40 || pending.Cached == nil || *pending.Cached != 80 {
		t.Fatalf("incomplete bills lost after aggregation: %+v", pending)
	}
	onlyMissingOutput := Usage{ContextInput: new(int64(1000))}
	onlyMissingOutput.AddSettlement(step)
	if onlyMissingOutput.PartialUsage || onlyMissingOutput.MissingCache {
		t.Fatalf("context-only update counted as an independent bill: %+v", onlyMissingOutput)
	}
	onlyMissingOutput.AddSettlement(input)
	if !onlyMissingOutput.PartialUsage || onlyMissingOutput.MissingCache {
		t.Fatalf("missing output invalidated known cache coverage: %+v", onlyMissingOutput)
	}
}

func TestSessionUsage(t *testing.T) {
	m := newTestSessions(t, Kind{Name: "fake", Create: func(ctx DriverContext) (Driver, error) {
		return &fakeDriver{ctx: ctx, onPrompt: func(f *fakeDriver, _ Input) {
			f.ctx.Emit(Event{Type: "usage", Usage: Usage{Input: 10, Output: 2, Cached: new(int64(7)), CostUSD: new(float64(.1))}})
			f.ctx.Emit(Event{Type: "usage", Usage: Usage{Input: 5, Output: 3, ContextInput: new(int64(15)), CostUSD: new(float64(.2))}})
			f.ctx.Emit(Event{Type: "done"})
		}}, nil
	}}, SessionOptions{})
	result := parts(m, sdk.Request{Conversation: "usage", Messages: []sdk.Message{user("start")}})
	lastPart(t, result, "stop")
	found := false
	for _, part := range result {
		if part.Type == "usage" {
			found = true
			if *part.Input != 15 || *part.Output != 5 || *part.Cached != 7 || !part.MissingCache || *part.ContextInput != 15 || *part.CostUSD < .299 {
				t.Fatalf("bad usage %#v", part)
			}
		}
	}
	if !found {
		t.Fatal("no usage part")
	}
}

func TestSessionFailedFactoryAndShutdown(t *testing.T) {
	m := newTestSessions(t, Kind{Name: "fake", Create: func(DriverContext) (Driver, error) { return nil, errors.New("failed factory") }}, SessionOptions{})
	result := parts(m, sdk.Request{Conversation: "bad", Messages: []sdk.Message{user("start")}})
	lastPart(t, result, "error")
	if m.Count() != 0 {
		t.Fatal("factory failure leaked session")
	}
	if err := m.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	result = parts(m, sdk.Request{Conversation: "bad", Messages: []sdk.Message{user("start")}})
	if !reflect.DeepEqual(result, []sdk.Part{failure(errors.New("agent provider is closed"), false, false)}) {
		t.Fatal(result)
	}
}

func TestSessionForgetAndPendingExpiry(t *testing.T) {
	for _, expire := range []bool{false, true} {
		t.Run(map[bool]string{false: "delete", true: "expiry"}[expire], func(t *testing.T) {
			resolved := make(chan ToolOutput, 1)
			m := newTestSessions(t, Kind{Name: "fake", Create: func(ctx DriverContext) (Driver, error) {
				return &fakeDriver{ctx: ctx, onPrompt: func(f *fakeDriver, _ Input) { go func() { resolved <- f.ctx.Tools.Call(f.life, "read", nil) }() }}, nil
			}}, SessionOptions{Idle: time.Minute})
			lastPart(t, parts(m, sdk.Request{Conversation: "pending", Messages: []sdk.Message{user("go")}}), "tool-calls")
			if expire {
				m.mu.Lock()
				m.pool["pending"].lastUsed = time.Now().Add(-time.Hour)
				m.mu.Unlock()
				m.reap()
			} else if err := m.Forget(context.Background(), "pending"); err != nil {
				t.Fatal(err)
			}
			select {
			case output := <-resolved:
				if !output.IsError {
					t.Fatal("deleted tool call succeeded")
				}
			case <-time.After(time.Second):
				t.Fatal("pending tool result was retained")
			}
			if m.Count() != 0 {
				t.Fatal("pending session retained")
			}
		})
	}
}

func TestSessionForgetActiveAndCloseActive(t *testing.T) {
	for _, shutdown := range []bool{false, true} {
		t.Run(map[bool]string{false: "forget", true: "close"}[shutdown], func(t *testing.T) {
			started := make(chan struct{})
			m := newTestSessions(t, Kind{Name: "fake", Create: func(ctx DriverContext) (Driver, error) {
				return &fakeDriver{ctx: ctx, onPrompt: func(*fakeDriver, Input) { close(started) }}, nil
			}}, SessionOptions{})
			finished := make(chan struct{})
			go func() {
				defer close(finished)
				parts(m, sdk.Request{Conversation: "active", Messages: []sdk.Message{user("go")}})
			}()
			<-started
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			var err error
			if shutdown {
				err = m.Close(ctx)
			} else {
				err = m.Forget(ctx, "active")
			}
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-finished:
			case <-ctx.Done():
				t.Fatal("active stream retained")
			}
			if m.Count() != 0 {
				t.Fatal("active session retained")
			}
		})
	}
}

type budgetedDrainingDriver struct {
	*fakeDriver
	budget          int
	statelessBudget int
	drained         *Usage
}

func (d *budgetedDrainingDriver) HistoryBudget(string) int { return d.budget }
func (d *budgetedDrainingDriver) StatelessHistoryBudget(system string) int {
	if d.statelessBudget > 0 {
		return max(MinHistoryReplayBytes, d.statelessBudget-len(system))
	}
	return DefaultStatelessReplayBytes
}
func (d *budgetedDrainingDriver) DrainUsage() *Usage {
	u := d.drained
	d.drained = nil
	return u
}

func TestStatelessToolFreeRequestUsesExpandedReplayBudget(t *testing.T) {
	var seen Input
	m := newTestSessions(t, Kind{Name: "fake", Create: func(ctx DriverContext) (Driver, error) {
		fd := &fakeDriver{ctx: ctx, onPrompt: func(f *fakeDriver, input Input) {
			seen = input
			f.ctx.Emit(Event{Type: "text", Text: "summary"})
			f.ctx.Emit(Event{Type: "done"})
		}}
		// Tight stateful budget (4 KiB) would drop an 80 KiB payload if applied
		// to a stateless tool-free request like compaction summarisation.
		return &budgetedDrainingDriver{fakeDriver: fd, budget: 4 * 1024}, nil
	}}, SessionOptions{})

	largeConversation := "SUMMARY_START " + strings.Repeat("x", 80*1024) + " SUMMARY_END"
	req := sdk.Request{
		Messages: []sdk.Message{
			{Role: "system", Content: "Summarise this conversation."},
			{Role: "user", Content: largeConversation},
		},
	}
	lastPart(t, parts(m, req), "stop")
	if !strings.Contains(seen.Text, "SUMMARY_START") || !strings.Contains(seen.Text, "SUMMARY_END") {
		t.Fatalf("stateless summary payload was truncated (len=%d)", len(seen.Text))
	}
	if strings.Contains(seen.Text, historyOmittedNote) {
		t.Fatalf("unexpected omission note in stateless summary payload")
	}
}

func TestStatelessToolFreeRequestRespectsStatelessHistoryBudgeter(t *testing.T) {
	var seen Input
	m := newTestSessions(t, Kind{Name: "fake", Create: func(ctx DriverContext) (Driver, error) {
		fd := &fakeDriver{ctx: ctx, onPrompt: func(f *fakeDriver, input Input) {
			seen = input
			f.ctx.Emit(Event{Type: "text", Text: "summary"})
			f.ctx.Emit(Event{Type: "done"})
		}}
		return &budgetedDrainingDriver{
			fakeDriver:      fd,
			budget:          4 * 1024,
			statelessBudget: 32 * 1024,
		}, nil
	}}, SessionOptions{})

	system := "Summarise this conversation." + strings.Repeat("s", 2048)
	messages := []sdk.Message{
		{Role: "system", Content: system},
		{Role: "user", Content: "<history_summarised>Earlier turns summarised.</history_summarised>"},
		{Role: "assistant", Content: "<your_notes>PINNED_SUMMARY_NOTES</your_notes>"},
	}
	for i := 1; i <= 25; i++ {
		callID := fmt.Sprintf("call_%02d", i)
		messages = append(messages,
			sdk.Message{Role: "assistant", ToolCalls: []sdk.ToolCall{{ID: callID, Name: "read_file", Arguments: `{"path":"a.go"}`}}},
			sdk.Message{Role: "tool", ToolCallID: callID, Content: fmt.Sprintf("TOOL_%02d %s", i, strings.Repeat("x", 4000))},
		)
	}
	messages = append(messages, sdk.Message{Role: "user", Content: "FINAL_SUMMARY_INSTRUCTION"})

	lastPart(t, parts(m, sdk.Request{Messages: messages}), "stop")
	wantBudget := 32*1024 - len(system)
	if len(seen.Text) > wantBudget {
		t.Fatalf("stateless summary payload exceeded driver stateless budget: %d > %d", len(seen.Text), wantBudget)
	}
	if !strings.Contains(seen.Text, "PINNED_SUMMARY_NOTES") {
		t.Fatal("pinned summary notes were dropped")
	}
	if !strings.Contains(seen.Text, "TOOL_25") || !strings.Contains(seen.Text, "FINAL_SUMMARY_INSTRUCTION") {
		t.Fatal("recent tool output or final summarisation instruction was dropped")
	}
	if strings.Contains(seen.Text, "TOOL_01") {
		t.Fatal("oldest middle tool output should have been trimmed to stay within stateless budget")
	}
}

func TestPendingUsageDrainedOnSessionRebuildDoesNotPolluteContextInput(t *testing.T) {
	created := 0
	m := newTestSessions(t, Kind{Name: "fake", Create: func(ctx DriverContext) (Driver, error) {
		created++
		id := created
		fd := &fakeDriver{ctx: ctx, onPrompt: func(f *fakeDriver, _ Input) {
			switch id {
			case 1:
				// Hold turn open with a pending tool call (like ACP session/prompt).
				go func() { _ = f.ctx.Tools.Call(f.life, "read_file", nil) }()
			case 2:
				// Next step after rebuild is a mid-turn tool call without its own
				// ContextInput yet; drained billing totals must not become ContextInput.
				go func() { _ = f.ctx.Tools.Call(f.life, "read_file", nil) }()
			case 3:
				// Third session reports its own ContextInput and billing totals.
				f.ctx.Emit(Event{Type: "usage", Usage: Usage{Input: 10000, Output: 50, Cached: new(int64(350)), ContextInput: new(int64(18000))}})
				f.ctx.Emit(Event{Type: "done"})
			case 4:
				f.ctx.Emit(Event{Type: "usage", Usage: Usage{Input: 100, Output: 5, Cached: new(int64(40))}})
				f.ctx.Emit(Event{Type: "done"})
			}
		}}
		var drained *Usage
		if id == 1 {
			drained = &Usage{Input: 120000, Output: 300, Cached: new(int64(90000))}
		} else if id == 2 {
			drained = &Usage{Input: 50000, Output: 120, Reasoning: new(int64(15))}
		} else if id == 3 {
			drained = &Usage{Output: 20}
		}
		return &budgetedDrainingDriver{fakeDriver: fd, budget: DefaultHistoryReplayBytes, drained: drained}, nil
	}}, SessionOptions{})

	// Step 1: start session 1 and leave it awaiting tool result.
	lastPart(t, parts(m, sdk.Request{
		Conversation: "conv-drain",
		Messages:     []sdk.Message{user("initial prompt")},
	}), "tool-calls")

	// Step 2: rewritten history (simulating compaction) forces rebuild -> drains session 1.
	step2 := parts(m, sdk.Request{
		Conversation: "conv-drain",
		Messages:     []sdk.Message{user("<history_summarised>compacted</history_summarised>")},
	})
	lastPart(t, step2, "tool-calls")
	var u2 *sdk.Part
	for i := range step2 {
		if step2[i].Type == "usage" {
			u2 = &step2[i]
		}
	}
	if u2 == nil {
		t.Fatal("expected drained usage part on step 2")
	}
	if *u2.Input != 120000 || *u2.Output != 300 || u2.Cached == nil || *u2.Cached != 90000 {
		t.Fatalf("unexpected step 2 billing totals: %#v", u2)
	}
	if u2.ContextInput == nil || *u2.ContextInput != 0 {
		t.Fatalf("expected explicit 0 ContextInput to prevent context pollution, got %#v", u2.ContextInput)
	}

	// Step 3: rebuild again -> drains session 2 and merges with session 3's own ContextInput.
	step3 := parts(m, sdk.Request{
		Conversation: "conv-drain",
		Messages:     []sdk.Message{user("<history_summarised>compacted again</history_summarised>")},
	})
	lastPart(t, step3, "stop")
	var u3 *sdk.Part
	for i := range step3 {
		if step3[i].Type == "usage" {
			u3 = &step3[i]
		}
	}
	if u3 == nil {
		t.Fatal("expected merged usage part on step 3")
	}
	if u3.PartialUsage || *u3.Input != 60000 || *u3.Output != 170 || !u3.MissingCache || u3.Cached == nil || *u3.Cached != 350 || u3.Reasoning == nil || *u3.Reasoning != 15 {
		t.Fatalf("unexpected step 3 billing totals: %#v", u3)
	}
	if u3.ContextInput == nil || *u3.ContextInput != 18000 {
		t.Fatalf("expected step 3 ContextInput to stay 18000, got %#v", u3.ContextInput)
	}
	// The old bill has no input. The new session's input and cache counters
	// must not make the combined total look fully measured.
	step4 := parts(m, sdk.Request{Conversation: "conv-drain", Messages: []sdk.Message{user("new session")}})
	lastPart(t, step4, "stop")
	for _, u := range step4 {
		if u.Type != "usage" {
			continue
		}
		if u.Input == nil || *u.Input != 100 || u.Output == nil || *u.Output != 25 || u.Cached == nil || *u.Cached != 40 || !u.MissingCache || !u.PartialUsage ||
			u.ContextInput == nil || *u.ContextInput != 100 || u.StepOutput == nil || *u.StepOutput != 5 {
			t.Fatalf("incomplete independent settlement lost: %+v", u)
		}
		return
	}
	t.Fatal("no merged usage on step 4")
}

func TestSessionForgetActiveDoesNotLeakDrainedUsage(t *testing.T) {
	started := make(chan struct{})
	created := 0
	m := newTestSessions(t, Kind{Name: "fake", Create: func(ctx DriverContext) (Driver, error) {
		created++
		id := created
		fd := &fakeDriver{ctx: ctx, onPrompt: func(f *fakeDriver, _ Input) {
			if id == 1 {
				close(started)
				return
			}
			f.ctx.Emit(Event{Type: "text", Text: "fresh reply"})
			f.ctx.Emit(Event{Type: "done"})
		}}
		var drained *Usage
		if id == 1 {
			drained = &Usage{Input: 99000, Output: 250}
		}
		return &budgetedDrainingDriver{fakeDriver: fd, budget: DefaultHistoryReplayBytes, drained: drained}, nil
	}}, SessionOptions{})

	finished := make(chan struct{})
	go func() {
		defer close(finished)
		parts(m, sdk.Request{Conversation: "conv-forget-active", Messages: []sdk.Message{user("start")}})
	}()
	<-started

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := m.Forget(ctx, "conv-forget-active"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-finished:
	case <-ctx.Done():
		t.Fatal("active stream did not finish after Forget")
	}

	m.mu.Lock()
	leaked, exists := m.pendingUsage["conv-forget-active"]
	m.mu.Unlock()
	if exists {
		t.Fatalf("forgotten active session leaked drained usage into pendingUsage: %+v", leaked)
	}

	// Reusing the same conversation key must not receive any usage from the
	// explicitly forgotten session.
	next := parts(m, sdk.Request{Conversation: "conv-forget-active", Messages: []sdk.Message{user("new start")}})
	lastPart(t, next, "stop")
	for _, part := range next {
		if part.Type == "usage" {
			t.Fatalf("unexpected leaked usage part after Forget: %#v", part)
		}
	}
}

func TestDisableQuietAndDefaultQuietWindow(t *testing.T) {
	t.Run("default quiet window is 25ms", func(t *testing.T) {
		m, err := NewSessions(Kind{Name: "fake", Create: func(ctx DriverContext) (Driver, error) {
			return &fakeDriver{ctx: ctx}, nil
		}}, SessionOptions{DataDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = m.Close(context.Background()) })
		if m.options.Quiet != 25*time.Millisecond {
			t.Fatalf("default Quiet = %v, want 25ms", m.options.Quiet)
		}
	})

	t.Run("DisableQuiet flushes tool call immediately without waiting", func(t *testing.T) {
		m, err := NewSessions(Kind{Name: "fake", Create: func(ctx DriverContext) (Driver, error) {
			return &fakeDriver{ctx: ctx, onPrompt: func(f *fakeDriver, _ Input) {
				go func() {
					_ = f.ctx.Tools.Call(f.life, "read_file", map[string]any{"path": "a.go"})
				}()
			}}, nil
		}}, SessionOptions{DataDir: t.TempDir(), Quiet: 500 * time.Millisecond, DisableQuiet: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = m.Close(context.Background()) })
		started := time.Now()
		got := parts(m, sdk.Request{Conversation: "no-quiet", Messages: []sdk.Message{user("go")}})
		elapsed := time.Since(started)
		lastPart(t, got, "tool-calls")
		if elapsed > 200*time.Millisecond {
			t.Fatalf("DisableQuiet waited %v (expected immediate flush, well under 500ms Quiet)", elapsed)
		}
	})
}

type preparingFakeDriver struct {
	*fakeDriver
	onPrepare func()
}

func (d *preparingFakeDriver) PrepareStep() {
	if d.onPrepare != nil {
		d.onPrepare()
	}
}

func TestSessionTimingPreDeliveryAndPendingUsageIsolation(t *testing.T) {
	t.Run("markPreDeliveryEvents isolates queued late usage and output-start across steps", func(t *testing.T) {
		var clock atomic.Int64
		clock.Store(1000)
		now := func() time.Time { return time.UnixMilli(clock.Load()) }
		toolReturned := make(chan struct{})
		m := newTestSessions(t, Kind{Name: "fake", Create: func(ctx DriverContext) (Driver, error) {
			return &fakeDriver{ctx: ctx, onPrompt: func(f *fakeDriver, _ Input) {
				go func() {
					clock.Store(1400)
					_ = f.ctx.Tools.Call(f.life, "lookup", map[string]any{"q": "1"})
					close(toolReturned)
					// Step 2 produces its own output and usage after tool return.
					clock.Store(2300)
					f.ctx.Emit(Event{Type: "output-start", StartedAt: 2300})
					clock.Store(2800)
					f.ctx.Emit(Event{Type: "text", Text: "step 2 reply"})
					f.ctx.Emit(Event{Type: "usage", Usage: Usage{Input: 300, Output: 50}})
					f.ctx.Emit(Event{Type: "done"})
				}()
			}}, nil
		}}, SessionOptions{Now: now, Quiet: 40 * time.Millisecond})

		// Step 1 ends on tool call; FinishedAt must record lastOutputAt (1400) before Quiet wait.
		req1 := sdk.Request{
			Conversation: "conv-pre-delivery",
			Tools:        []sdk.Tool{{Name: "lookup"}},
			Messages:     []sdk.Message{user("go")},
		}
		got1 := parts(m, req1)
		lastPart(t, got1, "tool-calls")
		fin1 := got1[len(got1)-1]
		var callID string
		var reqStart1 int64
		for _, p := range got1 {
			if p.Type == "request-start" {
				reqStart1 = p.StartedAt
			}
			if p.Type == "tool-call" {
				callID = p.ID
			}
		}
		if reqStart1 != 1000 || fin1.FinishedAt != 1400 || callID == "" {
			t.Fatalf("step 1 timing mismatch: reqStart=%d fin=%+v callID=%q", reqStart1, fin1, callID)
		}

		// Simulate late Step 1 usage, stale output-start, and stale reasoning arriving in the queue while tool runs.
		m.mu.Lock()
		s := m.pool["conv-pre-delivery"]
		m.mu.Unlock()
		s.queue.push(Event{Type: "output-start", StartedAt: 1450})
		s.queue.push(Event{Type: "reasoning", Text: "step 1 thought", StartedAt: 1300})
		s.queue.push(Event{Type: "usage", Usage: Usage{Input: 200, Output: 180}})

		// Step 2 delivers tool result at t=2000.
		clock.Store(2000)
		req2 := sdk.Request{
			Conversation: "conv-pre-delivery",
			Tools:        []sdk.Tool{{Name: "lookup"}},
			Messages: []sdk.Message{
				user("go"),
				{Role: "assistant", ToolCalls: []sdk.ToolCall{{ID: callID, Name: "lookup", Arguments: `{"q":"1"}`}}},
				{Role: "tool", ToolCallID: callID, Content: "ok"},
			},
		}
		got2 := parts(m, req2)
		<-toolReturned
		lastPart(t, got2, "stop")
		var usage2 *sdk.Part
		var firstOutStart int64
		var reasoningStart int64
		for i := range got2 {
			if got2[i].Type == "output-start" && firstOutStart == 0 {
				firstOutStart = got2[i].StartedAt
			}
			if got2[i].Type == "reasoning" {
				reasoningStart = got2[i].StartedAt
			}
			if got2[i].Type == "usage" {
				usage2 = &got2[i]
			}
		}
		if firstOutStart != 2300 {
			t.Fatalf("queued pre-delivery output-start leaked into step 2: firstOutStart=%d, want 2300", firstOutStart)
		}
		if reasoningStart <= 0 || reasoningStart >= 2000 {
			t.Fatalf("queued pre-delivery reasoning must keep StartedAt < stepStartedAt (2000), got %d", reasoningStart)
		}
		if usage2 == nil || *usage2.Output != 230 || usage2.StepOutput == nil || *usage2.StepOutput != 50 {
			t.Fatalf("step 2 usage = %+v, want Output=230 (180+50 billing) and StepOutput=50 (step 2 only)", usage2)
		}
	})

	t.Run("eventQueue coalesces consecutive output-start events without overflowing", func(t *testing.T) {
		q := newEventQueue()
		for i := 0; i < 1000; i++ {
			if !q.push(Event{Type: "output-start", StartedAt: int64(1500 + i)}) {
				t.Fatalf("push %d unexpectedly overflowed queue", i)
			}
		}
		ev, empty, err := q.tryNext(t.Context())
		if err != nil || empty || ev.Type != "output-start" || ev.StartedAt != 1500 {
			t.Fatalf("unexpected coalesced event: ev=%+v empty=%v err=%v", ev, empty, err)
		}
		if _, empty, err := q.tryNext(t.Context()); err != nil || !empty {
			t.Fatalf("expected empty queue after coalesced output-start, empty=%v err=%v", empty, err)
		}
	})

	t.Run("StepPreparer runs synchronously before pre-delivery queue fencing and tool resolution", func(t *testing.T) {
		var order []string
		var mu sync.Mutex
		record := func(step string) {
			mu.Lock()
			order = append(order, step)
			mu.Unlock()
		}
		toolReturned := make(chan struct{})
		m := newTestSessions(t, Kind{Name: "fake", Create: func(ctx DriverContext) (Driver, error) {
			fd := &fakeDriver{ctx: ctx, onPrompt: func(f *fakeDriver, _ Input) {
				go func() {
					_ = f.ctx.Tools.Call(f.life, "lookup", map[string]any{"q": "1"})
					record("tool-returned")
					close(toolReturned)
					f.ctx.Emit(Event{Type: "text", Text: "ok"})
					f.ctx.Emit(Event{Type: "done"})
				}()
			}}
			return &preparingFakeDriver{
				fakeDriver: fd,
				onPrepare: func() {
					record("prepare")
					// Emit an event during PrepareStep; markPreDeliveryEvents must still catch it right after.
					ctx.Emit(Event{Type: "output-start", StartedAt: 1111})
				},
			}, nil
		}}, SessionOptions{Quiet: 20 * time.Millisecond})

		got1 := parts(m, sdk.Request{Conversation: "conv-prep", Tools: []sdk.Tool{{Name: "lookup"}}, Messages: []sdk.Message{user("go")}})
		lastPart(t, got1, "tool-calls")
		var callID string
		for _, p := range got1 {
			if p.Type == "tool-call" {
				callID = p.ID
			}
		}
		got2 := parts(m, sdk.Request{
			Conversation: "conv-prep",
			Tools:        []sdk.Tool{{Name: "lookup"}},
			Messages: []sdk.Message{
				user("go"),
				{Role: "assistant", ToolCalls: []sdk.ToolCall{{ID: callID, Name: "lookup", Arguments: `{"q":"1"}`}}},
				{Role: "tool", ToolCallID: callID, Content: "ok"},
			},
		})
		<-toolReturned
		lastPart(t, got2, "stop")
		mu.Lock()
		gotOrder := append([]string{}, order...)
		mu.Unlock()
		if len(gotOrder) != 2 || gotOrder[0] != "prepare" || gotOrder[1] != "tool-returned" {
			t.Fatalf("PrepareStep must run synchronously before tool resolution, got order %v", gotOrder)
		}
		for _, p := range got2 {
			if p.Type == "output-start" && p.StartedAt == 1111 {
				t.Fatalf("event emitted before/during PrepareStep was not fenced by markPreDeliveryEvents: %+v", got2)
			}
		}
	})

	t.Run("pendingUsage from closed session preserves billing Output without inflating StepOutput", func(t *testing.T) {
		created := 0
		m := newTestSessions(t, Kind{Name: "fake", Create: func(ctx DriverContext) (Driver, error) {
			created++
			id := created
			fd := &fakeDriver{ctx: ctx, onPrompt: func(f *fakeDriver, _ Input) {
				if id == 1 {
					go func() { _ = f.ctx.Tools.Call(f.life, "lookup", map[string]any{}) }()
					return
				}
				f.ctx.Emit(Event{Type: "text", Text: "rebuilt reply"})
				f.ctx.Emit(Event{Type: "usage", Usage: Usage{Input: 400, Output: 60}})
				f.ctx.Emit(Event{Type: "done"})
			}}
			var drained *Usage
			if id == 1 {
				drained = &Usage{Input: 5000, Output: 320}
			}
			return &budgetedDrainingDriver{fakeDriver: fd, budget: DefaultHistoryReplayBytes, drained: drained}, nil
		}}, SessionOptions{})

		got1 := parts(m, sdk.Request{Conversation: "conv-pending-stepout", Tools: []sdk.Tool{{Name: "lookup"}}, Messages: []sdk.Message{user("turn 1")}})
		lastPart(t, got1, "tool-calls")

		// Rewritten history (e.g. post-compaction) closes session 1 (draining 320 Output into pendingUsage)
		// and opens session 2 (which generates 60 Output).
		got2 := parts(m, sdk.Request{Conversation: "conv-pending-stepout", Tools: []sdk.Tool{{Name: "lookup"}}, Messages: []sdk.Message{user("compacted summary")}})
		lastPart(t, got2, "stop")
		var usage2 *sdk.Part
		for i := range got2 {
			if got2[i].Type == "usage" {
				usage2 = &got2[i]
			}
		}
		if usage2 == nil || *usage2.Output != 380 || usage2.StepOutput == nil || *usage2.StepOutput != 60 {
			t.Fatalf("rebuilt step usage = %+v, want Output=380 and StepOutput=60", usage2)
		}
	})
}
