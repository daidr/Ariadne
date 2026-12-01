package runner

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/realtime"
)

func TestPostUIDraftStaysTransientUntilValidated(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	project, err := repo.CreateProject(ctx, new("Drafts"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := repo.GetConversation(ctx, project.CoordinatorID)
	if err != nil {
		t.Fatal(err)
	}
	hub := realtime.NewHub()
	defer hub.Close()
	state := realtime.NewState(hub)
	defer state.Close()
	drafts := realtime.NewDrafts(state, realtime.LiveOptions{})
	defer drafts.Close()
	agent := turn{Runner: &Runner{Repository: repo, Drafts: drafts}, conversation: conversation}

	snapshot := func() *realtime.ReplyDraft {
		t.Helper()
		for update := range state.Snapshots(project.ID) {
			if update.Kind == "draft" {
				if payload, ok := update.Value.(*realtime.DraftUpdate); ok && payload != nil {
					return payload.Draft
				}
				var payload realtime.DraftUpdate
				if err := json.Unmarshal(update.Data, &payload); err != nil {
					t.Fatal(err)
				}
				return payload.Draft
			}
		}
		return nil
	}

	agent.preview(new(0), "post_ui", `{"blocks":[{"type":"choice","question":"Where?","options":[{"label":"Prev`)
	draft := snapshot()
	if draft == nil || draft.Text != "" || !strings.Contains(string(draft.Blocks), `"labels":["Prev"]`) {
		t.Fatalf("partial choice not previewed: %+v", draft)
	}
	var invalid args
	if err := json.Unmarshal([]byte(`{"blocks":[{"type":"choice","question":"Where?"}]}`), &invalid); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.postUI(ctx, invalid); err == nil || snapshot() != nil {
		t.Fatal("invalid card was accepted or its draft was left behind")
	}
	if current, err := repo.GetConversation(ctx, conversation.ID); err != nil || current.PendingSeq != conversation.PendingSeq {
		t.Fatalf("invalid card changed conversation: %+v, %v", current, err)
	}

	agent.preview(new(0), "post_ui", `{"blocks":[{"type":"confirm","title":"Use the preview branch?`)
	draft = snapshot()
	if draft == nil || !strings.Contains(string(draft.Blocks), `"type":"confirm"`) || strings.Contains(string(draft.Blocks), "attentionId") {
		t.Fatalf("confirmation draft: %+v", draft)
	}
	result, err := agent.postUI(ctx, args{"blocks": []any{args{"type": "confirm", "title": "Use the preview branch?"}}})
	if err != nil || !strings.Contains(result, draft.MessageID) || !strings.Contains(result, "attentionId") || snapshot() != nil {
		t.Fatalf("draft was not promoted: %s, %v", result, err)
	}
}

func TestDocumentDraftReplacesOnlyCompleteAnchors(t *testing.T) {
	t.Parallel()
	base := "Introduction\n\nOld paragraph\n\nKeep this."
	for _, test := range []struct{ body, want string }{
		{`{"artifactId":"doc","edits":[{"old":"Old para`, base},
		{`{"artifactId":"doc","edits":[{"new":"New","old":"Old para`, base},
		{`{"artifactId":"doc","edits":[{"old":"Old paragraph","new":"`, base},
		{`{"artifactId":"doc","edits":[{"old":"Old paragraph","new":"New\ntext \uD83D\uDE`, "Introduction\n\nNew\ntext \n\nKeep this."},
		{`{"artifactId":"doc","edits":[{"old":"Introduction","new":"Intro"},{"old":"Old paragraph","new":"Second`, "Intro\n\nSecond\n\nKeep this."},
		{`{"artifactId":"doc","edits":[{"old":"Old paragraph","new":""}`, "Introduction\n\n\n\nKeep this."},
	} {
		input, _ := growingArtifactArguments(test.body)
		got := base
		if edits := input["edits"]; edits != nil {
			var err error
			got, err = documentEdits(base, edits)
			if err != nil {
				t.Fatal(err)
			}
		}
		if got != test.want {
			t.Errorf("%s: got %q, want %q", test.body, got, test.want)
		}
	}
}

func TestDocumentDraftRetainsAnchorBeforeReplacement(t *testing.T) {
	t.Parallel()
	input, _ := growingArtifactArguments(`{"artifactId":"doc","edits":[{"old":" Text with spaces ","new":"`)
	if input["pendingAnchor"] != " Text with spaces " || input["edits"] != nil {
		t.Fatalf("draft did not preserve the complete anchor before the replacement: %+v", input)
	}
}

func TestJSONPrefixRetainsNestedPartialStrings(t *testing.T) {
	t.Parallel()
	full := `{"text":"See below","blocks":[{"type":"choice","question":"选一个","options":[{"label":"\uD83D\uDE00","consequence":"a"},{"label":"B","consequence":"b"}]}]}`
	for end := 1; end <= len(full); end++ {
		if prefixObject(full[:end]) == nil {
			t.Fatalf("valid JSON prefix rejected: %q", full[:end])
		}
	}
	if blocks := previewBlocks(prefixObject(`{"threadIds":["thr_first","thr_incomplete`)); string(blocks) != `[{"threadId":"thr_first","type":"thread"}]` {
		t.Fatalf("partial thread ID was exposed: %s", blocks)
	}
}

func TestJSONPrefixIncrementalMatchesFullParseAtEveryByte(t *testing.T) {
	t.Parallel()
	cases := []string{
		`{"text":"Hello \"world\" \\ \n\t\r\b\f\/ 中文测试 \uD83D\uDE00 end","count":42,"ratio":-3.14e+2,"ok":true,"fail":false,"empty":null}`,
		`{"text":"See below","blocks":[{"type":"choice","question":"选一个","recommended":1,"options":[{"label":"\uD83D\uDE00","consequence":"a"},{"label":"B","consequence":"b"}]}],"threadIds":["thr_1","thr_2"]}`,
		`{"nested":[[1,2,{"k":"值\u4e2d\u6587"}],[],{"a":true,"b":false,"c":null}]}`,
		`{"surrogates":"\uD83Da\uD83D\u0041\uDE00\uD83D\uD83D\uDE00"}`,
	}
	for _, full := range cases {
		var inc jsonPrefixParser
		for end := 1; end <= len(full); end++ {
			got := inc.Update(full[:end])
			want := prefixObject(full[:end])
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("mismatch at prefix %q:\n got: %#v\nwant: %#v", full[:end], got, want)
			}
		}
		var expected args
		if err := json.Unmarshal([]byte(full), &expected); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(inc.Result(), expected) {
			t.Fatalf("final result mismatch for %s:\n got: %#v\nwant: %#v", full, inc.Result(), expected)
		}
	}
}

func TestJSONPrefixResetAndValidation(t *testing.T) {
	t.Parallel()
	var parser jsonPrefixParser
	if got := parser.Update(`{"text":"first version`); previewString(got["text"]) != "first version" {
		t.Fatalf("unexpected initial parse: %#v", got)
	}
	// Non-monotonic / rewritten arguments must reset cleanly instead of corrupting state.
	if got := parser.Update(`{"text":"rewritten"}`); got["text"] != "rewritten" {
		t.Fatalf("expected reset on rewritten input, got %#v", got)
	}
	// Shorter prefix also triggers reset.
	if got := parser.Update(`{"text":"sh`); previewString(got["text"]) != "sh" {
		t.Fatalf("expected reset on shorter input, got %#v", got)
	}

	// Invalid JSON prefixes return nil.
	for _, invalid := range []string{
		"",
		"   ",
		`["not-an-object"]`,
		`{"text":"unescaped` + "\n" + `newline"}`,
		`{"text":"\x20"}`,
		`{"num":00}`,
		`{"num":1..2}`,
		`{"flag":truX}`,
		strings.Repeat(`{"a":`, 26) + `1` + strings.Repeat(`}`, 26),
	} {
		if got := prefixObject(invalid); got != nil {
			t.Fatalf("expected nil for invalid prefix %q, got %#v", invalid, got)
		}
	}
}

func TestPreviewThrottlesDeduplicatesAndPreservesGrowingThreadIDs(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	project, err := repo.CreateProject(ctx, new("Throttle"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := repo.GetConversation(ctx, project.CoordinatorID)
	if err != nil {
		t.Fatal(err)
	}
	hub := realtime.NewHub()
	defer hub.Close()
	state := realtime.NewState(hub)
	defer state.Close()
	drafts := realtime.NewDrafts(state, realtime.LiveOptions{Interval: time.Hour})
	defer drafts.Close()

	now := time.Unix(1_700_000_000, 0)
	agent := turn{
		Runner:       &Runner{Repository: repo, Drafts: drafts},
		conversation: conversation,
		draftNow:     func() time.Time { return now },
	}

	// First visible token creates the draft immediately without throttle delay.
	agent.preview(new(0), "send_message", `{"text":"Hello`)
	if agent.draft == nil {
		t.Fatal("expected draft to start immediately on first visible token")
	}
	var writes []string
	origWriteUI := agent.draft.WriteUI
	agent.draft.WriteUI = func(content string, blocks json.RawMessage) error {
		writes = append(writes, content)
		return origWriteUI(content, blocks)
	}

	// Tokens arriving within the 75ms throttle window must not call WriteUI.
	for i := 1; i <= 5; i++ {
		now = now.Add(10 * time.Millisecond)
		agent.preview(new(0), "send_message", `{"text":"Hello`+strings.Repeat("!", i))
	}
	if len(writes) != 0 {
		t.Fatalf("expected 0 writes within throttle window, got %d (%v)", len(writes), writes)
	}

	// Once the 75ms window elapses, the next token flushes the accumulated text incrementally.
	now = now.Add(30 * time.Millisecond)
	agent.preview(new(0), "send_message", `{"text":"Hello world"`)
	if len(writes) != 1 || writes[0] != "Hello world" {
		t.Fatalf("expected single flushed write after interval, got %v", writes)
	}

	// Subsequent trailing fields that do not change text/blocks must not call WriteUI even after the interval.
	now = now.Add(100 * time.Millisecond)
	agent.preview(new(0), "send_message", `{"text":"Hello world","files":["a.txt"]}`)
	if len(writes) != 1 {
		t.Fatalf("expected deduplicated preview to skip WriteUI, got %v", writes)
	}

	// Post-UI incremental preview must never mutate growingString markers in the parser AST
	// across monotonic append chunks.
	agent.clearDraft()
	now = now.Add(100 * time.Millisecond)
	agent.preview(new(0), "post_ui", `{"text":"Working","blocks":[{"type":"confirm","title":"Ship?"},{"type":"thread","threadId":"thr_partial`)
	if strings.Contains(string(agent.draftBlocks), "thr_partial") {
		t.Fatalf("incomplete threadId must not be rendered as a thread block: %s", agent.draftBlocks)
	}
	now = now.Add(100 * time.Millisecond)
	agent.preview(new(0), "post_ui", `{"text":"Working","blocks":[{"type":"confirm","title":"Ship?"},{"type":"thread","threadId":"thr_partial_more`)
	if strings.Contains(string(agent.draftBlocks), "thr_partial") {
		t.Fatalf("incomplete threadId was promoted on second monotonic chunk: %s", agent.draftBlocks)
	}
	now = now.Add(100 * time.Millisecond)
	agent.preview(new(0), "post_ui", `{"text":"Working","blocks":[{"type":"confirm","title":"Ship?"},{"type":"thread","threadId":"thr_partial_more"}]}`)
	if !strings.Contains(string(agent.draftBlocks), `"threadId":"thr_partial_more"`) {
		t.Fatalf("completed threadId was not previewed: %s", agent.draftBlocks)
	}
}

func BenchmarkJSONPrefixStreaming32KB(b *testing.B) {
	payload := `{"text":"` + strings.Repeat("这是一段流式输出的 Markdown 文本，包含 code `foo()` 和换行\\n。", 400) + `"}`
	const chunkSize = 16

	b.Run("Incremental", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			var parser jsonPrefixParser
			for end := chunkSize; end <= len(payload); end += chunkSize {
				_ = parser.Update(payload[:end])
			}
			_ = parser.Update(payload)
		}
	})

	b.Run("FullReparseEachChunk", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			for end := chunkSize; end <= len(payload); end += chunkSize {
				_ = prefixObject(payload[:end])
			}
			_ = prefixObject(payload)
		}
	})
}
