package transcript

import (
	"strings"
	"testing"
)

func TestCompactionNeverSeparatesCallsAndResults(t *testing.T) {
	entries := []Entry{
		{"seq": 1, "kind": "message", "message": map[string]any{"content": "old", "attachments": []any{}}},
		{"seq": 2, "kind": "step", "text": "", "sawSeq": 1, "toolCalls": []any{map[string]any{"id": "x", "name": "t", "arguments": "{}"}}},
		{"seq": 3, "kind": "message", "message": map[string]any{"content": "held", "attachments": []any{}}},
		{"seq": 4, "kind": "tool", "toolCallId": "x", "name": "t", "content": strings.Repeat("r", 400), "isError": false},
		{"seq": 5, "kind": "step", "text": "ok", "sawSeq": 4, "toolCalls": []any{}},
		{"seq": 6, "kind": "message", "message": map[string]any{"content": "new", "attachments": []any{}}},
	}
	if cut := CompactionCut(entries, 1); cut == nil || *cut != 4.5 {
		t.Fatal("cut lost half-step position", cut)
	}
	if CompactionCut(entries, 10000) != nil || CompactionCut(entries, 170) != nil || CompactionCut([]Entry{entries[1], entries[2], entries[4]}, 1) != nil {
		t.Fatal("cut separated call/result or folded insufficient history")
	}
}

func TestCompactionRequestAndBudgets(t *testing.T) {
	entries := transcriptEntries()
	for _, entry := range entries {
		if entry["kind"] != "message" {
			continue
		}
		for _, raw := range arr(obj(entry["message"])["cites"]) {
			cite := obj(raw)
			cite["conversationId"] = "thr_source"
			cite["attachments"] = []any{}
		}
	}
	budgets := []float64{0, 1, 20, 100, 10000}
	cuts := []float64{1.5, 2.5, 5, 10}
	messages := []Message{{Role: "system", Content: "<system>\u2028中文😀"}, {Role: "user", Content: "image", Images: []Attachment{{FileID: "fil_a", MIME: "image/png", Name: "截图", Size: 5}}}}
	nativeCuts := []*float64{}
	for _, budget := range budgets {
		nativeCuts = append(nativeCuts, CompactionCut(entries, budget))
	}
	summaries := [][]Message{}
	for _, cut := range cuts {
		summaries = append(summaries, SummaryRequest(entries, cut, func(id string) string { return "title:" + id }, "coordinator", ChatOptions{Images: true, ClearUpTo: new(float64(100))}, 20))
	}
	if CompactAt(DefaultContextTokens, .6) <= 0 || EstimateTokens(messages) <= 0 || len(nativeCuts) != len(budgets) || len(summaries) != len(cuts) {
		t.Fatalf("unexpected compaction results: cuts=%d summaries=%d", len(nativeCuts), len(summaries))
	}
}

func TestEstimateTokensDistinguishesASCIIAndCJK(t *testing.T) {
	asciiBody := strings.Repeat("export function renderChart(data) { return data.length; }\n", 200)
	asciiEst := EstimateTokens([]Message{{Role: "tool", ToolCallID: "c1", Content: asciiBody}})
	// ~11,600 ASCII chars plus small JSON framing should estimate near ~3,300-3,600,
	// not ~4,700+ as a flat /2.5 divisor produced.
	if asciiEst < 3000 || asciiEst > 3800 {
		t.Fatalf("unexpected ASCII token estimate: %d (body len=%d)", asciiEst, len(asciiBody))
	}

	cjkBody := strings.Repeat("这是中文性能分析报告正文内容。", 200)
	cjkEst := EstimateTokens([]Message{{Role: "user", Content: cjkBody}})
	// 3,000 CJK runes should stay conservative (~1 token per CJK rune).
	if cjkEst < 2800 || cjkEst > 3600 {
		t.Fatalf("unexpected CJK token estimate: %d", cjkEst)
	}
}

func TestWarmSummaryMessagesPreservesPrefixWithoutMutation(t *testing.T) {
	entries := []Entry{
		{"seq": 1, "kind": "message", "message": map[string]any{"id": "m1", "author": "user", "createdAt": int64(1_800_000_000_000), "content": strings.Repeat("requirement ", 80), "attachments": []any{}}},
		{"seq": 2, "kind": "step", "text": "checking", "sawSeq": 1, "toolCalls": []any{}},
		{"seq": 3, "kind": "message", "message": map[string]any{"id": "m2", "author": "user", "createdAt": int64(1_800_000_060_000), "content": "latest question", "attachments": []any{}}},
	}
	prefix := make([]Message, 0, 4)
	prefix = append(prefix,
		Message{Role: "system", Content: "base system instructions"},
		Message{Role: "user", Content: "first user msg"},
		Message{Role: "assistant", Content: "checking"},
	)
	warm := WarmSummaryMessages(prefix, entries, 2.5, 20)
	if len(prefix) != 3 {
		t.Fatalf("caller prefix slice mutated: len=%d", len(prefix))
	}
	if len(warm) != 4 {
		t.Fatalf("expected 4 messages, got %d", len(warm))
	}
	for i := range prefix {
		if warm[i].Role != prefix[i].Role || warm[i].Content != prefix[i].Content {
			t.Fatalf("prefix message %d altered: got %+v want %+v", i, warm[i], prefix[i])
		}
	}
	last := warm[len(warm)-1]
	if last.Role != "user" {
		t.Fatalf("expected trailing user compaction prompt, got role %q", last.Role)
	}
	for _, want := range []string{
		"<compaction_request>",
		"</compaction_request>",
		"do NOT call any tools",
		"From the user",
		"Do not copy any <current_todo> block",
	} {
		if !strings.Contains(last.Content, want) {
			t.Fatalf("warm summary prompt missing %q: %s", want, last.Content)
		}
	}
}
