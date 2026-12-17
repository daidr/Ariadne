package core

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/daidr/Ariadne/internal/eventstore"
)

func TestUsageHistoryAndTrace(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	var now int64 = 1000
	opts := Options{Path: filepath.Join(t.TempDir(), "usage.db"), Now: func() time.Time { return time.UnixMilli(now) }}
	open := func() *Repository {
		r, err := Open(ctx, opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })
		return r
	}
	r := open()
	add := func(kind string, d object) int64 {
		t.Helper()
		raw, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		events, err := r.Store.Append(ctx, []eventstore.NewEvent{{ProjectID: "p", Type: kind, Data: raw}})
		if err != nil {
			t.Fatal(err)
		}
		return events[0].Seq
	}
	add("project.created", object{"name": "Test", "coordinatorId": "c"})
	add("thread.created", object{"threadId": "t", "title": "Thread"})
	add("turn.started", object{"conversationId": "t", "turnId": "old", "model": "a"})
	add("turn.finished", object{"conversationId": "t", "turnId": "old", "outcome": "completed"})
	start := add("turn.started", object{"conversationId": "t", "turnId": "turn", "model": "stale"})
	add("prompt.recorded", object{"hash": "h", "content": `{"model":"real"}`})
	request := add("turn.step", object{"conversationId": "t", "turnId": "turn", "input": object{"call": "h"}, "usage": object{"input": 100, "output": 10, "cached": 0, "cost": object{"currency": "USD", "amount": 0}}, "sawSeq": 0, "finish": "tool-calls", "toolCalls": []any{object{"name": "test", "id": "a"}}, "timing": object{"startedAt": 100, "firstOutputAt": 200}})
	now = 2000
	add("research.step", object{"conversationId": "t", "turnId": "turn", "input": object{"call": "h"}, "usage": object{"input": 20, "output": 3, "cached": 10}, "timing": object{"startedAt": 1000, "firstOutputAt": 1300}, "answeredAt": 1500})
	add("tool.finished", object{"conversationId": "t", "turnId": "turn", "name": "test", "toolCallId": "a", "timing": object{"startedAt": 1010, "finishedAt": 1890}, "content": "not copied"})
	add("tool.finished", object{"conversationId": "t", "turnId": "turn", "name": "test", "toolCallId": "b", "isError": true, "content": "no timing"})
	compact := int64(0)
	for i := range 3 {
		seq := add("conversation.compacted", object{"conversationId": "t", "call": "h", "summary": "test", "upTo": 1, "usage": object{"input": 20, "output": 1, "cached": 12, "cacheWrite": 2, "cost": object{"currency": "CNY", "amount": 1.25}}})
		if i == 0 {
			compact = seq
		}
		add("conversation.model_retry", object{"conversationId": "t", "attempt": i + 1})
	}
	add("search.answered", object{"conversationId": "t", "turnId": "turn", "model": "OpenAI / search", "usage": object{"input": 2, "output": 1, "cached": 0, "cacheWrite": 0, "cost": object{"currency": "USD", "amount": 0.01}}})
	end := add("turn.finished", object{"conversationId": "t", "turnId": "turn", "outcome": "completed"})
	get := func(q UsageQuery) UsageReport {
		t.Helper()
		out, err := r.GetUsage(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	q := UsageQuery{Bounds: []int64{1000, 2000, 3000}, Group: "conversation"}
	first := get(q)
	s := first.Summary
	if len(first.Groups) != 1 || first.Groups[0].Title != "Thread" || !first.Groups[0].MultipleModels || first.Groups[0].PeakCompactions != 3 || first.Groups[0].PeakRetries != 3 || s.Count != 6 || s.Input != 182 || s.Output != 17 || s.Cached != 46 || s.CacheWrite != 6 || s.MissingCache != 1 || s.USDCount != 2 || s.CNYCount != 3 || s.CNY != 3.75 || s.CompactTokens != 63 || s.CompactCNY != 3.75 || s.Retries != 3 || first.Buckets[0].Count != 1 || first.Buckets[1].Count != 5 {
		t.Fatalf("totals: %+v", first)
	}
	var input, output int64
	if err := r.Store.DB().QueryRowContext(ctx, "SELECT input_tokens,output_tokens FROM conversations WHERE id='t'").Scan(&input, &output); err != nil || input != s.Input || output != s.Output {
		t.Fatalf("lifetime totals: %d %d %v", input, output, err)
	}
	q.Model = new("search")
	legacy := get(q).Summary
	if legacy.Input != 2 || legacy.USD != 0.01 || legacy.MissingCache != 1 {
		t.Fatalf("legacy search lost its model, price, or uncertainty: %+v", legacy)
	}
	q.Selected = new(int32(1))
	q.Group = "turn"
	q.ConversationID = "t"
	q.Model = new("real")
	turn := get(q)
	if len(turn.Groups) != 1 || turn.Groups[0].Turn != 2 || turn.Summary.Count != 4 || turn.Summary.MissingCache != 0 || turn.Summary.Retries != 0 || turn.Buckets[0].Input != 100 || turn.Summary.Trace == nil || turn.Summary.Trace.From != start || turn.Summary.Trace.Key != fmt.Sprint(compact) || turn.Summary.Trace.Before != end+1 {
		t.Fatalf("turn: %+v (%+v)", turn, turn.Summary.Trace)
	}
	q.Selected = nil
	q.Model = nil
	q.Metric = "latency"
	latency := get(q).Summary
	if latency.Samples != 2 || latency.MedianMS != 200 || latency.LongestMS != 300 || latency.Count != 5 {
		t.Fatalf("latency: %+v", latency)
	}
	q.Metric = "tools"
	q.Group = "tool"
	tools := get(q)
	if tools.Groups[0].Key != "test" || tools.Summary.Count != 2 || tools.Summary.Samples != 1 || tools.Summary.Errors != 1 || tools.Summary.Input != 0 || tools.Summary.MedianMS != 880 || tools.Summary.Trace.Key != fmt.Sprintf("%d:a", request) {
		t.Fatalf("tools: %+v", tools)
	}
	q = UsageQuery{Group: "conversation", Bounds: []int64{1000, 2000, 3000}}
	for _, version := range []int{82, 81, 80, 79, 66} {
		reset := "DROP TABLE usage_tool_calls; DROP TABLE usage_activity; DROP TABLE usage_turns;"
		if version >= 80 {
			reset = "ALTER TABLE usage_activity DROP COLUMN partial_usage;"
		}
		if version == 81 {
			reset += "ALTER TABLE usage_activity DROP COLUMN missing_cache;"
		}
		if version == 80 {
			reset += `DROP TABLE usage_tool_calls; ALTER TABLE usage_activity DROP COLUMN missing_cache; CREATE INDEX usage_step ON usage_activity (turn_seq, seq) WHERE kind = 'step';
 UPDATE usage_activity SET model='OpenAI / search',cached=0 WHERE kind='search';`
		}
		reset += "ALTER TABLE conversations DROP COLUMN incomplete_tokens; ALTER TABLE conversations DROP COLUMN incomplete_cache;"
		if _, err := r.Store.DB().ExecContext(ctx, fmt.Sprintf("%s PRAGMA user_version=%d", reset, version)); err != nil {
			t.Fatal(err)
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		r = open()
		if got := get(q); !reflect.DeepEqual(got, first) {
			t.Fatalf("v%d replay changed projection: %+v", version, got)
		}
		thread, err := r.GetThread(ctx, "t")
		if err != nil || thread.Usage["incompleteTokens"] == true || thread.Usage["incompleteCache"] != true {
			t.Fatalf("v%d lost historical cache gap: %v %+v", version, err, thread.Usage)
		}
		if got := get(UsageQuery{Group: "tool", Metric: "tools", Bounds: q.Bounds}); !reflect.DeepEqual(got, tools) {
			t.Fatalf("v%d replay changed tool traces: %+v", version, got)
		}
	}
	add("turn.started", object{"conversationId": "c", "turnId": "two", "model": "a"})
	add("search.answered", object{"conversationId": "c", "model": "b", "usage": object{"input": 42}})
	add("turn.finished", object{"conversationId": "c", "turnId": "two", "outcome": "completed"})
	partial := get(q)
	if len(partial.Groups) != 2 || partial.Groups[0].Stats.Input != 42 || partial.Groups[0].Stats.MissingUsage != 0 || partial.Groups[0].Stats.PartialUsage != 1 || partial.Summary.Input != s.Input+42 || partial.Summary.PartialUsage != 1 {
		t.Fatalf("known input was dropped or marked complete: %+v", partial)
	}
	projects, err := r.ListProjects(ctx)
	if err != nil || len(projects) != 1 || projects[0].Usage["incompleteTokens"] != true || projects[0].Usage["incompleteCache"] != true {
		t.Fatalf("project list lost incomplete counters: %v %+v", err, projects)
	}
	q.Through = first.Through
	if !reflect.DeepEqual(get(q), first) {
		t.Fatal("late writes changed pinned report")
	}
	add("turn.started", object{"conversationId": "c", "turnId": "open", "model": "a"})
	add("turn.step", object{"conversationId": "c", "turnId": "open", "sawSeq": 0, "toolCalls": []any{object{"id": "pending"}}})
	var pending int
	if err := r.Store.DB().QueryRowContext(ctx, "SELECT count(*) FROM usage_tool_calls").Scan(&pending); err != nil || pending != 1 {
		t.Fatalf("only the open turn should keep a tool mapping, got %d: %v", pending, err)
	}
	second := add("turn.step", object{"conversationId": "c", "turnId": "open", "input": object{"call": "h"}, "sawSeq": 0, "toolCalls": []any{object{"id": "pending"}}})
	add("tool.finished", object{"conversationId": "c", "turnId": "open", "toolCallId": "pending", "name": "test", "content": "ok"})
	add("turn.finished", object{"conversationId": "c", "turnId": "open", "outcome": "completed"})
	repeated := get(UsageQuery{Bounds: q.Bounds, Metric: "tools", Group: "tool", ConversationID: "c", Model: new("real")})
	if repeated.Summary.Count != 1 || repeated.Summary.Trace == nil || repeated.Summary.Trace.Key != fmt.Sprintf("%d:pending", second) {
		t.Fatalf("a reused tool ID did not resolve to the latest step: %+v", repeated)
	}
	if err := r.DeleteProject(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	if len(get(q).Groups) != 0 {
		t.Fatal("usage leaked after deletion")
	}
	for _, table := range []string{"usage_activity", "usage_turns", "usage_tool_calls"} {
		var n int
		if err := r.Store.DB().QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s: %v, %d", table, err, n)
		}
	}
}

func TestUsageTraceFollowsTurnWarning(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ order, want string }{
		{"crrr", "retry:101"}, {"rrrcc", "retry:100"}, {"rcrcrc", "13"},
	} {
		var turn usageAccumulator
		turn.Turn = 1
		for i, event := range tt.order {
			s := usageSample{turnSeq: 11, kind: "summary", key: fmt.Sprint(12 + i)}
			if event == 'r' {
				s.kind, s.key = "retry", fmt.Sprintf("retry:%d", 100+i)
			}
			turn.add(&s, false)
		}
		if got := turn.finish().Stats.Trace; got == nil || got.Key != tt.want {
			t.Fatalf("%s: expected %q, got %+v", tt.order, tt.want, got)
		}
	}
}

func TestUsageRangeAndIndexes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	r, err := Open(ctx, Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for _, q := range []UsageQuery{{}, {Group: "model", Bounds: []int64{2, 1}}, {Group: "project", Bounds: []int64{1, 1}}, {Group: "project", Bounds: []int64{1, 2}, Selected: new(int32(1))}, {Group: "turn", Bounds: []int64{1, 2}}, {Group: "tool", Bounds: []int64{1, 2}}, {Group: "conversation", Bounds: []int64{0, 99999999999}}} {
		if _, err := r.GetUsage(ctx, q); err == nil {
			t.Fatalf("accepted %+v", q)
		}
	}
	for _, tt := range []struct{ id, conv, index string }{{"", "", "usage_time"}, {"p", "", "usage_project_time"}, {"", "c", "usage_conversation_time"}} {
		q := UsageQuery{ProjectID: tt.id, ConversationID: tt.conv, Bounds: []int64{1, 2}}
		query, args := q.query(42)
		rows, err := records(ctx, r.Store.DB(), "EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(fmt.Sprint(rows), tt.index) {
			t.Fatalf("missing %s: %v", tt.index, rows)
		}
	}
}

func BenchmarkUsageReport(b *testing.B) {
	ctx := b.Context()
	r, err := Open(ctx, Options{Path: ":memory:"})
	if err != nil {
		b.Fatal(err)
	}
	defer r.Close()
	_, err = r.Store.DB().ExecContext(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<10000)
 INSERT INTO usage_activity(seq,project_id,conversation_id,at,kind,model,input,output,duration_ms)
 SELECT i,'p','t'||(i%100),i,'step','m',1000,50,i%2000 FROM n`)
	if err != nil {
		b.Fatal(err)
	}
	q := UsageQuery{Bounds: []int64{1, 2001, 4001, 6001, 8001, 10001}, Metric: "latency", Group: "conversation", Through: 10000}
	for b.Loop() {
		out, err := r.GetUsage(ctx, q)
		if err != nil || out.Summary.Samples != 10000 {
			b.Fatalf("%v, %v", out.Summary, err)
		}
	}
}

func TestUsageFiltersAndFailures(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	now := int64(10000)
	r, err := Open(ctx, Options{Path: ":memory:", Now: func() time.Time { return time.UnixMilli(now) }})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	appendEvent := func(p, kind, data string) {
		t.Helper()
		_, err := r.Store.Append(ctx, []eventstore.NewEvent{{ProjectID: p, Type: kind, Data: json.RawMessage(data)}})
		if err != nil {
			t.Fatal(err)
		}
	}
	appendEvent("a", "project.created", `{"name":"Alpha","coordinatorId":"ca"}`)
	appendEvent("b", "project.created", `{"name":"Beta","coordinatorId":"cb"}`)
	appendEvent("a", "turn.started", `{"turnId":"one","conversationId":"ca","model":"configured"}`)
	appendEvent("a", "prompt.recorded", `{"hash":"call","content":"{\"model\":\"provider\"}"}`)
	appendEvent("a", "conversation.model_failed", `{"turnId":"one","conversationId":"ca","input":{"call":"call"}}`)
	for range 2 {
		appendEvent("a", "conversation.model_retry", `{"conversationId":"ca","delayMs":100}`)
	}
	appendEvent("a", "turn.finished", `{"turnId":"one","conversationId":"ca","outcome":"failed"}`)
	appendEvent("a", "turn.started", `{"turnId":"two","conversationId":"ca","model":"configured"}`)
	appendEvent("a", "conversation.model_retry", `{"conversationId":"ca","delayMs":300}`)
	appendEvent("a", "turn.step", `{"turnId":"two","conversationId":"ca","input":{"call":"call"},"sawSeq":0,"toolCalls":[{"id":"old","name":"test"}],"usage":{"input":45,"output":5,"cached":44,"cacheWrite":2},"timing":{"startedAt":100,"firstOutputAt":130,"finishedAt":110}}`)
	appendEvent("a", "turn.step", `{"turnId":"two","conversationId":"ca","sawSeq":0,"toolCalls":[],"usage":null}`)
	appendEvent("a", "tool.finished", `{"turnId":"two","conversationId":"ca","toolCallId":"old","name":"test","content":"ok","timing":{"startedAt":10,"finishedAt":11}}`)
	appendEvent("a", "turn.finished", `{"turnId":"two","conversationId":"ca","outcome":"completed"}`)
	now++
	appendEvent("b", "search.answered", `{"conversationId":"cb","model":"Search / search","modelId":"search","usage":{"input":88,"output":0,"cached":0}}`)
	get := func(q UsageQuery) UsageReport {
		t.Helper()
		q.Bounds = []int64{10000, 10001, 10002}
		result, err := r.GetUsage(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	total := get(UsageQuery{Group: "project"})
	if len(total.Groups) != 2 || total.Summary.Input != 133 || total.Summary.Count != 3 || total.Summary.MissingCache != 2 || total.Summary.MissingUsage != 1 {
		t.Fatalf("project totals: %+v", total)
	}
	conv := get(UsageQuery{ProjectID: "a", Group: "conversation"})
	if len(conv.Groups) != 1 || conv.Groups[0].PeakRetries != 2 || conv.Summary.Retries != 3 || conv.Summary.FailedTurns != 1 || conv.Summary.FailedAttempts != 1 || conv.Summary.Input != 45 {
		t.Fatalf("issue counts: %+v", conv)
	}
	turns := get(UsageQuery{ProjectID: "a", ConversationID: "ca", Group: "turn", Model: new("provider")})
	if len(turns.Groups) != 2 || turns.Groups[0].Stats.Count != 0 || turns.Groups[0].Stats.FailedAttempts != 1 || turns.Groups[0].Model != "provider" {
		t.Fatalf("failed-only turn lost model: %+v", turns)
	}
	byModel := get(UsageQuery{ProjectID: "a", Group: "model"})
	if len(byModel.Groups) != 2 || byModel.Groups[0].Stats.Retries != 0 || byModel.Groups[1].Key != "provider" || byModel.Groups[1].Stats.FailedAttempts != 1 {
		t.Fatalf("models: %+v", byModel)
	}
	unknown := get(UsageQuery{Model: new(""), Group: "conversation"})
	if unknown.Summary.Count != 1 || unknown.Summary.FailedTurns != 0 || unknown.Summary.Retries != 0 {
		t.Fatalf("unknown model: %+v", unknown)
	}
	tool := get(UsageQuery{Model: new("provider"), Tool: "test", Group: "conversation", Metric: "tools"})
	if tool.Summary.Samples != 1 || tool.Summary.Trace == nil || !strings.HasSuffix(tool.Summary.Trace.Key, ":old") {
		t.Fatalf("wrong tool parent %+v", tool)
	}
	if latency := get(UsageQuery{Group: "project", Metric: "latency"}); latency.Summary.Count != 2 || latency.Summary.Samples != 0 {
		t.Fatalf("invalid latency counted: %+v", latency)
	}
}

func BenchmarkUsageReplay(b *testing.B) {
	ctx := b.Context()
	r, err := Open(ctx, Options{Path: ":memory:"})
	if err != nil {
		b.Fatal(err)
	}
	defer r.Close()
	db := r.Store.DB()
	_, err = db.ExecContext(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<10000)
 INSERT INTO events(id,project_id,type,at,data) SELECT 'e'||i,'p',CASE i%4 WHEN 1 THEN 'turn.started' WHEN 2 THEN 'turn.step' WHEN 3 THEN 'tool.finished' ELSE 'turn.finished' END,i,
 CASE i%4 WHEN 2 THEN '{"conversationId":"c","turnId":"t","usage":{"input":1500,"output":50},"toolCalls":[{"id":"x"}]}' WHEN 3 THEN '{"conversationId":"c","turnId":"t","name":"test","toolCallId":"x"}' ELSE '{"conversationId":"c","turnId":"t"}' END FROM n`)
	if err != nil {
		b.Fatal(err)
	}
	var first, total, size int64
	if err := db.QueryRowContext(ctx, "PRAGMA page_size").Scan(&size); err != nil {
		b.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&first); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			b.Fatal(err)
		}
		if err := backfillUsage(ctx, tx); err != nil {
			tx.Rollback()
			b.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			b.Fatal(err)
		}
	}
	if err := db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&total); err != nil {
		b.Fatal(err)
	}
	b.ReportMetric(float64((total-first)*size), "additional_bytes")
}

// One large step followed by many small completions, in reverse order. The
// projection must never read the arguments again when matching a completion.
func usageToolBatch(size int) []eventstore.NewEvent {
	events := make([]eventstore.NewEvent, 0, size+3)
	appendEvent := func(kind string, data object) {
		data["conversationId"] = "c"
		data["turnId"] = "turn"
		events = append(events, eventstore.NewEvent{ProjectID: "p", Type: kind, Data: json.RawMessage(encoded(data))})
	}
	appendEvent("turn.started", object{"model": "configured"})
	args := strings.Repeat("x", 4096)
	calls := make([]object, size)
	for i := range calls {
		calls[i] = object{"id": fmt.Sprintf("call-%d", i), "name": "test", "arguments": args}
	}
	appendEvent("turn.step", object{"input": object{"call": "h"}, "toolCalls": calls, "sawSeq": 0, "finish": "tool-calls"})
	for i := size - 1; i >= 0; i-- {
		appendEvent("tool.finished", object{"toolCallId": calls[i]["id"], "name": "test", "content": "ok"})
	}
	appendEvent("turn.finished", object{"outcome": "completed"})
	return events
}

func BenchmarkUsageToolBatch(b *testing.B) {
	for _, size := range []int{128, 256, 1024} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			ctx := b.Context()
			r, err := Open(ctx, Options{Path: ":memory:"})
			if err != nil {
				b.Fatal(err)
			}
			defer r.Close()
			if _, err := r.Store.Append(ctx, []eventstore.NewEvent{{ProjectID: "p", Type: "project.created", Data: json.RawMessage(`{"name":"Test","coordinatorId":"c"}`)}}); err != nil {
				b.Fatal(err)
			}
			batch := usageToolBatch(size)
			for b.Loop() {
				if _, err := r.Store.Append(ctx, batch); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
