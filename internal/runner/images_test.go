package runner

import (
	"context"
	"encoding/base64"
	"fmt"
	"iter"
	"slices"
	"strings"
	"testing"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/files"
	"github.com/daidr/Ariadne/internal/trace"
	"github.com/daidr/Ariadne/internal/transcript"
	"github.com/daidr/Ariadne/sdk"
)

func TestImageProjectionAndCache(t *testing.T) {
	ctx := t.Context()
	repo, _, project := openTestEnv(t)
	tr := &turn{Runner: &Runner{Repository: repo}, conversation: core.ConversationView{ID: project.CoordinatorID, ProjectID: project.ID}}
	data, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+X2JcAAAAASUVORK5CYII=")
	file, err := (files.Store{Events: repo.Store}).Save(ctx, project.ID, "image/png", data, true)
	if err != nil {
		t.Fatal(err)
	}
	var entries []transcript.Entry
	for n := 1; n <= 41; n++ {
		entries = append(entries, transcript.Entry{"seq": n, "kind": "message", "message": args{"content": fmt.Sprint(n), "attachments": []any{attachment(file, "image.png")}}})
	}
	options, title := trace.ModelInput(ctx, repo, project.ID, &trace.RecordedCall{NativeHistory: true, StatefulSessions: true}, true)
	history := transcript.ToMessages(entries, title, options)
	if len(history) != 41 || len(history[0].Images) != 1 {
		t.Fatal("native history prefix was rewritten")
	}
	var req sdk.Request
	if err := tr.prepareImages(ctx, &req, history, true, false); err != nil {
		t.Fatal(err)
	}
	if len(req.Messages[0].Images) > 0 || len(req.Native.ImageKeys[0]) != 1 {
		t.Fatal("native images must be references until delivery")
	}
	tail := req.Native.LoadImages(ctx, 40)
	if len(tail) != 1 || len(tail[0].Images) != 1 || !strings.HasPrefix(tail[0].Content, "41\n") {
		t.Fatalf("invalid tail %+v", tail)
	}
	if len(tr.imageCache) != 0 {
		t.Fatal("native session retained image bytes")
	}
	http := transcript.ToMessages(entries, title, transcript.ChatOptions{Images: true})
	full := tr.withImages(ctx, http)
	if len(full) != 41 || len(tr.imageCache) != 1 {
		t.Fatal("full request or cache incorrect")
	}
	for i, msg := range full {
		if len(msg.Images) != 1 {
			t.Fatalf("small image at %d was evicted", i)
		}
	}
	if len(tr.withImages(ctx, http)[21].Images) != 1 {
		t.Fatal("HTTP cache lost the image")
	}
	tr.conversation.ProjectID = "different-project"
	if len(tr.withImages(ctx, http)[21].Images) != 0 || len(tr.imageCache) != 0 {
		t.Fatal("stale authorization or cache entry")
	}
	var changed sdk.Request
	if err := tr.prepareImages(ctx, &changed, history, true, false); err != nil {
		t.Fatal(err)
	}
	if slices.Equal(req.Native.ImageKeys[0], changed.Native.ImageKeys[0]) || len(changed.Native.LoadImages(ctx, 40)[0].Images) != 0 {
		t.Fatal("native image identity survived loss of access")
	}
}

func TestNativeCompactionAndReplayFallback(t *testing.T) {
	for _, mode := range []string{"live", "cold", "overflow", "generic"} {
		t.Run(mode, func(t *testing.T) {
			repo, store, project := openTestEnv(t)
			conv := core.ConversationView{ID: project.CoordinatorID, ProjectID: project.ID, Role: "coordinator"}
			step, summaries, preflights := 0, 0, 0
			provider := sdk.ModelProvider{Info: sdk.ModelProviderInfo{Kind: "native", Program: true}, NativeHistory: true, AutoCompact: mode != "generic"}
			provider.Stream = func(_ context.Context, _ map[string]any, req sdk.Request) iter.Seq[sdk.Part] {
				return func(yield func(sdk.Part) bool) {
					if req.Conversation == "" {
						summaries++
						if summaries > 1 {
							t.Fatal("repeated summary")
						}
						yield(sdk.Part{Type: "text", Text: "Earlier work complete."})
						yield(sdk.Part{Type: "finish", Reason: "stop"})
						return
					}
					if req.Native.RequireResume {
						preflights++
						if mode == "cold" {
							yield(sdk.Part{Type: "replay-required"})
							return
						}
						if mode == "overflow" {
							yield(sdk.Part{Type: "finish", Reason: "error", Error: "maximum context length exceeded"})
							return
						}
						yield(sdk.Part{Type: "context-compacted"})
					}
					step++
					if step <= 3 {
						yield(sdk.Part{Type: "tool-call", ID: fmt.Sprint(step), Name: "read_record", Arguments: "{}"})
						if step == 3 {
							yield(sdk.Part{Type: "usage", Input: new(int64(110000)), ContextInput: new(int64(110000))})
						}
						yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
						return
					}
					yield(sdk.Part{Type: "finish", Reason: "stop"})
				}
			}
			read := readOnlySpec("read_record", "Read", args{}, nil, func(context.Context, args) (string, error) { return strings.Repeat("x", 65000), nil })
			results := runProviderTurn(t, repo, store, conv, []tool{read}, provider, "fake")
			want, checks := 1, 1
			if mode == "live" {
				want = 0
			}
			if mode == "generic" {
				checks = 0
			}
			if summaries != want || step != 4 || len(results) != 3 || checks != preflights {
				t.Fatalf("summaries=%d preflights=%d steps=%d results=%d", summaries, preflights, step, len(results))
			}
			if mode == "live" {
				last, err := repo.LastStepBefore(t.Context(), conv.ID, 1<<62)
				if err != nil || last == nil || !strings.Contains(string(last.Data), `"nativeCompactions":1`) {
					t.Fatalf("missing native compaction record: %v", err)
				}
			}
		})
	}
}

func TestColdReplayReservesWireSpaceAndKeepsNewest(t *testing.T) {
	ctx := t.Context()
	repo, _, project := openTestEnv(t)
	tr := &turn{Runner: &Runner{Repository: repo}, conversation: core.ConversationView{ProjectID: project.ID}}
	png := make([]byte, 4<<20)
	copy(png, "\x89PNG\r\n\x1a\n")
	file, err := (files.Store{Events: repo.Store}).Save(ctx, project.ID, "image/png", png, true)
	if err != nil {
		t.Fatal(err)
	}
	var messages []transcript.Message
	for i := 0; i < 6; i++ {
		messages = append(messages, transcript.Message{Role: "user", Images: []transcript.Attachment{{FileID: file.ID, Name: fmt.Sprint(i), MIME: file.MIME, Size: file.Size}}})
	}
	var req sdk.Request
	if err := tr.prepareImages(ctx, &req, messages, true, false); err != nil {
		t.Fatal(err)
	}
	full := req.Native.LoadImages(ctx, 0)
	if len(full[0].Images) != 0 || !strings.Contains(full[0].Content, "size limit") || len(full[1].Images) != 1 || len(full[5].Images) != 1 {
		t.Fatal("cold replay must reserve envelope space and prefer recent images")
	}
	if messages[0].Content != "" || len(messages[0].Images) != 1 {
		t.Fatal("delivery modified logical history")
	}
}
