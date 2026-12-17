package modelstep_test

import (
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/modelstep"
	"github.com/daidr/Ariadne/internal/providers/anthropic"
	"github.com/daidr/Ariadne/internal/providers/openai"
	"github.com/daidr/Ariadne/sdk"
)

// Exercise the actual SSE decoders, not synthetic sdk.Parts. A cold request
// contributes input to the denominator; a missing counter invalidates the rate.
func TestStreamedCacheCoverage(t *testing.T) {
	for _, provider := range []string{"openai", "anthropic"} {
		t.Run(provider, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			r, err := core.Open(ctx, core.Options{Path: ":memory:", Now: func() time.Time { return time.UnixMilli(123) }})
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			p, err := r.CreateProject(ctx, new("Cache"), core.ProjectStart{})
			if err != nil {
				t.Fatal(err)
			}
			turn, err := r.StartTurn(ctx, p.CoordinatorID, provider)
			if err != nil {
				t.Fatal(err)
			}
			for i, read := range []int{0, 40, -1} {
				details := ""
				input := 100
				if read >= 0 {
					if provider == "openai" {
						details = fmt.Sprintf(`,"prompt_tokens_details":{"cached_tokens":%d}`, read)
					} else {
						details = fmt.Sprintf(`,"cache_read_input_tokens":%d,"cache_creation_input_tokens":0`, read)
						input -= read
					}
				}
				body := fmt.Sprintf("data: {\"usage\":{\"prompt_tokens\":%d,\"completion_tokens\":7%s}}\n\ndata: [DONE]\n\n", input, details)
				if provider == "anthropic" {
					body = fmt.Sprintf("data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":%d,\"output_tokens\":7%s}}}\n\ndata: {\"type\":\"message_stop\"}\n\n", input, details)
				}
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, body)
				}))
				defer server.Close()
				req := sdk.Request{Model: "test", Messages: []sdk.Message{{Role: "user", Content: "test"}}}
				var stream iter.Seq[sdk.Part]
				if provider == "openai" {
					stream = (openai.Provider{Client: server.Client()}).Stream(ctx, openai.Settings{BaseURL: server.URL, APIKey: "test"}, req)
				} else {
					stream = (anthropic.Provider{Client: server.Client()}).Stream(ctx, anthropic.Settings{BaseURL: server.URL, APIKey: "test"}, req)
				}
				var usage *core.TokenUsage
				for part := range stream {
					if part.Type == "usage" {
						usage = modelstep.UsageOf(part)
					}
				}
				if usage == nil || usage.Input != 100 || (usage.Cached == nil) != (read < 0) || read >= 0 && *usage.Cached != int64(read) {
					t.Fatalf("read %d: %+v", read, usage)
				}
				if provider == "anthropic" && read >= 0 && (usage.CacheWrite == nil || *usage.CacheWrite != 0) {
					t.Fatal("lost reported zero writes")
				}
				if err := r.RecordStep(ctx, p.CoordinatorID, turn, core.Step{Usage: usage}); err != nil {
					t.Fatal(err)
				}
				report, err := r.GetUsage(ctx, core.UsageQuery{Bounds: []int64{0, 1000}, Group: "conversation"})
				if err != nil {
					t.Fatal(err)
				}
				s := report.Summary
				if s.Count != int64(i+1) || (s.MissingCache > 0) != (read < 0) || i == 1 && float64(s.Cached)/float64(s.Input) != 0.2 {
					t.Fatalf("read %d: %+v", read, s)
				}
			}
		})
	}
}
