package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"iter"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daidr/Ariadne/internal/agentruntime"
	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/files"
	"github.com/daidr/Ariadne/internal/providers/codex"
	"github.com/daidr/Ariadne/internal/trace"
	"github.com/daidr/Ariadne/sdk"
)

// Run with ARIADNE_TEST_CODEX=1 and a real Codex CLI. Only the Responses
// endpoint is mocked. No personal Codex configuration or login is needed.
func TestCodexParallelLoopback(t *testing.T) {
	if os.Getenv("ARIADNE_TEST_CODEX") != "1" {
		t.Skip("set ARIADNE_TEST_CODEX=1 to exercise the installed app-server")
	}
	t.Run("start", func(t *testing.T) { checkParallelLoopback(t, false, 0) })
	t.Run("resume", func(t *testing.T) { checkParallelLoopback(t, true, 0) })
	t.Run("replay", func(t *testing.T) { checkParallelLoopback(t, false, 279) })
}

func checkParallelLoopback(t *testing.T, resume bool, history int) {
	var requests, active, peak, finished atomic.Int32
	if resume {
		requests.Store(-1)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Parallel bool `json:"parallel_tool_calls"`
			Tools    []struct{ Name string }
			Input    []struct {
				Type   string
				CallID string `json:"call_id"`
				Output json.RawMessage
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			http.Error(w, "bad request", 400)
			return
		}
		n := requests.Add(1)
		if !body.Parallel || !slices.ContainsFunc(body.Tools, func(tool struct{ Name string }) bool { return tool.Name == "lookup" }) {
			t.Error("expected parallel calls and direct lookup tool")
		} else {
			t.Logf("%s request %d parallel_tool_calls=%t", r.Host, n, body.Parallel)
		}
		items := []map[string]any{}
		if n == 0 {
			// Complete one turn so the next process must resume the checkpoint.
			sendCodexResponse(w, n, items)
			return
		}
		if n == 1 {
			past := 0
			for _, in := range body.Input {
				if in.Type == "function_call_output" && strings.HasPrefix(in.CallID, "past_") {
					past++
				}
			}
			if past != history {
				t.Errorf("missing historical results: got %d, want %d", past, history)
			}
			for i := 1; i <= 3; i++ {
				items = append(items, map[string]any{
					"type": "function_call", "id": fmt.Sprintf("fc_%d", i), "call_id": fmt.Sprintf("call_%d", i),
					"name": "lookup", "arguments": fmt.Sprintf(`{"key":"%d"}`, i),
				})
			}
			items = append(items, map[string]any{
				"type": "function_call", "id": "fc_write", "call_id": "call_write",
				"name": "save_result", "arguments": "{}",
			})
		} else {
			outputs := map[string]string{}
			for _, in := range body.Input {
				if in.Type == "function_call_output" && !strings.HasPrefix(in.CallID, "past_") {
					outputs[in.CallID] = string(in.Output)
				}
			}
			for i := 1; i <= 3; i++ {
				if outputs[fmt.Sprintf("call_%d", i)] != fmt.Sprintf(`"result-%d"`, i) {
					t.Errorf("incorrect tool output: %v", outputs)
					break
				}
			}
			if len(outputs) != 4 || outputs["call_write"] != `"saved"` {
				t.Errorf("missing or incorrect write result: %v", outputs)
			}
		}
		sendCodexResponse(w, n, items)
	}))
	defer server.Close()
	loopbackCodexHome(t, server.URL)
	dir := t.TempDir()
	provider, closeProvider := loopbackCodex(t, dir)
	if history > 0 {
		// Supply the same prefix on each step. Only the initial cold start
		// should inject these items, and none of them may run again.
		prefix := []sdk.Message{{Role: "user", Content: "previous"}}
		for i := range history {
			id := fmt.Sprintf("past_%d", i)
			prefix = append(prefix,
				sdk.Message{Role: "assistant", ToolCalls: []sdk.ToolCall{{ID: id, Name: "lookup", Arguments: `{"key":"old"}`}}},
				sdk.Message{Role: "tool", ToolCallID: id, Content: "old result"})
		}
		stream := provider.Stream
		provider.Stream = func(ctx context.Context, s map[string]any, req sdk.Request) iter.Seq[sdk.Part] {
			at := 0
			if req.Messages[0].Role == "system" {
				at++
			}
			req.Messages = slices.Insert(req.Messages, at, prefix...)
			return stream(ctx, s, req)
		}
	}
	repo, store, project := openTestEnv(t)
	conv := core.ConversationView{ID: project.CoordinatorID, ProjectID: project.ID, Role: "coordinator"}
	start := time.Now()
	allReading := make(chan struct{})
	lookup := readOnlySpec("lookup", "Read a value", args{"key": field("string")}, []string{"key"}, func(ctx context.Context, input args) (string, error) {
		n := active.Add(1)
		defer finished.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		t.Logf("lookup %v start=%s active=%d", input, time.Since(start).Round(time.Millisecond), n)
		// Hold each read until all three have started, independent of scheduler speed.
		if n == 3 {
			close(allReading)
		}
		select {
		case <-allReading:
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(5 * time.Second):
			t.Error("reads did not run concurrently")
		}
		return "result-" + text(input, "key"), nil
	})
	save := specification("save_result", "Save the result", args{}, nil, func(context.Context, args) (string, error) {
		if finished.Load() != 3 || active.Load() != 0 {
			t.Error("write started before reads finished")
		}
		return "saved", nil
	})
	if resume {
		runProviderTurn(t, repo, store, conv, []tool{lookup, save}, provider, "gpt-6.1-sol")
		closeProvider()
		provider, _ = loopbackCodex(t, dir)
		stream := provider.Stream
		provider.Stream = func(ctx context.Context, s map[string]any, req sdk.Request) iter.Seq[sdk.Part] {
			req.Native.RequireResume = true
			return stream(ctx, s, req)
		}
	}
	results := runProviderTurn(t, repo, store, conv, []tool{lookup, save}, provider, "gpt-6.1-sol")
	t.Logf("peak=%d elapsed=%s", peak.Load(), time.Since(start).Round(time.Millisecond))
	if requests.Load() != 2 || peak.Load() != 3 || len(results) != 4 || results[3].name != "save_result" {
		t.Fatalf("requests=%d peak=%d results=%v", requests.Load(), peak.Load(), results)
	}
}

func sendCodexResponse(w http.ResponseWriter, n int32, items []map[string]any) {
	w.Header().Set("Content-Type", "text/event-stream")
	event := func(kind string, data map[string]any) {
		data["type"] = kind
		b, _ := json.Marshal(data)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, b)
	}
	id := fmt.Sprintf("resp_%d", n)
	event("response.created", map[string]any{"response": map[string]any{"id": id}})
	for i, item := range items {
		// A burst in a single HTTP write would hide a split into multiple steps.
		if i > 0 {
			w.(http.Flusher).Flush()
			time.Sleep(350 * time.Millisecond)
		}
		event("response.output_item.added", map[string]any{"output_index": i, "item": item})
		event("response.output_item.done", map[string]any{"output_index": i, "item": item})
	}
	event("response.completed", map[string]any{"response": map[string]any{
		"status": "completed", "id": id, "output": items,
		"usage": map[string]int{"input_tokens": 10, "output_tokens": 5, "total_tokens": 15},
	}})
}

func loopbackCodexHome(t *testing.T, url string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	t.Setenv("OPENAI_API_KEY", "mock")
	t.Setenv("OPENAI_BASE_URL", url+"/v1")
	cfg := fmt.Sprintf(`model_provider="loopback"
[model_providers.loopback]
name="loopback"
base_url="%s/v1"
wire_api="responses"
supports_websockets=false
`, url)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
}

func loopbackCodex(t *testing.T, dir string) (sdk.ModelProvider, func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	t.Cleanup(cancel)
	var provider sdk.ModelProvider
	var closeSessions func(context.Context) error
	_, err := codex.Plugin(agentruntime.PluginOptions{}).Setup(ctx, sdk.PluginContext{
		Context: ctx, DataDir: dir,
		RegisterModel: func(p sdk.ModelProvider) (func(), error) { provider = p; return func() {}, nil },
		OnDispose:     func(f func(context.Context) error) error { closeSessions = f; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	closeProvider := func() {
		if err := closeSessions(context.Background()); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(closeProvider)
	return provider, closeProvider
}

func TestCodexImageLoopback(t *testing.T) {
	if os.Getenv("ARIADNE_TEST_CODEX") != "1" {
		t.Skip("set ARIADNE_TEST_CODEX=1 to exercise the installed app-server")
	}
	var requests, loads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Input []struct{ Output json.RawMessage }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			http.Error(w, "bad request", 400)
			return
		}
		n := requests.Add(1)
		count := 0
		for _, item := range body.Input {
			count += bytes.Count(item.Output, []byte(`"input_image"`))
		}
		if count != int(n)-1 {
			t.Errorf("request %d contains %d images", n, count)
		}
		items := []map[string]any{}
		if n <= 41 {
			items = append(items, map[string]any{"type": "function_call", "id": fmt.Sprintf("fc_%d", n), "call_id": fmt.Sprintf("call_%d", n), "name": "get_image", "arguments": "{}"})
		}
		sendCodexResponse(w, n, items)
	}))
	defer server.Close()
	loopbackCodexHome(t, server.URL)
	provider, _ := loopbackCodex(t, t.TempDir())
	stream := provider.Stream
	provider.Stream = func(ctx context.Context, s map[string]any, req sdk.Request) iter.Seq[sdk.Part] {
		if req.Native == nil {
			t.Fatal("unexpected full replay or summary")
		}
		if load := req.Native.LoadImages; load != nil {
			req.Native.LoadImages = func(ctx context.Context, from int) []sdk.Message {
				got := load(ctx, from)
				if len(got) != 1 || len(got[0].Images) != 1 {
					t.Errorf("delivery from %d contains %d messages, want one new image", from, len(got))
				}
				loads.Add(1)
				return got
			}
		}
		return stream(ctx, s, req)
	}
	repo, store, project := openTestEnv(t)
	conv := core.ConversationView{ID: project.CoordinatorID, ProjectID: project.ID, Role: "coordinator"}
	get := readOnlySpec("get_image", "Get a screenshot", args{}, nil, nil)
	get.call = func(ctx context.Context, _ args) (string, []any, error) {
		img := image.NewRGBA(image.Rect(0, 0, 64, 64))
		img.SetRGBA(0, 0, color.RGBA{R: uint8(requests.Load()), A: 255})
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			return "", nil, err
		}
		saved, err := (files.Store{Events: repo.Store}).Save(ctx, project.ID, "image/png", buf.Bytes(), true)
		if err != nil {
			return "", nil, err
		}
		return "image", []any{attachment(saved, "shot.png")}, nil
	}
	results := runProviderTurn(t, repo, store, conv, []tool{get}, provider, "gpt-6.1-sol")
	if requests.Load() != 42 || loads.Load() != 41 || len(results) != 41 {
		t.Fatalf("requests=%d image deliveries=%d tool results=%d", requests.Load(), loads.Load(), len(results))
	}
	last, err := repo.LastStepBefore(t.Context(), conv.ID, 1<<62)
	if err != nil || last == nil {
		t.Fatalf("missing final step: %v", err)
	}
	detail, _, err := trace.RebuildRequest(t.Context(), repo, conv.ID, last.Seq)
	if err != nil {
		t.Fatal(err)
	}
	images := 0
	for _, msg := range detail.Messages {
		images += len(msg.Images)
	}
	if images != 41 {
		t.Fatalf("reconstructed native request lost images: %d", images)
	}
	t.Logf("%d HTTP requests, %d single-image deliveries, %d images in final trace", requests.Load(), loads.Load(), images)
}
