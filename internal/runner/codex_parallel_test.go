package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daidr/Ariadne/internal/agentruntime"
	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/providers/codex"
	"github.com/daidr/Ariadne/sdk"
)

// Run with ARIADNE_TEST_CODEX=1 and a real Codex CLI. Only the Responses
// endpoint is mocked. No personal Codex configuration or login is needed.
func TestCodexParallelLoopback(t *testing.T) {
	if os.Getenv("ARIADNE_TEST_CODEX") != "1" {
		t.Skip("set ARIADNE_TEST_CODEX=1 to exercise the installed app-server")
	}
	var requests, active, peak, finished atomic.Int32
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
		w.Header().Set("Content-Type", "text/event-stream")
		event := func(kind string, data map[string]any) {
			data["type"] = kind
			b, _ := json.Marshal(data)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, b)
		}
		id := fmt.Sprintf("resp_%d", n)
		event("response.created", map[string]any{"response": map[string]any{"id": id}})
		items := []map[string]any{}
		if n == 1 {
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
				if in.Type == "function_call_output" {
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
		for i, item := range items {
			// A burst in a single HTTP write would hide a split into multiple steps.
			if i > 0 {
				w.(http.Flusher).Flush()
				time.Sleep(120 * time.Millisecond)
			}
			event("response.output_item.added", map[string]any{"output_index": i, "item": item})
			event("response.output_item.done", map[string]any{"output_index": i, "item": item})
		}
		event("response.completed", map[string]any{"response": map[string]any{
			"status": "completed", "id": id, "output": items,
			"usage": map[string]int{"input_tokens": 10, "output_tokens": 5, "total_tokens": 15},
		}})
	}))
	defer server.Close()
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	t.Setenv("OPENAI_API_KEY", "mock")
	t.Setenv("OPENAI_BASE_URL", server.URL+"/v1")
	cfg := fmt.Sprintf(`model_provider="loopback"
[model_providers.loopback]
name="loopback"
base_url="%s/v1"
wire_api="responses"
supports_websockets=false
`, server.URL)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var provider sdk.ModelProvider
	var closeSessions func(context.Context) error
	_, err := codex.Plugin(agentruntime.PluginOptions{}).Setup(ctx, sdk.PluginContext{
		Context: ctx, DataDir: t.TempDir(),
		RegisterModel: func(p sdk.ModelProvider) (func(), error) { provider = p; return func() {}, nil },
		OnDispose:     func(f func(context.Context) error) error { closeSessions = f; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeSessions(ctx)
	repo, store, project := openTestEnv(t)
	conv := core.ConversationView{ID: project.CoordinatorID, ProjectID: project.ID, Role: "coordinator"}
	start := time.Now()
	lookup := readOnlySpec("lookup", "Read a value", args{"key": field("string")}, []string{"key"}, func(ctx context.Context, input args) (string, error) {
		n := active.Add(1)
		defer finished.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		t.Logf("lookup %v start=%s active=%d", input, time.Since(start).Round(time.Millisecond), n)
		time.Sleep(250 * time.Millisecond)
		return "result-" + text(input, "key"), nil
	})
	save := specification("save_result", "Save the result", args{}, nil, func(context.Context, args) (string, error) {
		if finished.Load() != 3 || active.Load() != 0 {
			t.Error("write started before reads finished")
		}
		return "saved", nil
	})
	results := runToolTurn(t, repo, store, conv, []tool{lookup, save}, func(req sdk.Request) iter.Seq[sdk.Part] {
		req.Model = "gpt-6.1-sol"
		return provider.Stream(ctx, nil, req)
	})
	t.Logf("peak=%d elapsed=%s", peak.Load(), time.Since(start).Round(time.Millisecond))
	if requests.Load() != 2 || peak.Load() != 3 || len(results) != 4 || results[3].name != "save_result" {
		t.Fatalf("requests=%d peak=%d results=%v", requests.Load(), peak.Load(), results)
	}
}
