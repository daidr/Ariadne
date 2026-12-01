package claudecode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/daidr/Ariadne/internal/agentruntime"
	"github.com/daidr/Ariadne/sdk"
)

func tokenValue(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func TestClaudeStreamCountingAndLimits(t *testing.T) {
	var events []agentruntime.Event
	d := &claudeDriver{ctx: agentruntime.DriverContext{Emit: func(event agentruntime.Event) { events = append(events, event) }}, seen: map[string]claudeTokens{}, streamed: map[string]bool{}}
	lines := []string{
		`{"type":"assistant","message":{"id":"a","content":[{"type":"thinking","thinking":"thought"}],"usage":{"input_tokens":10,"cache_read_input_tokens":80,"cache_creation_input_tokens":10,"output_tokens":1}}}`,
		`{"type":"stream_event","event":{"type":"message_start","message":{"id":"a"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"hello"}}}`,
		`{"type":"assistant","message":{"id":"a","content":[{"type":"text","text":"hello"}],"usage":{"input_tokens":10,"cache_read_input_tokens":80,"cache_creation_input_tokens":10,"output_tokens":3}}}`,
		`{"type":"result","subtype":"success","total_cost_usd":0.1,"usage":{"input_tokens":10,"cache_read_input_tokens":80,"cache_creation_input_tokens":10,"output_tokens":7,"output_tokens_details":{"thinking_tokens":2}}}`,
	}
	for _, line := range lines {
		if err := d.onLine([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	input, output, cached, written, reasoning := int64(0), int64(0), int64(0), int64(0), int64(0)
	text := ""
	cost := 0.
	for _, event := range events {
		if event.Type == "usage" {
			input += event.Usage.Input
			output += event.Usage.Output
			cached += tokenValue(event.Usage.Cached)
			written += tokenValue(event.Usage.CacheWrite)
			reasoning += tokenValue(event.Usage.Reasoning)
			if event.Usage.CostUSD != nil {
				cost += *event.Usage.CostUSD
			}
		}
		if event.Type == "text" {
			text += event.Text
		}
	}
	if input != 100 || output != 7 || cached != 80 || written != 10 || reasoning != 2 || text != "hello" || cost != .1 {
		t.Fatal(events)
	}
	if len(d.seen) != 0 || len(d.streamed) != 0 || d.writing != "" {
		t.Fatal("turn retained message state")
	}
	if err := d.onLine([]byte(`{"type":"result","subtype":"success","total_cost_usd":0.15}`)); err != nil {
		t.Fatal(err)
	}
	usage := events[len(events)-2].Usage
	if usage.CostUSD == nil || *usage.CostUSD < .0499 || *usage.CostUSD > .0501 {
		t.Fatal("cumulative cost counted twice", events)
	}
	if err := d.onLine([]byte(`{"type":"result","subtype":"error","result":"too many requests"}`)); err != nil {
		t.Fatal(err)
	}
	if event := events[len(events)-1]; event.Type != "failed" || !event.Busy || !event.Retryable {
		t.Fatal(event)
	}
	for i := range 1024 {
		d.seen[string(rune(i))] = claudeTokens{}
	}
	if err := d.onLine([]byte(`{"type":"assistant","message":{"id":"overflow","usage":{}}}`)); err == nil {
		t.Fatal("unbounded usage map")
	}
}

func TestClaudeMessageStartAndContextInputUsage(t *testing.T) {
	var events []agentruntime.Event
	d := &claudeDriver{ctx: agentruntime.DriverContext{Emit: func(event agentruntime.Event) { events = append(events, event) }}, seen: map[string]claudeTokens{}, streamed: map[string]bool{}}
	lines := []string{
		`{"type":"stream_event","event":{"type":"message_start","message":{"id":"m1","usage":{"input_tokens":10,"cache_read_input_tokens":8000,"cache_creation_input_tokens":500,"output_tokens":1}}}}`,
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use"}],"usage":{"input_tokens":10,"cache_read_input_tokens":8000,"cache_creation_input_tokens":500,"output_tokens":45}}}`,
		`{"type":"result","subtype":"success","total_cost_usd":0.12,"usage":{"input_tokens":10,"cache_read_input_tokens":8000,"cache_creation_input_tokens":500,"output_tokens":47}}`,
	}
	for _, line := range lines {
		if err := d.onLine([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	var usages []agentruntime.Usage
	for _, event := range events {
		if event.Type == "usage" {
			usages = append(usages, event.Usage)
		}
	}
	if len(usages) != 4 {
		t.Fatalf("expected 4 usage events (message_start, assistant delta, result delta, cost), got %+v", usages)
	}
	if usages[0].Input != 8510 || usages[0].Output != 1 || tokenValue(usages[0].ContextInput) != 8510 {
		t.Fatalf("message_start usage mismatch: %+v", usages[0])
	}
	if usages[1].Input != 0 || usages[1].Output != 44 || tokenValue(usages[1].ContextInput) != 8510 {
		t.Fatalf("assistant follow-up must keep ContextInput without double counting input: %+v", usages[1])
	}
	if usages[2].Input != 0 || usages[2].Output != 2 || usages[2].ContextInput != nil {
		t.Fatalf("result delta must not set ContextInput: %+v", usages[2])
	}
	if usages[3].CostUSD == nil || *usages[3].CostUSD < .1199 || usages[3].ContextInput != nil {
		t.Fatalf("cost-only usage must not set ContextInput: %+v", usages[3])
	}
}

func TestClaudeModelsAndPromptShape(t *testing.T) {
	models := ParseModels(json.RawMessage(`[{"value":"default","displayName":"Default","resolvedModel":"real","supportedEffortLevels":["max","minimal","low"]},{"value":"alias","displayName":"Real Name","resolvedModel":"real","supportedEffortLevels":["low","high"]},{"value":"other","supportsEffort":false}]`))
	if len(models) != 3 || models[0].Title != "Real Name" || models[0].Resolves != "real" || !reflect.DeepEqual(*models[0].Efforts, []string{"low", "max"}) || models[2].Efforts == nil || len(*models[2].Efforts) != 0 {
		t.Fatal(models)
	}
	old := ParseModels(json.RawMessage(`[{"value":"model"}]`))
	if old[0].Efforts != nil {
		t.Fatal("old CLI effort support should be unknown")
	}
	dir := t.TempDir()
	bridge := agentruntime.NewToolBridge()
	defer bridge.Close(context.Background())
	driver, err := Kind(bridge).Create(agentruntime.DriverContext{Settings: map[string]any{"command": "this-command-does-not-exist-ariadne"}, Directory: dir, System: "instructions", Tools: agentruntime.AgentTools{Specs: []sdk.Tool{{Name: "read"}}, Call: func(context.Context, string, any) agentruntime.ToolOutput { return agentruntime.ToolOutput{} }}, Emit: func(agentruntime.Event) {}})
	if err != nil {
		t.Fatal(err)
	}
	if err := driver.Start(t.Context()); err == nil {
		t.Fatal("missing command unexpectedly launched")
	}
	if bridge.Count() != 1 {
		t.Fatal("tool registration missing")
	}
	if err := driver.Close(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if bridge.Count() != 0 {
		t.Fatal("failed startup retained its tools")
	}
	data, err := os.ReadFile(filepath.Join(dir, "system.md"))
	if err != nil || string(data) != "instructions" {
		t.Fatal(string(data), err)
	}
	var config map[string]any
	data, err = os.ReadFile(filepath.Join(dir, "mcp.json"))
	if err != nil || json.Unmarshal(data, &config) != nil {
		t.Fatal(err)
	}
}

func TestFindProvidersRespectsClaudeConfigDir(t *testing.T) {
	whichYes := func(program string) bool { return program == DefaultCommand }

	t.Run("custom CLAUDE_CONFIG_DIR with .claude.json only", func(t *testing.T) {
		home := t.TempDir()
		custom := t.TempDir()
		if err := os.WriteFile(filepath.Join(custom, ".claude.json"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		found := findProviders(sdk.FindContext{
			Home:  home,
			Env:   map[string]string{"CLAUDE_CONFIG_DIR": custom},
			Which: whichYes,
		})
		if len(found) != 1 || found[0].ID != ProviderKind {
			t.Fatalf("expected claude-code to be discovered from CLAUDE_CONFIG_DIR/.claude.json, got %+v", found)
		}
	})

	t.Run("custom CLAUDE_CONFIG_DIR with .credentials.json only", func(t *testing.T) {
		home := t.TempDir()
		custom := t.TempDir()
		if err := os.WriteFile(filepath.Join(custom, ".credentials.json"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		found := findProviders(sdk.FindContext{
			Home:  home,
			Env:   map[string]string{"CLAUDE_CONFIG_DIR": custom},
			Which: whichYes,
		})
		if len(found) != 1 || found[0].ID != ProviderKind {
			t.Fatalf("expected claude-code to be discovered from CLAUDE_CONFIG_DIR/.credentials.json, got %+v", found)
		}
	})

	t.Run("empty custom CLAUDE_CONFIG_DIR does not fall back to HOME/.claude.json", func(t *testing.T) {
		home := t.TempDir()
		custom := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		found := findProviders(sdk.FindContext{
			Home:  home,
			Env:   map[string]string{"CLAUDE_CONFIG_DIR": custom},
			Which: whichYes,
		})
		if len(found) != 0 {
			t.Fatalf("expected isolated empty CLAUDE_CONFIG_DIR not to match HOME/.claude.json, got %+v", found)
		}
	})

	t.Run("default HOME checks .claude/.credentials.json, .claude.json, and .claude/.claude.json", func(t *testing.T) {
		for _, rel := range []string{
			filepath.Join(".claude", ".credentials.json"),
			".claude.json",
			filepath.Join(".claude", ".claude.json"),
		} {
			home := t.TempDir()
			full := filepath.Join(home, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			found := findProviders(sdk.FindContext{
				Home:  home,
				Env:   map[string]string{},
				Which: whichYes,
			})
			if len(found) != 1 || found[0].ID != ProviderKind {
				t.Fatalf("expected claude-code to be discovered from %s, got %+v", rel, found)
			}
		}
	})

	t.Run("oauth token overrides empty directories", func(t *testing.T) {
		found := findProviders(sdk.FindContext{
			Home:  t.TempDir(),
			Env:   map[string]string{"CLAUDE_CONFIG_DIR": t.TempDir(), "CLAUDE_CODE_OAUTH_TOKEN": "tok"},
			Which: whichYes,
		})
		if len(found) != 1 || found[0].ID != ProviderKind {
			t.Fatalf("expected claude-code to be discovered via CLAUDE_CODE_OAUTH_TOKEN, got %+v", found)
		}
	})
}

func TestClaudeTimingAndStepOutputBoundaries(t *testing.T) {
	t.Run("system init, thinking/tool output-start, and message_delta reconcile StepOutput", func(t *testing.T) {
		var nowMs int64 = 1000
		var events []agentruntime.Event
		d := &claudeDriver{
			ctx: agentruntime.DriverContext{
				Now:  func() time.Time { return time.UnixMilli(nowMs) },
				Emit: func(event agentruntime.Event) { events = append(events, event) },
			},
			seen:     map[string]claudeTokens{},
			streamed: map[string]bool{},
		}
		// system.init before model output emits request-start.
		nowMs = 1500
		if err := d.onLine([]byte(`{"type":"system","subtype":"init"}`)); err != nil {
			t.Fatal(err)
		}
		// message_start placeholder output_tokens=1 -> Output=1 for billing, StepOutput=0 deferred.
		nowMs = 1750
		if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"message_start","message":{"id":"m1","usage":{"input_tokens":500,"output_tokens":1}}}}`)); err != nil {
			t.Fatal(err)
		}
		// thinking starts at 1800ms.
		nowMs = 1800
		if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"thinking"}}}`)); err != nil {
			t.Fatal(err)
		}
		nowMs = 2000
		if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"plan"}}}`)); err != nil {
			t.Fatal(err)
		}
		nowMs = 2100
		if err := d.onLine([]byte(`{"type":"assistant","message":{"id":"m1","content":[{"type":"thinking","thinking":"plan"}]}}`)); err != nil {
			t.Fatal(err)
		}
		// message_delta reconciles full step output to 90 (billing delta 89, StepOutput=90).
		nowMs = 2400
		if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"message_delta","usage":{"output_tokens":90}}}`)); err != nil {
			t.Fatal(err)
		}
		if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"message_stop"}}`)); err != nil {
			t.Fatal(err)
		}

		var reqStart, outStart, reasoningStart int64
		var totalOut, totalStepOut int64
		for _, ev := range events {
			switch ev.Type {
			case "request-start":
				reqStart = ev.StartedAt
			case "output-start":
				if outStart == 0 {
					outStart = ev.StartedAt
				}
			case "reasoning":
				reasoningStart = ev.StartedAt
			case "usage":
				totalOut += ev.Usage.Output
				if ev.Usage.StepOutput != nil {
					totalStepOut += *ev.Usage.StepOutput
				} else {
					totalStepOut += ev.Usage.Output
				}
			}
		}
		if reqStart != 1500 || outStart != 1800 || reasoningStart != 1800 {
			t.Fatalf("timing events mismatch: reqStart=%d outStart=%d reasoningStart=%d", reqStart, outStart, reasoningStart)
		}
		if totalOut != 90 || totalStepOut != 90 {
			t.Fatalf("usage mismatch: totalOut=%d totalStepOut=%d (want 90/90)", totalOut, totalStepOut)
		}
	})

	t.Run("long thinking and tool input deltas emit output-start once and coalesce as alive", func(t *testing.T) {
		var nowMs int64 = 1000
		var events []agentruntime.Event
		d := &claudeDriver{
			ctx: agentruntime.DriverContext{
				Now:  func() time.Time { return time.UnixMilli(nowMs) },
				Emit: func(event agentruntime.Event) { events = append(events, event) },
			},
			seen:      map[string]claudeTokens{},
			streamed:  map[string]bool{},
			splitMsgs: map[string]bool{},
		}
		if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"message_start","message":{"id":"m_long","usage":{"input_tokens":100,"output_tokens":1}}}}`)); err != nil {
			t.Fatal(err)
		}
		nowMs = 1200
		if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"thinking"}}}`)); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 600; i++ {
			nowMs++
			if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"a"}}}`)); err != nil {
				t.Fatal(err)
			}
		}
		// Empty input_json_delta before tool block start must not emit output-start.
		if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":""}}}`)); err != nil {
			t.Fatal(err)
		}
		nowMs = 2000
		if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"tool_use"}}}`)); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 600; i++ {
			nowMs++
			if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"x"}}}`)); err != nil {
				t.Fatal(err)
			}
		}
		outputStarts := 0
		for _, ev := range events {
			if ev.Type == "output-start" {
				outputStarts++
			}
		}
		if outputStarts != 2 {
			t.Fatalf("expected exactly 2 output-start events (1 thinking + 1 tool), got %d", outputStarts)
		}
	})

	t.Run("PrepareStep after message_stop still fences split assistant reasoning and usage", func(t *testing.T) {
		var nowMs int64 = 1000
		var events []agentruntime.Event
		d := &claudeDriver{
			ctx: agentruntime.DriverContext{
				Now:  func() time.Time { return time.UnixMilli(nowMs) },
				Emit: func(event agentruntime.Event) { events = append(events, event) },
			},
			seen:      map[string]claudeTokens{},
			streamed:  map[string]bool{},
			splitMsgs: map[string]bool{},
		}
		// Step 1 starts m1, streams thinking, receives message_stop while tool is running.
		if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"message_start","message":{"id":"m1","usage":{"input_tokens":500,"output_tokens":1}}}}`)); err != nil {
			t.Fatal(err)
		}
		nowMs = 1300
		if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"thinking"}}}`)); err != nil {
			t.Fatal(err)
		}
		if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"message_stop"}}`)); err != nil {
			t.Fatal(err)
		}
		// Step 2 begins: PrepareStep runs synchronously before delivery.
		events = nil
		d.PrepareStep()
		// Late assistant line for m1 arrives after message_stop and PrepareStep.
		nowMs = 2000
		if err := d.onLine([]byte(`{"type":"assistant","message":{"id":"m1","content":[{"type":"thinking","thinking":"step1 plan"}],"usage":{"input_tokens":500,"output_tokens":80}}}`)); err != nil {
			t.Fatal(err)
		}
		var sawReasoning, sawUsage bool
		for _, ev := range events {
			if ev.Type == "reasoning" {
				sawReasoning = true
				if !ev.PreDelivery || ev.StartedAt != 0 {
					t.Fatalf("split m1 reasoning must be PreDelivery=true StartedAt=0, got %+v", ev)
				}
			}
			if ev.Type == "usage" {
				sawUsage = true
				if ev.Usage.Output != 79 || ev.Usage.StepOutput == nil || *ev.Usage.StepOutput != 0 {
					t.Fatalf("split m1 usage must have Output=79 StepOutput=0, got %+v", ev.Usage)
				}
			}
		}
		if !sawReasoning || !sawUsage {
			t.Fatalf("expected late m1 reasoning and usage, got %+v", events)
		}
		// Next assistant message m2 (even without message_start) must not remain stuck in split state.
		events = nil
		nowMs = 2400
		if err := d.onLine([]byte(`{"type":"assistant","message":{"id":"m2","content":[{"type":"text","text":"final"}],"usage":{"input_tokens":700,"output_tokens":45}}}`)); err != nil {
			t.Fatal(err)
		}
		var m2Usage *agentruntime.Usage
		for i := range events {
			if events[i].Type == "usage" {
				m2Usage = &events[i].Usage
			}
		}
		if m2Usage == nil || m2Usage.Output != 45 || m2Usage.StepOutput != nil {
			t.Fatalf("m2 usage should not be stuck in split state, got %+v", m2Usage)
		}
	})

	t.Run("parallel tool split and multi-step result keep billing Output but set StepOutput=0", func(t *testing.T) {
		var events []agentruntime.Event
		d := &claudeDriver{
			ctx:      agentruntime.DriverContext{Emit: func(event agentruntime.Event) { events = append(events, event) }},
			seen:     map[string]claudeTokens{},
			streamed: map[string]bool{},
		}
		// Step 1 starts m1 (placeholder output_tokens=1 -> StepOutput=0).
		if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"message_start","message":{"id":"m1","usage":{"input_tokens":500,"output_tokens":1}}}}`)); err != nil {
			t.Fatal(err)
		}
		// Simulate PrepareStep splitting m1 before message_stop.
		d.PrepareStep()
		// Subsequent message_delta for split m1 must keep billing Output=79 but StepOutput=0.
		if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"message_delta","usage":{"output_tokens":80}}}`)); err != nil {
			t.Fatal(err)
		}
		if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"message_stop"}}`)); err != nil {
			t.Fatal(err)
		}
		// Step 2 (m2) starts and finishes; result carries extra cumulative diff -> StepOutput=0 because turnSteps > 1.
		if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"message_start","message":{"id":"m2","usage":{"input_tokens":700,"output_tokens":1}}}}`)); err != nil {
			t.Fatal(err)
		}
		if err := d.onLine([]byte(`{"type":"stream_event","event":{"type":"message_delta","usage":{"output_tokens":50}}}`)); err != nil {
			t.Fatal(err)
		}
		if err := d.onLine([]byte(`{"type":"result","subtype":"success","usage":{"input_tokens":1200,"output_tokens":145}}`)); err != nil {
			t.Fatal(err)
		}

		var usages []agentruntime.Usage
		for _, ev := range events {
			if ev.Type == "usage" {
				usages = append(usages, ev.Usage)
			}
		}
		if len(usages) != 5 {
			t.Fatalf("expected 5 usage events, got %+v", usages)
		}
		// usages[0]: m1 message_start (Output=1, StepOutput=0)
		// usages[1]: m1 split message_delta (Output=79, StepOutput=0)
		// usages[2]: m2 message_start (Output=1, StepOutput=0)
		// usages[3]: m2 message_delta (Output=49, StepOutput=50)
		// usages[4]: multi-step result diff (Output=15, StepOutput=0)
		if usages[0].Output != 1 || usages[0].StepOutput == nil || *usages[0].StepOutput != 0 {
			t.Fatalf("usages[0] = %+v", usages[0])
		}
		if usages[1].Output != 79 || usages[1].StepOutput == nil || *usages[1].StepOutput != 0 {
			t.Fatalf("usages[1] = %+v", usages[1])
		}
		if usages[3].Output != 49 || usages[3].StepOutput == nil || *usages[3].StepOutput != 50 {
			t.Fatalf("usages[3] = %+v", usages[3])
		}
		if usages[4].Output != 15 || usages[4].StepOutput == nil || *usages[4].StepOutput != 0 {
			t.Fatalf("usages[4] = %+v", usages[4])
		}
	})
}
