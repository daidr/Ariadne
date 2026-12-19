package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daidr/Ariadne/internal/agentruntime"
	"github.com/daidr/Ariadne/sdk"
)

func newTestSessions(t *testing.T, kind agentruntime.Kind, options agentruntime.SessionOptions) *agentruntime.Sessions {
	t.Helper()
	if options.DataDir == "" {
		options.DataDir = t.TempDir()
	}
	if options.Quiet == 0 {
		options.Quiet = 5 * time.Millisecond
	}
	m, err := agentruntime.NewSessions(kind, options)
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

func lastPart(t *testing.T, items []sdk.Part, reason string) {
	t.Helper()
	if len(items) == 0 || items[len(items)-1].Reason != reason {
		t.Fatalf("wanted finish %s, got %#v", reason, items)
	}
}

func user(text string) sdk.Message      { return sdk.Message{Role: "user", Content: text} }
func assistant(text string) sdk.Message { return sdk.Message{Role: "assistant", Content: text} }

// A native executable, not a shell mock: exercises pipes, process lifetime,
// bidirectional requests and the Windows Job Object used in production.
func TestCodexChild(t *testing.T) {
	index := slices.Index(os.Args, "--codex-child")
	if index < 0 {
		return
	}
	logFile := os.Args[index+1]
	if slices.Contains(os.Args, "debug") {
		fmt.Fprintln(os.Stdout, `{"models":[
			{"slug":"big","apply_patch_tool_type":"freeform","experimental_supported_tools":["clock"],
			 "supports_search_tool":true,"tool_mode":"code_mode_only","use_responses_lite":true,"multi_agent_version":"v2","context_window":32000},
			{"slug":"small","apply_patch_tool_type":"function","context_window":16000}
		]}`)
		os.Exit(0)
	}
	catalogReady := false
	for _, arg := range os.Args {
		if rawPath, ok := strings.CutPrefix(arg, "model_catalog_json="); ok {
			var path string
			var catalog struct{ Models []map[string]any }
			if json.Unmarshal([]byte(rawPath), &path) != nil {
				os.Exit(4)
			}
			data, err := os.ReadFile(path)
			if err != nil || json.Unmarshal(data, &catalog) != nil || len(catalog.Models) != 2 {
				os.Exit(4)
			}
			for i, model := range catalog.Models {
				tools, ok := model["experimental_supported_tools"].([]any)
				if !ok || len(tools) != 0 || model["apply_patch_tool_type"] != nil || model["multi_agent_version"] != nil ||
					model["context_window"] != []float64{32000, 16000}[i] || model["supports_search_tool"] != false || model["tool_mode"] != "direct" || model["use_responses_lite"] != false {
					os.Exit(4)
				}
			}
			catalogReady = true
		}
	}
	var writeMu, mu sync.Mutex
	next := 1000
	waiting := map[int]chan json.RawMessage{}
	write := func(value any) {
		data, _ := json.Marshal(value)
		writeMu.Lock()
		fmt.Fprintln(os.Stdout, string(data))
		writeMu.Unlock()
	}
	ask := func(method string, params any) json.RawMessage {
		mu.Lock()
		id := next
		next++
		result := make(chan json.RawMessage, 1)
		waiting[id] = result
		mu.Unlock()
		write(map[string]any{"id": id, "method": method, "params": params})
		return <-result
	}
	notify := func(method string, params any) { write(map[string]any{"method": method, "params": params}) }
	inputTokens, outputTokens, cachedTokens := int64(0), int64(0), int64(0)
	turn := 0
	lastEffort := ""
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 4096), 32<<20)
	for scanner.Scan() {
		var message struct {
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(scanner.Bytes(), &message) != nil {
			os.Exit(2)
		}
		if message.Method == "" {
			mu.Lock()
			if result := waiting[message.ID]; result != nil {
				result <- message.Result
				delete(waiting, message.ID)
			}
			mu.Unlock()
			continue
		}
		if (message.Method == "thread/start" || message.Method == "thread/resume") && !catalogReady {
			os.Exit(4)
		}
		file, err := os.OpenFile(logFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			os.Exit(3)
		}
		file.Write(append(append([]byte{}, scanner.Bytes()...), '\n'))
		file.Close()
		response := func(result any) { write(map[string]any{"id": message.ID, "result": result}) }
		switch message.Method {
		case "initialize":
			agent := "codex/0.167.1"
			if slices.Contains(os.Args, "--old") {
				agent = "codex/0.166.0"
			}
			response(map[string]any{"userAgent": agent})
		case "initialized":
		case "config/read":
			response(map[string]any{"config": map[string]any{"mcp_servers": map[string]any{"personal.mcp": map[string]any{"enabled": true}}}})
		case "model/list":
			var params map[string]any
			json.Unmarshal(message.Params, &params)
			if params["cursor"] == "next" {
				response(map[string]any{"data": []any{map[string]any{"model": "small", "displayName": "Small", "supportedReasoningEfforts": []any{}}}, "nextCursor": nil})
			} else {
				response(map[string]any{"data": []any{map[string]any{"id": "internal", "model": "big", "displayName": "Big", "supportedReasoningEfforts": []any{map[string]any{"reasoningEffort": "high"}, "low", "minimal"}}}, "nextCursor": "next"})
			}
		case "thread/start":
			response(map[string]any{"thread": map[string]any{"id": "thread"}, "reasoningEffort": "medium"})
		case "thread/resume":
			data, err := os.ReadFile(logFile + ".usage")
			if err != nil {
				write(map[string]any{"id": message.ID, "error": map[string]any{"code": -32600, "message": "missing thread"}})
			} else {
				var saved []int64
				json.Unmarshal(data, &saved)
				mu.Lock()
				inputTokens, outputTokens, cachedTokens = saved[0], saved[1], saved[2]
				mu.Unlock()
				response(map[string]any{"thread": map[string]any{"id": "thread"}})
			}
		case "thread/inject_items":
			// Codex also broadcasts historical items before the first turn.
			var params struct{ Items []json.RawMessage }
			if json.Unmarshal(message.Params, &params) != nil {
				os.Exit(5)
			}
			for _, item := range params.Items {
				notify("rawResponseItem/completed", map[string]any{
					"threadId": "thread", "turnId": "auto-compact-0", "item": item,
				})
			}
			response(map[string]any{})
		case "thread/archive":
			response(map[string]any{})
		case "turn/settings/update":
			if slices.Contains(os.Args, "--fallback") {
				write(map[string]any{"id": message.ID, "error": map[string]any{"code": -32600, "message": "the active model has only fallback metadata"}})
			} else {
				var params struct {
					Effort string `json:"effort"`
				}
				json.Unmarshal(message.Params, &params)
				mu.Lock()
				lastEffort = params.Effort
				mu.Unlock()
				response(map[string]any{})
			}
		case "turn/start":
			var params struct {
				Input  []struct{ Type, Text string } `json:"input"`
				Effort string                        `json:"effort"`
			}
			json.Unmarshal(message.Params, &params)
			mu.Lock()
			turn++
			number := turn
			lastEffort = params.Effort
			mu.Unlock()
			response(map[string]any{"turn": map[string]any{"id": fmt.Sprint("turn", number)}})
			go func() {
				text := ""
				for _, item := range params.Input {
					if item.Type == "text" {
						text = item.Text
					}
				}
				if text == "SLOW" {
					return
				}
				var approval struct {
					Decision string `json:"decision"`
				}
				json.Unmarshal(ask("item/commandExecution/requestApproval", map[string]any{}), &approval)
				answer := "hello 中文 " + approval.Decision
				if strings.HasPrefix(text, "CALL") {
					var output struct {
						Success bool                                    `json:"success"`
						Items   []struct{ Type, Text, ImageURL string } `json:"contentItems"`
					}
					json.Unmarshal(ask("item/tool/call", map[string]any{"tool": "read", "arguments": map[string]any{"path": "中文"}}), &output)
					answer = "result " + output.Items[0].Text
				}
				mu.Lock()
				inputTokens += 100
				outputTokens += 5
				cachedTokens += 80
				in, out, cached, effort := inputTokens, outputTokens, cachedTokens, lastEffort
				mu.Unlock()
				saved, _ := json.Marshal([]int64{in, out, cached})
				os.WriteFile(logFile+".usage", saved, 0600)
				notify("thread/tokenUsage/updated", map[string]any{"tokenUsage": map[string]any{"total": map[string]any{"inputTokens": in, "outputTokens": out, "cachedInputTokens": cached}, "last": map[string]any{"inputTokens": 100}}})
				if strings.HasPrefix(text, "FAIL") {
					notify("turn/completed", map[string]any{"turn": map[string]any{"status": "failed", "error": map[string]any{"message": "rate limit exceeded"}}})
					return
				}
				notify("item/completed", map[string]any{"item": map[string]any{"type": "reasoning", "summary": []string{"thinking"}, "content": []string{"more"}}})
				answer += " effort " + effort
				notify("item/agentMessage/delta", map[string]any{"itemId": "m", "delta": answer})
				notify("item/completed", map[string]any{"item": map[string]any{"type": "agentMessage", "id": "m", "text": answer}})
				notify("turn/completed", map[string]any{"turn": map[string]any{"status": "completed"}})
			}()
		}
	}
	os.Exit(0)
}

func codexTestCommand(t *testing.T, extra ...string) (string, string) {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "rpc.jsonl")
	args := []string{program, "-test.run=^TestCodexChild$", "--", "--codex-child", log}
	args = append(args, extra...)
	for i, arg := range args {
		if strings.ContainsAny(arg, " \t") {
			args[i] = `"` + arg + `"`
		}
	}
	return strings.Join(args, " "), log
}
func codexParts(t *testing.T, m *agentruntime.Sessions, settings map[string]any, request sdk.Request) []sdk.Part {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := []sdk.Part{}
	for part := range m.Stream(ctx, settings, request) {
		result = append(result, part)
	}
	if ctx.Err() != nil {
		t.Fatal("Codex stream timed out", result)
	}
	return result
}
func textParts(parts []sdk.Part) string {
	var text strings.Builder
	for _, part := range parts {
		if part.Type == "text" {
			text.WriteString(part.Text)
		}
	}
	return text.String()
}
func readCodexLog(t *testing.T, path string) []map[string]any {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 32<<20)
	messages := []map[string]any{}
	for scanner.Scan() {
		var message map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &message); err != nil {
			t.Fatal(err)
		}
		messages = append(messages, message)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return messages
}
func methodCount(messages []map[string]any, method string) int {
	count := 0
	for _, message := range messages {
		if message["method"] == method {
			count++
		}
	}
	return count
}

func TestCodexNativeProtocolAndConversationReuse(t *testing.T) {
	t.Parallel()
	command, log := codexTestCommand(t)
	settings := map[string]any{"command": command}
	m := newTestSessions(t, Kind(), agentruntime.SessionOptions{})
	request := sdk.Request{Conversation: "native", Messages: []sdk.Message{user("hello")}, Tools: []sdk.Tool{{Name: "read", Description: "Read a file", Parameters: map[string]any{"properties": map[string]any{"path": map[string]any{"type": "string"}}}}}}
	first := codexParts(t, m, settings, request)
	lastPart(t, first, "stop")
	text := textParts(first)
	if text != "hello 中文 decline effort medium" {
		t.Fatal("duplicated or lost text", first)
	}
	for _, part := range first {
		if part.Type == "usage" {
			if *part.Input != 100 || *part.Output != 5 || *part.Cached != 80 || *part.ContextInput != 100 {
				t.Fatal("bad usage", part)
			}
		}
	}
	request.Messages = append(request.Messages, assistant(text), user("second"))
	request.Effort = "high"
	second := codexParts(t, m, settings, request)
	lastPart(t, second, "stop")
	if textParts(second) != "hello 中文 decline effort high" {
		t.Fatal(second)
	}
	for _, part := range second {
		if part.Type == "usage" && *part.Input != 100 {
			t.Fatal("counted cumulative usage again")
		}
	}
	messages := readCodexLog(t, log)
	if methodCount(messages, "thread/start") != 1 || methodCount(messages, "turn/start") != 2 || methodCount(messages, "thread/inject_items") != 0 {
		t.Fatal(messages)
	}
	for _, message := range messages {
		if message["method"] == "thread/start" {
			params := message["params"].(map[string]any)
			server := params["config"].(map[string]any)["mcp_servers"].(map[string]any)["personal.mcp"].(map[string]any)
			if server["enabled"] != false {
				t.Fatal(server)
			}
			if len(params["environments"].([]any)) != 0 || params["ephemeral"] != false || params["baseInstructions"] != agentruntime.PlaceNote || params["sandbox"] != "read-only" {
				t.Fatal(params)
			}
			if _, ok := params["model"]; ok {
				t.Fatal("default model must stay unspecified")
			}
		}
	}
}

func TestCodexToolReturnAndMutableEffort(t *testing.T) {
	t.Parallel()
	for _, fallback := range []bool{false, true} {
		t.Run(fmt.Sprint(fallback), func(t *testing.T) {
			t.Parallel()
			extra := []string{}
			if fallback {
				extra = append(extra, "--fallback")
			}
			command, log := codexTestCommand(t, extra...)
			m := newTestSessions(t, Kind(), agentruntime.SessionOptions{})
			settings := map[string]any{"command": command}
			request := sdk.Request{Conversation: "tools", Effort: "low", Messages: []sdk.Message{user("CALL read")}, Tools: []sdk.Tool{{Name: "read"}}}
			first := codexParts(t, m, settings, request)
			lastPart(t, first, "tool-calls")
			var call sdk.ToolCall
			for _, part := range first {
				if part.Type == "tool-call" {
					call = sdk.ToolCall{ID: part.ID, Name: part.Name, Arguments: part.Arguments}
				}
			}
			if call.ID == "" || call.Arguments != `{"path":"中文"}` {
				t.Fatal(first)
			}
			request.Messages = append(request.Messages, sdk.Message{Role: "assistant", ToolCalls: []sdk.ToolCall{call}}, sdk.Message{Role: "tool", ToolCallID: call.ID, Content: "文件内容", Images: []sdk.Image{{MIME: "image/png", Data: "AAAA"}}})
			request.Effort = "high"
			second := codexParts(t, m, settings, request)
			lastPart(t, second, "stop")
			want := "result 文件内容 effort high"
			if fallback {
				want = "result 文件内容 effort low"
			}
			if textParts(second) != want {
				t.Fatal(second)
			}
			messages := readCodexLog(t, log)
			if methodCount(messages, "thread/start") != 1 || methodCount(messages, "turn/start") != 1 || methodCount(messages, "turn/settings/update") != 1 {
				t.Fatal(messages)
			}
		})
	}
}

func TestCodexCheckpointAcrossProcessRestart(t *testing.T) {
	t.Parallel()
	command, log := codexTestCommand(t)
	home := t.TempDir()
	settings := map[string]any{"command": command}
	m := newTestSessions(t, Kind(), agentruntime.SessionOptions{DataDir: home})
	request := sdk.Request{Conversation: "persist", Messages: []sdk.Message{user("first")}}
	first := codexParts(t, m, settings, request)
	lastPart(t, first, "stop")
	if err := m.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	m = newTestSessions(t, Kind(), agentruntime.SessionOptions{DataDir: home})
	request.Messages = append(request.Messages, assistant(textParts(first)), user("second"))
	second := codexParts(t, m, settings, request)
	lastPart(t, second, "stop")
	for _, part := range second {
		if part.Type == "usage" && (*part.Input != 100 || *part.Cached != 80) {
			t.Fatal("resume usage recounted previous turns", part)
		}
	}
	messages := readCodexLog(t, log)
	if methodCount(messages, "thread/start") != 1 || methodCount(messages, "thread/resume") != 1 || methodCount(messages, "thread/archive") != 0 {
		t.Fatal(messages)
	}
}

func TestCodexNativeHistoryAndModels(t *testing.T) {
	t.Parallel()
	command, log := codexTestCommand(t)
	models, err := ListModels(t.Context(), Settings{Command: command}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 3 || models[1].ID != "big" || models[1].Efforts == nil || strings.Join(*models[1].Efforts, ",") != "low,high" || models[2].Efforts == nil || len(*models[2].Efforts) != 0 {
		t.Fatal(models)
	}
	m := newTestSessions(t, Kind(), agentruntime.SessionOptions{})
	request := sdk.Request{Conversation: "history", Messages: []sdk.Message{user("old"), {Role: "assistant", Content: "answer", ToolCalls: []sdk.ToolCall{{ID: "call_old", Name: "read", Arguments: `{"a":1}`}}}, {Role: "tool", ToolCallID: "call_old", Content: "result", Images: []sdk.Image{{MIME: "image/png", Data: "AAAA"}}}, user("new")}}
	lastPart(t, codexParts(t, m, map[string]any{"command": command}, request), "stop")
	messages := readCodexLog(t, log)
	if methodCount(messages, "thread/inject_items") != 1 {
		t.Fatal(messages)
	}
	for _, message := range messages {
		if message["method"] == "thread/inject_items" {
			params := message["params"].(map[string]any)
			items := params["items"].([]any)
			if len(items) != 4 || items[2].(map[string]any)["type"] != "function_call" || items[3].(map[string]any)["call_id"] != "call_old" {
				t.Fatal(items)
			}
		}
	}
}

func TestCodexInjectedToolHistory(t *testing.T) {
	for _, count := range []int{129, 279} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			t.Parallel()
			command, log := codexTestCommand(t)
			m := newTestSessions(t, Kind(), agentruntime.SessionOptions{})
			req := sdk.Request{Conversation: "history", Tools: []sdk.Tool{{Name: "read"}}}
			req.Messages = append(req.Messages, user("previous"))
			for i := range count {
				id := fmt.Sprintf("past_%d", i)
				req.Messages = append(req.Messages,
					sdk.Message{Role: "assistant", ToolCalls: []sdk.ToolCall{{ID: id, Name: "read", Arguments: "{}"}}},
					sdk.Message{Role: "tool", ToolCallID: id, Content: "ok"})
			}
			req.Messages = append(req.Messages, user("next"))
			parts := codexParts(t, m, map[string]any{"command": command}, req)
			lastPart(t, parts, "stop")
			if !strings.HasPrefix(textParts(parts), "hello") {
				t.Fatal("missing response after history injection")
			}
			messages := readCodexLog(t, log)
			if methodCount(messages, "thread/inject_items") != 1 || methodCount(messages, "turn/start") != 1 {
				t.Fatal("expected one cold replay followed by one new turn")
			}
			for _, message := range messages {
				if message["method"] == "thread/inject_items" {
					items := message["params"].(map[string]any)["items"].([]any)
					if len(items) != 1+2*count {
						t.Fatalf("expected all %d call/result pairs, received %d items", count, len(items))
					}
				}
			}
		})
	}
}

func TestCodexToolNotificationScope(t *testing.T) {
	t.Parallel()
	var got []string
	d := &codexDriver{threadID: "thread", ctx: agentruntime.DriverContext{
		Tools: agentruntime.AgentTools{Specs: []sdk.Tool{{Name: "read"}}},
		Emit:  func(e agentruntime.Event) { got = append(got, e.Type+":"+e.RemoteID) },
	}}
	raw := func(thread, turn, id string) {
		d.notification("rawResponseItem/completed", fmt.Appendf(nil,
			`{"threadId":%q,"turnId":%q,"item":{"type":"function_call","name":"read","call_id":%q}}`, thread, turn, id))
		d.notification("rawResponse/completed", fmt.Appendf(nil, `{"threadId":%q,"turnId":%q}`, thread, turn))
	}
	start := func(thread, turn string) {
		d.notification("turn/started", fmt.Appendf(nil, `{"threadId":%q,"turn":{"id":%q}}`, thread, turn))
	}
	start("thread", "history")
	raw("thread", "history", "before")
	// A fast response can arrive before the turn/start RPC returns.
	d.startingTurn = true
	start("other", "foreign")
	start("thread", "live")
	start("thread", "stale")
	d.notification("turn/completed", json.RawMessage(`{"threadId":"thread","turn":{"id":"stale","status":"completed"}}`))
	raw("other", "live", "foreign")
	raw("thread", "history", "late")
	raw("thread", "live", "current")
	d.notification("turn/completed", json.RawMessage(`{"threadId":"thread","turn":{"id":"live","status":"completed"}}`))
	if d.startingTurn || d.activeTurn != "" {
		t.Fatal("completed turn still active")
	}
	raw("thread", "live", "after")
	d.ctx.Resume = json.RawMessage(`{}`)
	started := func(thread, turn, id string) {
		d.notification("item/started", fmt.Appendf(nil,
			`{"threadId":%q,"turnId":%q,"item":{"type":"dynamicToolCall","id":%q}}`, thread, turn, id))
	}
	started("thread", "live", "before-resume")
	d.activeTurn = "resumed"
	started("other", "resumed", "foreign")
	started("thread", "live", "stale")
	started("thread", "resumed", "new")
	if want := []string{"call-announced:current", "response-complete:", "done:", "call-started:new"}; !slices.Equal(got, want) {
		t.Fatalf("tool events %v, want %v", got, want)
	}
}

func TestCodexErrorsAndCancellation(t *testing.T) {
	t.Parallel()
	command, _ := codexTestCommand(t, "--old")
	m := newTestSessions(t, Kind(), agentruntime.SessionOptions{})
	request := sdk.Request{Conversation: "old", Messages: []sdk.Message{user("hello")}}
	result := codexParts(t, m, map[string]any{"command": command}, request)
	lastPart(t, result, "error")
	if !strings.Contains(result[len(result)-1].Error, "0.167.1") || m.Count() != 0 {
		t.Fatal(result)
	}
	command, _ = codexTestCommand(t)
	request.Messages = []sdk.Message{user("FAIL now")}
	result = codexParts(t, m, map[string]any{"command": command}, request)
	lastPart(t, result, "error")
	if !result[len(result)-1].Busy || !result[len(result)-1].Retryable {
		t.Fatal(result)
	}
	request.Messages = []sdk.Message{user("SLOW")}
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	for range m.Stream(ctx, map[string]any{"command": command}, request) {
	}
	if ctx.Err() == nil || m.Count() != 0 {
		t.Fatal("cancelled Codex process retained")
	}
}

func TestCodexTokenUsageEmitsContextInputWithoutTotalGrowth(t *testing.T) {
	t.Parallel()
	var events []agentruntime.Event
	d := &codexDriver{
		ctx:     agentruntime.DriverContext{Emit: func(event agentruntime.Event) { events = append(events, event) }},
		started: true,
		total:   tokenBreakdown{Input: new(int64(20000)), Output: new(int64(100))},
	}
	raw := json.RawMessage(`{"tokenUsage":{"total":{"inputTokens":20000,"outputTokens":100},"last":{"inputTokens":24500}}}`)
	d.notification("thread/tokenUsage/updated", raw)
	if len(events) != 1 || events[0].Type != "usage" || tokenValue(events[0].Usage.ContextInput) != 24500 ||
		events[0].Usage.Input != 0 || events[0].Usage.Output != 0 || events[0].Usage.InputReported || events[0].Usage.OutputReported {
		t.Fatalf("expected contextInput-only usage event, got %+v", events)
	}
}

func TestCodexPartialCounters(t *testing.T) {
	t.Parallel()
	var updates []agentruntime.Usage
	d := &codexDriver{
		ctx:     agentruntime.DriverContext{Emit: func(event agentruntime.Event) { updates = append(updates, event.Usage) }},
		started: true,
	}
	for _, counters := range []string{`"inputTokens":0,"outputTokens":0`, `"inputTokens":42`, `"outputTokens":5`, `"inputTokens":50,"outputTokens":6`} {
		d.notification("thread/tokenUsage/updated", json.RawMessage(`{"tokenUsage":{"total":{`+counters+`}}}`))
	}
	if len(updates) != 4 || !updates[0].InputReported || !updates[0].OutputReported ||
		updates[1].Input != 42 || updates[1].OutputReported || updates[2].InputReported || updates[2].Output != 5 ||
		updates[3].Input != 8 || updates[3].Output != 1 {
		t.Fatalf("unexpected partial usage updates: %+v", updates)
	}
}

func TestCodexTimingAndLateUsageIsolation(t *testing.T) {
	t.Parallel()
	var nowMs int64 = 1000
	var events []agentruntime.Event
	d := &codexDriver{
		ctx: agentruntime.DriverContext{
			Now:  func() time.Time { return time.UnixMilli(nowMs) },
			Emit: func(event agentruntime.Event) { events = append(events, event) },
			Tools: agentruntime.AgentTools{
				Call: func(context.Context, string, any) agentruntime.ToolOutput {
					return agentruntime.ToolOutput{Content: "ok"}
				},
			},
		},
		started:        true,
		streamed:       map[string]bool{},
		reasoningStart: map[string]codexReasoning{},
	}

	// 1. userMessage completed before any model output emits request-start.
	nowMs = 1200
	d.notification("item/completed", json.RawMessage(`{"item":{"type":"userMessage","id":"u1"}}`))
	if len(events) != 1 || events[0].Type != "request-start" || events[0].StartedAt != 1200 {
		t.Fatalf("expected request-start at 1200, got %+v", events)
	}

	// 2. reasoning item/started emits output-start once, subsequent deltas emit alive,
	// and item/completed preserves StartedAt=1500.
	nowMs = 1500
	d.notification("item/started", json.RawMessage(`{"item":{"type":"reasoning","id":"r1"}}`))
	nowMs = 1750
	for i := 0; i < 600; i++ {
		d.notification("item/reasoning/summaryTextDelta", json.RawMessage(`{"itemId":"r1","delta":"thinking"}`))
	}
	nowMs = 1900
	d.notification("item/completed", json.RawMessage(`{"item":{"type":"reasoning","id":"r1","summary":["thinking"]}}`))
	if events[1].Type != "output-start" || events[1].StartedAt != 1500 {
		t.Fatalf("expected output-start at 1500, got %+v", events[1])
	}
	outputStarts := 0
	for _, ev := range events[1:] {
		if ev.Type == "output-start" {
			outputStarts++
		}
	}
	if outputStarts != 1 {
		t.Fatalf("expected exactly 1 output-start across 600 reasoning deltas, got %d", outputStarts)
	}
	lastEv := events[len(events)-1]
	if lastEv.Type != "reasoning" || lastEv.StartedAt != 1500 || lastEv.Text != "thinking" {
		t.Fatalf("expected reasoning at 1500, got %+v", lastEv)
	}

	// 2b. Zero-output ContextInput update during step 1 must NOT mark stepSawOutputUsage=true.
	d.notification("thread/tokenUsage/updated", json.RawMessage(`{"tokenUsage":{"total":{"inputTokens":0,"outputTokens":0},"last":{"inputTokens":900}}}`))

	// 3. Tool call returns before step 1's output usage arrives:
	// awaitingPrevStepUsage becomes true. A zero-output ContextInput update arriving next
	// must NOT clear awaitingPrevStepUsage before the real late output usage arrives.
	if _, err := d.request(t.Context(), "item/tool/call", json.RawMessage(`{"tool":"lookup","arguments":{"q":"x"}}`)); err != nil {
		t.Fatal(err)
	}
	events = nil
	d.notification("thread/tokenUsage/updated", json.RawMessage(`{"tokenUsage":{"total":{"inputTokens":0,"outputTokens":0},"last":{"inputTokens":950}}}`))
	d.notification("thread/tokenUsage/updated", json.RawMessage(`{"tokenUsage":{"total":{"inputTokens":1000,"outputTokens":200},"last":{"inputTokens":1000}}}`))
	if len(events) != 2 || events[1].Type != "usage" {
		t.Fatalf("expected contextInput + late usage events, got %+v", events)
	}
	if events[1].Usage.Output != 200 || events[1].Usage.StepOutput == nil || *events[1].Usage.StepOutput != 0 {
		t.Fatalf("late usage after zero-output ContextInput update must keep Output=200 and mark StepOutput=0, got %+v", events[1].Usage)
	}

	// 4. Step 2 produces visible output, then its own usage arrives without StepOutput=0.
	events = nil
	nowMs = 2400
	d.notification("item/agentMessage/delta", json.RawMessage(`{"itemId":"m2","delta":"hello"}`))
	d.notification("thread/tokenUsage/updated", json.RawMessage(`{"tokenUsage":{"total":{"inputTokens":2200,"outputTokens":280},"last":{"inputTokens":1200}}}`))
	if len(events) != 2 || events[1].Type != "usage" {
		t.Fatalf("expected step 2 usage event, got %+v", events)
	}
	if events[1].Usage.Output != 80 || events[1].Usage.StepOutput != nil {
		t.Fatalf("step 2 own usage must have Output=80 and StepOutput=nil, got %+v", events[1].Usage)
	}

	// 5. If step 2 already saw usage before another tool call, step 3's usage is NOT marked StepOutput=0.
	if _, err := d.request(t.Context(), "item/tool/call", json.RawMessage(`{"tool":"lookup","arguments":{"q":"y"}}`)); err != nil {
		t.Fatal(err)
	}
	events = nil
	d.notification("thread/tokenUsage/updated", json.RawMessage(`{"tokenUsage":{"total":{"inputTokens":3500,"outputTokens":340},"last":{"inputTokens":1300}}}`))
	if len(events) != 1 || events[0].Type != "usage" || events[0].Usage.Output != 60 || events[0].Usage.StepOutput != nil {
		t.Fatalf("expected normal usage after step with prior usage, got %+v", events)
	}

	// 6. item.StartedAtMs fallback works even when ctx.Now is non-nil (production path).
	events = nil
	nowMs = 4000
	d.notification("item/completed", json.RawMessage(`{"item":{"type":"agentMessage","id":"m_fallback","text":"direct","startedAtMs":3700}}`))
	d.notification("item/completed", json.RawMessage(`{"item":{"type":"reasoning","id":"r_fallback","summary":["direct thought"],"startedAtMs":3600}}`))
	d.notification("item/completed", json.RawMessage(`{"item":{"type":"agentMessage","id":"m_future","text":"future","startedAtMs":9999}}`))
	if len(events) != 3 {
		t.Fatalf("expected 3 completed events, got %+v", events)
	}
	if events[0].Type != "text" || events[0].StartedAt != 3700 {
		t.Fatalf("agentMessage StartedAtMs fallback failed: %+v", events[0])
	}
	if events[1].Type != "reasoning" || events[1].StartedAt != 3600 {
		t.Fatalf("reasoning StartedAtMs fallback failed: %+v", events[1])
	}
	if events[2].Type != "text" || events[2].StartedAt != 0 {
		t.Fatalf("future StartedAtMs must be ignored: %+v", events[2])
	}

	// 7. PrepareStep fences an in-flight reasoning item and arms awaitingPrevStepUsage before tool return finishes.
	d.notification("turn/completed", json.RawMessage(`{"turn":{"status":"completed"}}`))
	events = nil
	nowMs = 5000
	d.notification("item/started", json.RawMessage(`{"item":{"type":"reasoning","id":"r_inflight"}}`))
	toolRelease := make(chan struct{})
	toolCalled := make(chan struct{})
	toolDone := make(chan struct{})
	d.ctx.Tools.Call = func(context.Context, string, any) agentruntime.ToolOutput {
		close(toolCalled)
		<-toolRelease
		return agentruntime.ToolOutput{Content: "done"}
	}
	go func() {
		defer close(toolDone)
		_, _ = d.request(t.Context(), "item/tool/call", json.RawMessage(`{"tool":"lookup","arguments":{"q":"z"}}`))
	}()
	<-toolCalled
	// Next step prepares before tool goroutine returns.
	d.PrepareStep()
	events = nil
	nowMs = 5600
	// Late delta and completion for step 1's in-flight reasoning must be fenced and must NOT mark stepSawModelOutput=true.
	d.notification("item/reasoning/summaryTextDelta", json.RawMessage(`{"itemId":"r_inflight","delta":"tail"}`))
	d.notification("item/completed", json.RawMessage(`{"item":{"type":"reasoning","id":"r_inflight","summary":["step1 thought"]}}`))
	// Late usage for step 1 arriving before tool goroutine finishes defer must STILL get StepOutput=0.
	d.notification("thread/tokenUsage/updated", json.RawMessage(`{"tokenUsage":{"total":{"inputTokens":4500,"outputTokens":490},"last":{"inputTokens":1500}}}`))
	close(toolRelease)
	<-toolDone
	if len(events) != 3 {
		t.Fatalf("expected alive + pre-delivery reasoning + late usage, got %+v", events)
	}
	if events[0].Type != "alive" {
		t.Fatalf("late delta for prevStep reasoning should emit alive, got %+v", events[0])
	}
	if events[1].Type != "reasoning" || !events[1].PreDelivery || events[1].StartedAt != 5000 {
		t.Fatalf("late prevStep reasoning must be PreDelivery=true StartedAt=5000, got %+v", events[1])
	}
	if events[2].Type != "usage" || events[2].Usage.Output != 150 || events[2].Usage.StepOutput == nil || *events[2].Usage.StepOutput != 0 {
		t.Fatalf("late usage fenced by PrepareStep must have Output=150 StepOutput=0, got %+v", events[2])
	}
}
