package runner

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/files"
	"github.com/daidr/Ariadne/internal/models"
	"github.com/daidr/Ariadne/internal/providers/anthropic"
	"github.com/daidr/Ariadne/internal/providers/openai"
	"github.com/daidr/Ariadne/internal/settings"
	"github.com/daidr/Ariadne/internal/trace"
	"github.com/daidr/Ariadne/sdk"
)

func TestHTTPImageLimitsLoopback(t *testing.T) {
	const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+X2JcAAAAASUVORK5CYII="
	for _, tc := range []struct {
		name         string
		status, want int
	}{
		{"unrestricted", 0, 41},
		{"count", 400, 17}, // 21, 27, 33 and 39 each bring the count back to 15.
		{"payload", 413, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			repo, store, project := openTestEnv(t)
			conv := core.ConversationView{ID: project.CoordinatorID, ProjectID: project.ID, Role: "coordinator"}
			data, _ := base64.StdEncoding.DecodeString(png)
			file, err := (files.Store{Events: repo.Store}).Save(ctx, project.ID, "image/png", data, true)
			if err != nil {
				t.Fatal(err)
			}
			for n := 1; n <= 41; n++ {
				_, err := repo.PostMessage(ctx, project.ID, core.MessageInput{ConversationID: conv.ID, Author: "user",
					Content: fmt.Sprint(n), Attachments: []any{attachment(file, fmt.Sprintf("shot-%d.png", n))}})
				if err != nil {
					t.Fatal(err)
				}
			}
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct{ Messages json.RawMessage }
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					http.Error(w, "bad request", 400)
					return
				}
				n := requests.Add(1)
				got := bytes.Count(body.Messages, []byte(png))
				if n == 1 && tc.status != 0 {
					if got != 41 {
						t.Errorf("first request had %d images", got)
					}
					if tc.status == 413 {
						http.Error(w, "Payload Too Large", tc.status)
					} else {
						http.Error(w, `{"error":{"message":"At most 20 images per request."}}`, tc.status)
					}
					return
				}
				if got != tc.want || bytes.Count(body.Messages, []byte("omitted to reduce the request size")) != 41-tc.want {
					t.Errorf("wire request %d contains %d images, want %d", n, got, tc.want)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if tc.status == 413 {
					fmt.Fprint(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\ndata: {\"type\":\"message_stop\"}\n\n")
				} else {
					fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
				}
			}))
			defer server.Close()
			provider := openai.ModelProvider(server.Client(), nil)
			if tc.status == 413 {
				provider = anthropic.ModelProvider(server.Client(), nil)
			}
			registry := models.New()
			if _, err := registry.Register(provider); err != nil {
				t.Fatal(err)
			}
			runner := &Runner{Repository: repo, Settings: store, Models: registry}
			id, err := repo.StartScheduledTurn(ctx, conv.ID, "mock")
			if err != nil || id == "" {
				t.Fatalf("start: %q, %v", id, err)
			}
			active := &turn{Runner: runner, id: id, conversation: conv}
			model := &settings.ResolvedModel{Provider: provider.Info, Model: "mock", Images: true, Settings: settings.Object{"baseUrl": server.URL, "apiKey": "mock"}}
			if err := active.run(ctx, model); err != nil {
				t.Fatal(err)
			}
			wantRequests := int32(1)
			if tc.status != 0 {
				wantRequests++
			}
			if requests.Load() != wantRequests {
				t.Fatalf("made %d requests, want %d", requests.Load(), wantRequests)
			}
			last, err := repo.LastStepBefore(ctx, conv.ID, 1<<62)
			if err != nil || last == nil {
				t.Fatalf("last step: %v", err)
			}
			runner.imageLimits.clear(conv.ID)
			detail, _, err := trace.RebuildRequest(ctx, repo, conv.ID, last.Seq)
			if err != nil {
				t.Fatal(err)
			}
			got := 0
			for _, msg := range detail.Messages {
				got += len(msg.Images)
			}
			if got != tc.want {
				t.Fatalf("trace kept %d images, expected %d", got, tc.want)
			}
		})
	}
}

func TestImageRejectionsScopedByRouteAndConversation(t *testing.T) {
	var state imageLimitState
	var images []sdk.Image
	for range 21 {
		images = append(images, sdk.Image{Data: "AQ=="})
	}
	msgs := []sdk.Message{{Role: "user", Images: images}}
	for _, tt := range []struct {
		detail        string
		local, shared int
	}{
		{"HTTP 400: Too many image blocks: 21 > 20", 20, 20},
		{"HTTP 400: Too many images. Maximum allowed is 15", 15, 15},
		{"HTTP 400: At most 5 images per message", 5, 0},
		{"HTTP 400: image dimensions exceed max allowed size for many-image requests: 2000 pixels", 10, 0},
	} {
		var check imageLimitState
		if !check.learn("a", "route", tt.detail, msgs) || check.limits("a", "route").Count != tt.local || check.limits("b", "route").Count != tt.shared {
			t.Errorf("incorrect image count scope for %s", tt.detail)
		}
	}
	for _, detail := range []string{"HTTP 401: too many images", "HTTP 400: maximum context length is 10 tokens", "HTTP 400: image dimensions exceed the maximum of 20 pixels", "HTTP 400: image format unsupported", "HTTP 500: too many images"} {
		if state.learn("a", "route", detail, msgs) {
			t.Fatalf("unexpected recovery for %s", detail)
		}
	}
	if !state.learn("a", "route", "HTTP 400: maximum number of images is 20", msgs) || state.limits("b", "route").Count != 20 || state.limits("a", "other").Count != 0 {
		t.Fatal("request limit did not follow only its route")
	}
	if !state.learn("a", "route", "HTTP 422: too many images", msgs) || state.limits("a", "route").Count != 10 || state.limits("b", "route").Count != 20 {
		t.Fatal("inferred limit leaked to another session")
	}
	if !state.learn("a", "route", "HTTP 413", msgs) || state.limits("a", "route").EncodedBytes != 83 || state.limits("b", "route").EncodedBytes != 0 {
		t.Fatal("wrong session payload limit")
	}
	if state.learn("a", "route", "HTTP 413", []sdk.Message{{Images: images[:1]}}) {
		t.Fatal("must not retry without the newest image")
	}
	state.clear("a")
	if got := state.limits("a", "route"); got.Count != 20 || got.EncodedBytes != 0 {
		t.Fatalf("compaction should leave only the route cap, got %+v", got)
	}
}
