package runner

import (
	"context"
	"fmt"
	"iter"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daidr/Ariadne/internal/background"
	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/local"
	"github.com/daidr/Ariadne/internal/models"
	"github.com/daidr/Ariadne/internal/settings"
	"github.com/daidr/Ariadne/internal/sources"
	"github.com/daidr/Ariadne/internal/workspaces"
	"github.com/daidr/Ariadne/sdk"
)

func TestRunnerAllowsRepeatedToolBatches(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name  string
		steps []string
	}{
		{name: "same result", steps: []string{"a", "a", "a", "a", "a", "a"}},
		{name: "alternating cycle", steps: []string{"a", "b", "a", "b", "a", "b", "a", "b", "a", "b"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			home := t.TempDir()
			repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
			if err != nil {
				t.Fatal(err)
			}
			defer repo.Close()
			project, err := repo.CreateProject(ctx, new("Test project"), core.ProjectStart{})
			if err != nil {
				t.Fatal(err)
			}
			id := project.CoordinatorID
			if _, err := repo.PostMessage(ctx, project.ID, core.MessageInput{ConversationID: id, Author: "user", Content: "Check progress"}); err != nil {
				t.Fatal(err)
			}
			turnID, err := repo.StartScheduledTurn(ctx, id, "mock")
			if err != nil || turnID == "" {
				t.Fatal(turnID, err)
			}
			store, err := settings.Open(filepath.Join(home, "config.json"))
			if err != nil {
				t.Fatal(err)
			}
			index := 0
			const name = "mock"
			info := sdk.ModelProviderInfo{Kind: name, Program: true}
			registry := models.New()
			if _, err := registry.Register(sdk.ModelProvider{Info: info, Stream: func(context.Context, map[string]any, sdk.Request) iter.Seq[sdk.Part] {
				return func(yield func(sdk.Part) bool) {
					if index < len(test.steps) {
						if !yield(sdk.Part{Type: "tool-call", Name: "probe", ID: fmt.Sprintf("call_%d", index), Arguments: fmt.Sprintf(`{"key":%q}`, test.steps[index])}) {
							return
						}
						yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
						return
					}
					yield(sdk.Part{Type: "finish", Reason: "stop"})
				}
			}}); err != nil {
				t.Fatal(err)
			}
			probe := specification("probe", "Static probe.", args{"key": field("string")}, nil, func(context.Context, args) (string, error) {
				index++
				return "Unchanged", nil
			})
			active := &turn{
				Runner:       &Runner{Repository: repo, Settings: store, Models: registry},
				id:           turnID,
				external:     []tool{probe},
				conversation: core.ConversationView{ID: id, ProjectID: project.ID, Role: "coordinator"},
			}
			if err := active.run(ctx, &settings.ResolvedModel{Provider: info, Model: name, Label: name}); err != nil || index != len(test.steps) {
				t.Fatalf("wanted %d successful batches, got %d and %v", len(test.steps), index, err)
			}
		})
	}
}

func TestRunnerAllowsRepeatedReadCommandOutput(t *testing.T) {
	t.Parallel()
	type callSpec struct {
		name string
		args string
	}
	for _, test := range []struct {
		name    string
		batches func(handle string) [][]callSpec
	}{
		{
			name: "running command polled with wait",
			batches: func(handle string) [][]callSpec {
				call := callSpec{name: "read_command_output", args: fmt.Sprintf(`{"handle":%q,"waitSeconds":0.01}`, handle)}
				return [][]callSpec{{call}, {call}, {call}, {call}, {call}, {call}}
			},
		},
		{
			name: "running command polled without wait",
			batches: func(handle string) [][]callSpec {
				call := callSpec{name: "read_command_output", args: fmt.Sprintf(`{"handle":%q}`, handle)}
				return [][]callSpec{{call}, {call}, {call}, {call}, {call}, {call}}
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			// This is a functional test of six polls. Under -race, setup and
			// persisting the seven model steps can exceed the command wait limit.
			ctx := t.Context()
			home, folder := t.TempDir(), t.TempDir()
			repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
			if err != nil {
				t.Fatal(err)
			}
			defer repo.Close()
			sourceRegistry := sources.New()
			if _, err := sourceRegistry.Register(local.DirectoryProvider(filepath.Join(home, "local"), nil, true)); err != nil {
				t.Fatal(err)
			}
			work, err := workspaces.New(workspaces.Options{Repository: repo, Sources: sourceRegistry})
			if err != nil {
				t.Fatal(err)
			}
			defer work.Close(context.Background())
			project, err := repo.CreateProject(ctx, new("Test project"), core.ProjectStart{Source: args{"kind": "local-directory", "settings": args{"path": folder}}})
			if err != nil {
				t.Fatal(err)
			}
			thread, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "Poll command"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := repo.PostMessage(ctx, project.ID, core.MessageInput{ConversationID: thread.ID, Author: "user", Content: "Run tests"}); err != nil {
				t.Fatal(err)
			}
			turnID, err := repo.StartScheduledTurn(ctx, thread.ID, "mock")
			if err != nil || turnID == "" {
				t.Fatal(turnID, err)
			}
			store, err := settings.Open(filepath.Join(home, "config.json"))
			if err != nil {
				t.Fatal(err)
			}
			finish := make(chan struct{})
			job, err := work.Background.Start(thread.ID, "go test ./...", func(ctx context.Context, _ sdk.ExecOptions) (sdk.ExecResult, error) {
				select {
				case <-finish:
					return sdk.ExecResult{ExitCode: 0}, nil
				case <-ctx.Done():
					return sdk.ExecResult{ExitCode: 130}, nil
				}
			}, background.StartOptions{})
			if err != nil {
				t.Fatal(err)
			}
			closed := false
			done := func() {
				if !closed {
					closed = true
					close(finish)
				}
			}
			defer done()
			batches := test.batches(job.ID)
			index := 0
			requests := 0
			const name = "mock"
			info := sdk.ModelProviderInfo{Kind: name, Program: true}
			registry := models.New()
			if _, err := registry.Register(sdk.ModelProvider{Info: info, Stream: func(context.Context, map[string]any, sdk.Request) iter.Seq[sdk.Part] {
				return func(yield func(sdk.Part) bool) {
					requests++
					if requests > len(batches)+1 {
						t.Fatal("runner requested another step after the stop response")
					}
					if index < len(batches) {
						batchIndex := index
						index++
						if batchIndex == len(batches)-1 {
							done()
							wait, cancel := context.WithTimeout(ctx, 10*time.Second)
							defer cancel()
							if _, err := work.Background.Wait(wait, thread.ID, job.ID); err != nil {
								t.Fatal(err)
							}
						}
						for callIndex, call := range batches[batchIndex] {
							if !yield(sdk.Part{Type: "tool-call", Name: call.name, ID: fmt.Sprintf("call_%d_%d", batchIndex, callIndex), Arguments: call.args}) {
								return
							}
						}
						yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
						return
					}
					yield(sdk.Part{Type: "finish", Reason: "stop"})
				}
			}}); err != nil {
				t.Fatal(err)
			}
			active := &turn{
				Runner:       &Runner{Repository: repo, Settings: store, Models: registry, Workspaces: work},
				id:           turnID,
				conversation: core.ConversationView{ID: thread.ID, ProjectID: project.ID, Role: "thread"},
			}
			if err := active.run(ctx, &settings.ResolvedModel{Provider: info, Model: name, Label: name}); err != nil || index != len(batches) {
				t.Fatalf("wanted %d successful batches, got %d and %v", len(batches), index, err)
			}
			entries, err := repo.ListTranscript(ctx, thread.ID, core.TranscriptOptions{})
			if err != nil {
				t.Fatal(err)
			}
			polls := 0
			for _, entry := range entries {
				if entry["kind"] != "tool" {
					continue
				}
				polls++
				want := job.ID + " is running"
				if polls == len(batches) {
					want = job.ID + " ended with exit code 0"
				}
				if entry["name"] != "read_command_output" || entry["isError"] == true || !strings.Contains(text(entry, "content"), want) {
					t.Fatalf("poll %d: want %q, got %+v", polls, want, entry)
				}
			}
			if polls != len(batches) || requests != polls+1 {
				t.Fatalf("got %d polls and %d model requests", polls, requests)
			}
		})
	}
}
