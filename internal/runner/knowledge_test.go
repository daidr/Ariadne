package runner

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/models"
	"github.com/daidr/Ariadne/internal/settings"
	"github.com/daidr/Ariadne/sdk"
)

func knowledgeRunner(t *testing.T, now *time.Time, respond func(sdk.Request) string) (*Runner, core.ProjectView) {
	t.Helper()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:", Now: func() time.Time { return *now }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	store, err := settings.Open(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	r := Runner{Models: models.New(), Settings: store, Repository: repo}
	p, err := repo.CreateProject(ctx, new("Decisions"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.Models.Register(sdk.ModelProvider{Info: sdk.ModelProviderInfo{Kind: "mock", Program: true}, Stream: func(_ context.Context, _ map[string]any, req sdk.Request) iter.Seq[sdk.Part] {
		response := respond(req)
		return func(yield func(sdk.Part) bool) {
			yield(sdk.Part{Type: "usage", Input: new(int64(142)), Output: new(int64(35)), Cached: new(int64(62))})
			yield(sdk.Part{Type: "text", Text: response})
			yield(sdk.Part{Type: "finish", Reason: "stop"})
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.UpdateModels(settings.Object{"providers": []any{settings.Object{"id": "provider", "kind": "mock", "name": "Test", "settings": settings.Object{}}}, "models": []any{settings.Object{"id": "model", "provider": "provider", "model": "project-model"}}, "roles": settings.Object{"thread": settings.Object{"model": "model"}, "coordinator": settings.Object{"model": "model"}}}, r.Models.Kinds()); err != nil {
		t.Fatal(err)
	}
	return &r, p
}

func TestKnowledgeModelEvidence(t *testing.T) {
	ctx := t.Context()
	var seen sdk.Request
	var response string
	now := time.Now()
	r, p := knowledgeRunner(t, &now, func(req sdk.Request) string { seen = req; return response })
	repo := r.Repository
	post := func(author, body string) {
		t.Helper()
		if _, err := repo.PostMessage(ctx, p.ID, core.MessageInput{ConversationID: p.CoordinatorID, Author: author, Content: body}); err != nil {
			t.Fatal(err)
		}
	}
	post("user", "before opt-in")
	if err := repo.ChangeKnowledge(ctx, p.ID, core.KnowledgeChange{Action: "configure", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	post("coordinator", "Option two: use SQLite.")
	post("user", "Confirmed: option two for offline mode.")
	batch, err := repo.NextKnowledgeBatch(ctx)
	if err != nil || len(batch.Inputs) != 2 || batch.Inputs[0].Author != "user" || batch.Inputs[1].Author != "coordinator" {
		t.Fatal(batch, err)
	}
	response = fmt.Sprintf(`{"facts":[{"title":"Offline database","topic":"Storage","body":"Offline mode uses SQLite.","evidence":[{"seq":%d,"quote":"option two for offline mode"},{"seq":%d,"quote":"Option two: use SQLite."}]},{"body":"Unsupported","evidence":[{"seq":%d,"quote":"made up"}]},{"body":"Proposal","evidence":[{"seq":%d,"quote":"SQLite"}]}]}`, batch.Inputs[0].Seq, batch.Inputs[1].Seq, batch.Inputs[0].Seq, batch.Inputs[1].Seq)
	// The coordinator can be in the middle of an unrelated turn when the
	// background extraction finishes. It must not own the usage sample.
	if _, err := repo.StartTurn(ctx, p.CoordinatorID, "unrelated-model"); err != nil {
		t.Fatal(err)
	}
	if err := r.extractKnowledge(ctx, batch); err != nil {
		t.Fatal(err)
	}
	if len(seen.Tools) != 0 || seen.Conversation != "" || len(seen.Messages) != 2 || strings.Contains(fmt.Sprint(seen.Messages), "before opt-in") || seen.Model != "project-model" {
		t.Fatal(seen)
	}
	checkUsage := func() {
		t.Helper()
		q := core.UsageQuery{Group: "model", ProjectID: p.ID, Bounds: []int64{now.Add(-time.Hour).UnixMilli(), now.Add(time.Hour).UnixMilli()}}
		report, err := repo.GetUsage(ctx, q)
		if err != nil || len(report.Groups) != 1 || report.Groups[0].Key != "project-model" || report.Summary.Input != 142 || report.Summary.Output != 35 || report.Summary.Cached != 62 || report.Summary.Count != 1 || report.Summary.Trace != nil || report.Summary.Compactions != 0 {
			t.Fatal(report, err)
		}
	}
	checkUsage()
	if err := repo.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	checkUsage()
	rows, err := repo.ListKnowledge(ctx, p.ID, "", 0)
	if err != nil || len(rows) != 1 || len(rows[0].Evidence) != 2 || rows[0].Body != "Offline mode uses SQLite." {
		t.Fatal(rows, err)
	}
	if next, err := repo.NextKnowledgeBatch(ctx); err != nil || len(next.Inputs) > 0 {
		t.Fatal(next, err)
	}
}

type knowledgeTracker struct {
	issue func(context.Context, int) (sdk.IssueDetail, error)
}

func (k knowledgeTracker) Tracker(context.Context, string) (*sdk.TrackerCapability, error) {
	return &sdk.TrackerCapability{Issue: k.issue}, nil
}
func (knowledgeTracker) RepoForThread(context.Context, core.ThreadView) (*sdk.RepoCapability, error) {
	return nil, nil
}

func TestKnowledgeTrackerBeforeModel(t *testing.T) {
	for _, scenario := range []string{"disable-reenable", "unlink", "retry", "forgotten-recent"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			var calls []sdk.Request
			now := time.Now()
			r, p := knowledgeRunner(t, &now, func(req sdk.Request) string { calls = append(calls, req); return `{"facts":[]}` })
			repo := r.Repository
			change := func(c core.KnowledgeChange) {
				t.Helper()
				if err := repo.ChangeKnowledge(ctx, p.ID, c); err != nil {
					t.Fatal(err)
				}
			}
			enable := core.KnowledgeChange{Action: "configure", Enabled: true}
			change(enable)
			if scenario == "forgotten-recent" {
				if _, err := repo.PostMessage(ctx, p.ID, core.MessageInput{ConversationID: p.CoordinatorID, Author: "user", Content: "Old decision"}); err != nil {
					t.Fatal(err)
				}
				old, err := repo.NextKnowledgeBatch(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if err := repo.FinishKnowledgeBatch(ctx, old, []core.KnowledgeFact{{Body: "Old decision", Evidence: []core.KnowledgeQuote{{Seq: old.Inputs[0].Seq, Quote: "Old decision"}}}}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := repo.RevisePlan(ctx, p.ID, core.PlanRevision{Author: "user", Reason: "set up", Ops: []map[string]any{{"op": "add", "id": "n", "kind": "task", "title": "Test", "description": "", "acceptance": ""}}}); err != nil {
				t.Fatal(err)
			}
			issue := core.LinkedIssue{Tracker: "github", Number: 5, Title: "Tracker", URL: "https://example.org/issues/5"}
			if _, err := repo.LinkIssue(ctx, p.ID, "n", issue, "user"); err != nil {
				t.Fatal(err)
			}
			batch, err := repo.NextKnowledgeBatch(ctx)
			if err != nil || len(batch.Inputs) == 0 {
				t.Fatal(batch, err)
			}
			if scenario == "retry" {
				// A project can opt in before the user configures a model. This
				// delay must not spend the retry for the tracker's first 503.
				configured := r.Settings
				empty, err := settings.Open(filepath.Join(t.TempDir(), "unconfigured.json"))
				if err != nil {
					t.Fatal(err)
				}
				r.Settings = empty
				err = r.extractKnowledge(ctx, batch)
				if err == nil || errors.Is(err, errKnowledgeCall) || len(calls) != 0 {
					t.Fatalf("expected no provider call, got %v, %d calls", err, len(calls))
				}
				if err := repo.DelayKnowledgeBatch(ctx, batch, errors.Is(err, errKnowledgeCall)); err != nil {
					t.Fatal(err)
				}
				if next, err := repo.NextKnowledgeBatch(ctx); err != nil || len(next.Inputs) != 0 {
					t.Fatal(next, err)
				}
				now = now.Add(11 * time.Minute)
				r.Settings = configured
				batch, err = repo.NextKnowledgeBatch(ctx)
				if err != nil || len(batch.Inputs) == 0 {
					t.Fatal(batch, err)
				}
			}
			started, release := make(chan struct{}), make(chan struct{})
			attempts := 0
			tracker := knowledgeTracker{issue: func(ctx context.Context, n int) (sdk.IssueDetail, error) {
				attempts++
				if attempts == 1 {
					close(started)
					select {
					case <-ctx.Done():
						return sdk.IssueDetail{}, ctx.Err()
					case <-release:
					}
					if scenario == "retry" {
						return sdk.IssueDetail{}, errors.New("HTTP 503")
					}
				}
				return sdk.IssueDetail{IssueSummary: sdk.IssueSummary{URL: issue.URL}, Body: "Verified body", Recent: []sdk.IssueComment{{Body: "Verified comment"}}}, nil
			}}
			done := make(chan error, 1)
			go func() { done <- r.extractWithSources(ctx, batch, tracker) }()
			select {
			case <-started:
			case err := <-done:
				t.Fatalf("tracker skipped: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("tracker never started")
			}
			switch scenario {
			case "disable-reenable":
				change(core.KnowledgeChange{Action: "configure"})
				change(enable)
			case "unlink":
				if _, err := repo.UnlinkIssue(ctx, p.ID, "n", issue.Tracker, issue.Number, "user"); err != nil {
					t.Fatal(err)
				}
			case "forgotten-recent":
				rows, err := repo.ListKnowledge(ctx, p.ID, "", 0)
				if err != nil || len(rows) != 1 {
					t.Fatal(rows, err)
				}
				change(core.KnowledgeChange{Action: "forget", ID: rows[0].ID, Revision: rows[0].Revision})
			}
			close(release)
			err = <-done
			if scenario == "retry" {
				if !errors.Is(err, errKnowledgeCall) || len(calls) != 0 {
					t.Fatal(err, calls)
				}
				if err := repo.DelayKnowledgeBatch(ctx, batch, true); err != nil {
					t.Fatal(err)
				}
				if next, err := repo.NextKnowledgeBatch(ctx); err != nil || len(next.Inputs) != 0 {
					t.Fatal(next, err)
				}
				now = now.Add(11 * time.Minute)
				next, err := repo.NextKnowledgeBatch(ctx)
				if err != nil || len(next.Inputs) == 0 {
					t.Fatal(next, err)
				}
				if err := r.extractWithSources(ctx, next, tracker); err != nil {
					t.Fatal(err)
				}
				if attempts != 2 {
					t.Fatalf("expected exactly two tracker reads, got %d", attempts)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if scenario == "unlink" || scenario == "disable-reenable" {
				if len(calls) != 0 {
					t.Fatal("sent withdrawn input")
				}
				return
			}
			if len(calls) != 1 {
				t.Fatal(calls)
			}
			payload := fmt.Sprint(calls[0].Messages)
			if strings.Contains(payload, "Old decision") || !strings.Contains(payload, "Verified body") || !strings.Contains(payload, "Verified comment") {
				t.Fatal(payload)
			}
		})
	}
}
