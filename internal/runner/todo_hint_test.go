package runner

import (
	"fmt"
	"iter"
	"reflect"
	"strings"
	"testing"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/sdk"
)

func runThreadToolSteps(t *testing.T, totalSteps int, pick func(step int) sdk.Part) []recordedToolResult {
	t.Helper()
	repo, store, project := openTestEnv(t)
	thread, err := repo.CreateThread(t.Context(), project.ID, core.NewThread{Title: "执行任务"})
	if err != nil {
		t.Fatal(err)
	}
	conv := core.ConversationView{ID: thread.ID, ProjectID: project.ID, Role: "thread"}
	return runToolTurn(t, repo, store, conv, nil, todoToolSteps(totalSteps, pick))
}

func todoToolSteps(totalSteps int, pick func(step int) sdk.Part) func(sdk.Request) iter.Seq[sdk.Part] {
	step := 0
	return func(_ sdk.Request) iter.Seq[sdk.Part] {
		current := step
		step++
		return func(yield func(sdk.Part) bool) {
			if current < totalSteps {
				yield(pick(current))
				yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
				return
			}
			yield(sdk.Part{Type: "finish", Reason: "stop"})
		}
	}
}

func lookMessageCall(step int) sdk.Part {
	return makeCall(fmt.Sprintf("m%d", step), "list_messages", args{"limit": step + 1})
}

func updateTodoCall(step int, status string) sdk.Part {
	return makeCall(fmt.Sprintf("t%d", step), "update_todo", args{
		"items": []args{{"label": "执行步骤", "status": status}},
	})
}

func TestThreadTodoMissingHintOnce(t *testing.T) {
	t.Parallel()
	results := runThreadToolSteps(t, todoMissingAfter+3, lookMessageCall)
	var hintedAt []int
	for i, res := range results {
		if strings.Contains(res.content, todoMissingHint) {
			hintedAt = append(hintedAt, i)
		}
		if strings.Contains(res.content, todoStaleHint) || strings.Contains(res.content, todoFinishedHint) {
			t.Fatalf("unexpected hint at index %d: %q", i, res.content)
		}
	}
	if len(hintedAt) != 1 || hintedAt[0] != todoMissingAfter-1 {
		t.Fatalf("missing hint indices = %v, want [%d]", hintedAt, todoMissingAfter-1)
	}
	if strings.Contains(results[hintedAt[0]].content, "<current_todo>") {
		t.Fatalf("missing hint with empty todo must not include <current_todo>: %q", results[hintedAt[0]].content)
	}
}

func TestThreadTodoWrittenFirstNoMissingHint(t *testing.T) {
	t.Parallel()
	results := runThreadToolSteps(t, todoMissingAfter+3, func(step int) sdk.Part {
		if step == 0 {
			return updateTodoCall(step, "doing")
		}
		return lookMessageCall(step)
	})
	for i, res := range results {
		if strings.Contains(res.content, todoMissingHint) || strings.Contains(res.content, todoFinishedHint) {
			t.Fatalf("unexpected missing/finished hint at index %d: %q", i, res.content)
		}
	}
}

func TestThreadTodoStaleHintAtTenSteps(t *testing.T) {
	t.Parallel()
	results := runThreadToolSteps(t, todoStaleAfter+4, func(step int) sdk.Part {
		if step == 0 {
			return updateTodoCall(step, "doing")
		}
		return lookMessageCall(step)
	})
	var hintedAt []int
	for i, res := range results {
		if strings.Contains(res.content, todoStaleHint) {
			hintedAt = append(hintedAt, i)
		}
		if strings.Contains(res.content, todoMissingHint) || strings.Contains(res.content, todoFinishedHint) {
			t.Fatalf("unexpected missing/finished hint at index %d: %q", i, res.content)
		}
	}
	if len(hintedAt) != 1 || hintedAt[0] != todoStaleAfter {
		t.Fatalf("stale hint indices = %v, want [%d]", hintedAt, todoStaleAfter)
	}
	if !strings.Contains(results[hintedAt[0]].content, "<current_todo>") ||
		!strings.Contains(results[hintedAt[0]].content, "- [doing] 执行步骤") {
		t.Fatalf("stale hint should include current todo items: %q", results[hintedAt[0]].content)
	}
}

func TestThreadTodoFinishedThisTurnNotStale(t *testing.T) {
	t.Parallel()
	results := runThreadToolSteps(t, todoStaleAfter+4, func(step int) sdk.Part {
		if step == 0 {
			return updateTodoCall(step, "done")
		}
		return lookMessageCall(step)
	})
	for i, res := range results {
		if strings.Contains(res.content, todoMissingHint) ||
			strings.Contains(res.content, todoFinishedHint) ||
			strings.Contains(res.content, todoStaleHint) {
			t.Fatalf("finished todo from this turn should not trigger any hint at index %d: %q", i, res.content)
		}
	}
}

func TestThreadTodoFinishedEarlierTurnReminded(t *testing.T) {
	t.Parallel()
	repo, store, project := openTestEnv(t)
	thread, err := repo.CreateThread(t.Context(), project.ID, core.NewThread{Title: "多回合任务"})
	if err != nil {
		t.Fatal(err)
	}
	conv := core.ConversationView{ID: thread.ID, ProjectID: project.ID, Role: "thread"}

	// Turn 1: write a finished todo list.
	step1 := 0
	runToolTurn(t, repo, store, conv, nil, func(_ sdk.Request) iter.Seq[sdk.Part] {
		current := step1
		step1++
		return func(yield func(sdk.Part) bool) {
			if current == 0 {
				yield(updateTodoCall(0, "done"))
				yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
				return
			}
			yield(sdk.Part{Type: "finish", Reason: "stop"})
		}
	})

	// Turn 2: work without writing a fresh todo list; step 3 gets todoFinishedHint once, never stale.
	step2 := 0
	results := runToolTurn(t, repo, store, conv, nil, func(_ sdk.Request) iter.Seq[sdk.Part] {
		current := step2
		step2++
		return func(yield func(sdk.Part) bool) {
			if current < todoStaleAfter+2 {
				yield(lookMessageCall(current))
				yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
				return
			}
			yield(sdk.Part{Type: "finish", Reason: "stop"})
		}
	})

	var hintedAt []int
	for i, res := range results {
		if strings.Contains(res.content, todoFinishedHint) {
			hintedAt = append(hintedAt, i)
		}
		if strings.Contains(res.content, todoMissingHint) || strings.Contains(res.content, todoStaleHint) {
			t.Fatalf("unexpected missing/stale hint at index %d: %q", i, res.content)
		}
	}
	if len(hintedAt) != 1 || hintedAt[0] != todoMissingAfter-1 {
		t.Fatalf("finished hint indices = %v, want [%d]", hintedAt, todoMissingAfter-1)
	}
}

func TestReviewThreadSkipsTodoHints(t *testing.T) {
	t.Parallel()
	repo, store, project := openTestEnv(t)
	author, err := repo.CreateThread(t.Context(), project.ID, core.NewThread{Title: "作者讨论串"})
	if err != nil {
		t.Fatal(err)
	}
	reviewerID := createReviewerThread(t, repo, author.ID, "评审讨论串")
	conv := core.ConversationView{ID: reviewerID, ProjectID: project.ID, Role: "thread"}

	step := 0
	results := runToolTurn(t, repo, store, conv, nil, func(_ sdk.Request) iter.Seq[sdk.Part] {
		current := step
		step++
		return func(yield func(sdk.Part) bool) {
			if current < todoStaleAfter+2 {
				yield(lookMessageCall(current))
				yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
				return
			}
			yield(sdk.Part{Type: "finish", Reason: "stop"})
		}
	})

	for i, res := range results {
		if strings.Contains(res.content, todoMissingHint) ||
			strings.Contains(res.content, todoFinishedHint) ||
			strings.Contains(res.content, todoStaleHint) {
			t.Fatalf("review thread should skip todo hints, got one at index %d: %q", i, res.content)
		}
	}
}

func runCoordinatorToolSteps(t *testing.T, totalSteps int, pick func(step int) sdk.Part) []recordedToolResult {
	t.Helper()
	repo, store, project := openTestEnv(t)
	conv := core.ConversationView{ID: project.CoordinatorID, ProjectID: project.ID, Role: "coordinator"}
	return runToolTurn(t, repo, store, conv, nil, todoToolSteps(totalSteps, pick))
}

func clearTodoCall(step int) sdk.Part {
	return makeCall(fmt.Sprintf("t%d", step), "update_todo", args{"items": []args{}})
}

func checkTodoFailure(t *testing.T, result recordedToolResult, reason string) {
	t.Helper()
	if !result.isError || strings.Contains(result.content, "Todo list updated.") {
		t.Fatalf("failed update reported success: %+v", result)
	}
	for _, want := range []string{
		reason, "No todo items were updated", "user cannot see", "previous list", "no list", "retry update_todo with the full list",
	} {
		if !strings.Contains(result.content, want) {
			t.Errorf("todo error %q missing %q", result.content, want)
		}
	}
}

func checkTodoUpdateCount(t *testing.T, repo *core.Repository, want int) {
	t.Helper()
	var got int
	if err := repo.Store.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM events WHERE type = 'todo.updated'`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("got %d todo.updated events, want %d", got, want)
	}
}

func TestCoordinatorTodoValidationFailuresKeepMissingHint(t *testing.T) {
	t.Parallel()
	repo, store, project := openTestEnv(t)
	conv := core.ConversationView{ID: project.CoordinatorID, ProjectID: project.ID, Role: "coordinator"}
	cases := []struct{ input, reason string }{
		{`{"items":[{"label":"有效项","status":"doing"},{"label":"错误项","status":"invalid"}]}`, "items[1].status"},
		{`{"items":[{"label":"任务","status":"next","detail":42}]}`, "items[0].detail"},
		{`{"items":null}`, "array of at most 100"},
		{`{"items":[null]}`, "items[0] must be an object"},
		{`{"items":[{"label":"  ","status":"next"}]}`, "items[0].label"},
		{`{"items":[{"label":"` + strings.Repeat("x", 1025) + `","status":"next"}]}`, "1024 bytes"},
		{`{`, "JSON object"},
	}
	results := runToolTurn(t, repo, store, conv, nil, todoToolSteps(len(cases), func(step int) sdk.Part {
		return sdk.Part{Type: "tool-call", ID: fmt.Sprintf("todo-%d", step), Name: "update_todo", Arguments: cases[step].input}
	}))
	checkTodoUpdateCount(t, repo, 0)
	for i, tc := range cases {
		checkTodoFailure(t, results[i], tc.reason)
		if strings.Contains(results[i].content, coordinatorTodoMissingHint) != (i == todoMissingAfter-1) {
			t.Errorf("unexpected missing hint at step %d: %q", i+1, results[i].content)
		}
	}
}

func TestThreadTodoWriteFailurePreservesListAndStaleHint(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, store, project := openTestEnv(t)
	thread, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "保存失败"})
	if err != nil {
		t.Fatal(err)
	}
	conv := core.ConversationView{ID: thread.ID, ProjectID: project.ID, Role: "thread"}
	before, err := repo.UpdateTodo(ctx, project.ID, thread.ID, []core.TodoItem{{Label: "原任务", Status: "doing"}})
	if err != nil {
		t.Fatal(err)
	}
	// Fail after the todo.updated event and the new list have both been written in the transaction.
	if _, err := repo.Store.DB().ExecContext(ctx, `CREATE TRIGGER reject_todo AFTER UPDATE ON todos
		BEGIN SELECT RAISE(ABORT, 'todo write rejected'); END`); err != nil {
		t.Fatal(err)
	}
	results := runToolTurn(t, repo, store, conv, nil, todoToolSteps(todoStaleAfter+1, func(step int) sdk.Part {
		if step == todoStaleAfter-1 {
			return updateTodoCall(step, "doing")
		}
		return lookMessageCall(step)
	}))
	failed := results[todoStaleAfter-1]
	checkTodoFailure(t, failed, "todo write rejected")
	if !strings.Contains(failed.content, todoStaleHint) || !strings.Contains(failed.content, "- [doing] 原任务") ||
		strings.Contains(results[todoStaleAfter].content, todoStaleHint) {
		t.Fatalf("expected one stale hint with the saved list: %q", failed.content)
	}
	checkTodoUpdateCount(t, repo, 1)
	after, err := repo.GetTodo(ctx, thread.ID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("failed update changed the list: before=%v after=%v err=%v", before, after, err)
	}
}

func TestThreadTodoOnlySuccessfulRetryResetsStaleHint(t *testing.T) {
	t.Parallel()
	const retry = todoMissingAfter - 1
	results := runThreadToolSteps(t, retry+todoStaleAfter+2, func(step int) sdk.Part {
		switch step {
		case retry - 1, retry + 1:
			return updateTodoCall(step, "invalid")
		case retry:
			return updateTodoCall(step, "doing")
		}
		return lookMessageCall(step)
	})
	checkTodoFailure(t, results[retry-1], "items[0].status")
	checkTodoFailure(t, results[retry+1], "items[0].status")
	if results[retry].isError || results[retry].content != "Todo list updated." {
		t.Fatalf("retry failed: %+v", results[retry])
	}
	for i, res := range results {
		if strings.Contains(res.content, todoMissingHint) || strings.Contains(res.content, todoStaleHint) != (i == retry+todoStaleAfter) {
			t.Errorf("unexpected hint at step %d: %q", i+1, res.content)
		}
	}
}

func TestCoordinatorTodoMissingHintUsesCoordinatorWording(t *testing.T) {
	t.Parallel()
	results := runCoordinatorToolSteps(t, todoMissingAfter+3, lookMessageCall)
	var hintedAt []int
	for i, res := range results {
		if strings.Contains(res.content, coordinatorTodoMissingHint) {
			hintedAt = append(hintedAt, i)
		}
		if strings.Contains(res.content, todoMissingHint) ||
			strings.Contains(res.content, todoFinishedHint) ||
			strings.Contains(res.content, todoStaleHint) ||
			strings.Contains(res.content, coordinatorTodoFinishedHint) ||
			strings.Contains(res.content, coordinatorTodoStaleHint) {
			t.Fatalf("unexpected hint at index %d: %q", i, res.content)
		}
	}
	if len(hintedAt) != 1 || hintedAt[0] != todoMissingAfter-1 {
		t.Fatalf("coordinator missing hint indices = %v, want [%d]", hintedAt, todoMissingAfter-1)
	}
}

func TestCoordinatorTodoStaleHintUsesCoordinatorWording(t *testing.T) {
	t.Parallel()
	results := runCoordinatorToolSteps(t, todoStaleAfter+4, func(step int) sdk.Part {
		if step == 0 {
			return updateTodoCall(step, "doing")
		}
		return lookMessageCall(step)
	})
	var hintedAt []int
	for i, res := range results {
		if strings.Contains(res.content, coordinatorTodoStaleHint) {
			hintedAt = append(hintedAt, i)
		}
		if strings.Contains(res.content, todoStaleHint) ||
			strings.Contains(res.content, todoMissingHint) ||
			strings.Contains(res.content, todoFinishedHint) ||
			strings.Contains(res.content, coordinatorTodoMissingHint) ||
			strings.Contains(res.content, coordinatorTodoFinishedHint) {
			t.Fatalf("unexpected hint at index %d: %q", i, res.content)
		}
	}
	if len(hintedAt) != 1 || hintedAt[0] != todoStaleAfter {
		t.Fatalf("coordinator stale hint indices = %v, want [%d]", hintedAt, todoStaleAfter)
	}
	if !strings.Contains(results[hintedAt[0]].content, "<current_todo>") ||
		!strings.Contains(results[hintedAt[0]].content, "- [doing] 执行步骤") {
		t.Fatalf("coordinator stale hint should include current todo items: %q", results[hintedAt[0]].content)
	}
}

func TestCoordinatorTodoClearedThisTurnNotReminded(t *testing.T) {
	t.Parallel()
	repo, store, project := openTestEnv(t)
	conv := core.ConversationView{ID: project.CoordinatorID, ProjectID: project.ID, Role: "coordinator"}
	if _, err := repo.UpdateTodo(t.Context(), project.ID, conv.ID, []core.TodoItem{{Label: "原任务", Status: "doing"}}); err != nil {
		t.Fatal(err)
	}
	results := runToolTurn(t, repo, store, conv, nil, todoToolSteps(todoStaleAfter+4, func(step int) sdk.Part {
		if step == 0 {
			return clearTodoCall(step)
		}
		return lookMessageCall(step)
	}))
	if results[0].isError || results[0].content != "Todo list updated." {
		t.Fatalf("clearing the list failed: %+v", results[0])
	}
	if todo, err := repo.GetTodo(t.Context(), conv.ID); err != nil || !reflect.DeepEqual(todo["items"], []any{}) {
		t.Fatalf("expected an empty list after clearing: %v, err=%v", todo, err)
	}
	for i, res := range results {
		if strings.Contains(res.content, coordinatorTodoMissingHint) ||
			strings.Contains(res.content, coordinatorTodoFinishedHint) ||
			strings.Contains(res.content, coordinatorTodoStaleHint) ||
			strings.Contains(res.content, todoMissingHint) ||
			strings.Contains(res.content, todoFinishedHint) ||
			strings.Contains(res.content, todoStaleHint) {
			t.Fatalf("cleared coordinator todo from this turn should not trigger any hint at index %d: %q", i, res.content)
		}
	}
}

func TestCoordinatorTodoFinishedEarlierTurnRemindedToDropDone(t *testing.T) {
	t.Parallel()
	repo, store, project := openTestEnv(t)
	conv := core.ConversationView{ID: project.CoordinatorID, ProjectID: project.ID, Role: "coordinator"}

	step1 := 0
	runToolTurn(t, repo, store, conv, nil, func(_ sdk.Request) iter.Seq[sdk.Part] {
		current := step1
		step1++
		return func(yield func(sdk.Part) bool) {
			if current == 0 {
				yield(updateTodoCall(0, "done"))
				yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
				return
			}
			yield(sdk.Part{Type: "finish", Reason: "stop"})
		}
	})

	step2 := 0
	results := runToolTurn(t, repo, store, conv, nil, func(_ sdk.Request) iter.Seq[sdk.Part] {
		current := step2
		step2++
		return func(yield func(sdk.Part) bool) {
			if current < todoStaleAfter+2 {
				yield(lookMessageCall(current))
				yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
				return
			}
			yield(sdk.Part{Type: "finish", Reason: "stop"})
		}
	})

	var hintedAt []int
	for i, res := range results {
		if strings.Contains(res.content, coordinatorTodoFinishedHint) {
			hintedAt = append(hintedAt, i)
		}
		if strings.Contains(res.content, todoFinishedHint) ||
			strings.Contains(res.content, todoMissingHint) ||
			strings.Contains(res.content, todoStaleHint) ||
			strings.Contains(res.content, coordinatorTodoMissingHint) ||
			strings.Contains(res.content, coordinatorTodoStaleHint) {
			t.Fatalf("unexpected hint at index %d: %q", i, res.content)
		}
	}
	if len(hintedAt) != 1 || hintedAt[0] != todoMissingAfter-1 {
		t.Fatalf("coordinator finished hint indices = %v, want [%d]", hintedAt, todoMissingAfter-1)
	}
	if !strings.Contains(results[hintedAt[0]].content, "<current_todo>") ||
		!strings.Contains(results[hintedAt[0]].content, "- [done] 执行步骤") {
		t.Fatalf("coordinator finished hint should include current todo items: %q", results[hintedAt[0]].content)
	}
}

func TestStatefulSerialToolCallbacksCountByInferenceRound(t *testing.T) {
	t.Parallel()
	t.Run("serial callbacks inside one inference round do not prematurely trigger stale hint", func(t *testing.T) {
		repo, store, project := openTestEnv(t)
		thread, err := repo.CreateThread(t.Context(), project.ID, core.NewThread{Title: "串行回调"})
		if err != nil {
			t.Fatal(err)
		}
		conv := core.ConversationView{ID: thread.ID, ProjectID: project.ID, Role: "thread"}
		// Round 0: update_todo (1 callback with usage/reasoning)
		// Rounds 1..4: 4 inference rounds, each emitting 4 serial tool callbacks
		// (only the first callback of each round carries reasoning/usage) = 16 callbacks total,
		// but only 4 real inference rounds since update_todo (< todoStaleAfter=10).
		step := 0
		results := runToolTurn(t, repo, store, conv, nil, func(_ sdk.Request) iter.Seq[sdk.Part] {
			current := step
			step++
			return func(yield func(sdk.Part) bool) {
				if current == 0 {
					ctxIn := int64(1000)
					yield(sdk.Part{Type: "reasoning", Text: "plan"})
					yield(sdk.Part{Type: "usage", ContextInput: &ctxIn})
					yield(updateTodoCall(0, "doing"))
					yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
					return
				}
				if current <= 16 {
					roundIdx := (current - 1) / 4
					callInRound := (current - 1) % 4
					if callInRound == 0 {
						ctxIn := int64(2000 + roundIdx*1000)
						yield(sdk.Part{Type: "reasoning", Text: fmt.Sprintf("round %d", roundIdx)})
						yield(sdk.Part{Type: "usage", ContextInput: &ctxIn})
					}
					yield(lookMessageCall(current))
					yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
					return
				}
				yield(sdk.Part{Type: "finish", Reason: "stop"})
			}
		})
		for i, res := range results {
			if strings.Contains(res.content, todoStaleHint) || strings.Contains(res.content, todoMissingHint) {
				t.Fatalf("unexpected todo hint at callback %d (only 4 real inference rounds elapsed): %q", i, res.content)
			}
		}
	})

	t.Run("stale hint fires on the tenth real inference round even with serial callbacks", func(t *testing.T) {
		repo, store, project := openTestEnv(t)
		thread, err := repo.CreateThread(t.Context(), project.ID, core.NewThread{Title: "多轮串行回调"})
		if err != nil {
			t.Fatal(err)
		}
		conv := core.ConversationView{ID: thread.ID, ProjectID: project.ID, Role: "thread"}
		// Callback 0: update_todo (round 0)
		// Callbacks 1..24: 12 real inference rounds, 2 serial calls each.
		// 10th real round starts at callback 1 + 9*2 = 19.
		step := 0
		results := runToolTurn(t, repo, store, conv, nil, func(_ sdk.Request) iter.Seq[sdk.Part] {
			current := step
			step++
			return func(yield func(sdk.Part) bool) {
				if current == 0 {
					ctxIn := int64(1000)
					yield(sdk.Part{Type: "usage", ContextInput: &ctxIn})
					yield(updateTodoCall(0, "doing"))
					yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
					return
				}
				if current <= 24 {
					roundIdx := (current - 1) / 2
					if (current-1)%2 == 0 {
						ctxIn := int64(2000 + roundIdx*500)
						yield(sdk.Part{Type: "usage", ContextInput: &ctxIn})
					}
					yield(lookMessageCall(current))
					yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
					return
				}
				yield(sdk.Part{Type: "finish", Reason: "stop"})
			}
		})
		var hintedAt []int
		for i, res := range results {
			if strings.Contains(res.content, todoStaleHint) {
				hintedAt = append(hintedAt, i)
			}
		}
		wantIndex := 1 + (todoStaleAfter-1)*2
		if len(hintedAt) != 1 || hintedAt[0] != wantIndex {
			t.Fatalf("stale hint indices = %v, want [%d]", hintedAt, wantIndex)
		}
	})

	t.Run("plain text on first step does not latch inference signal or disable todo hints", func(t *testing.T) {
		repo, store, project := openTestEnv(t)
		thread, err := repo.CreateThread(t.Context(), project.ID, core.NewThread{Title: "纯文本不锁存"})
		if err != nil {
			t.Fatal(err)
		}
		conv := core.ConversationView{ID: thread.ID, ProjectID: project.ID, Role: "thread"}
		step := 0
		results := runToolTurn(t, repo, store, conv, nil, func(_ sdk.Request) iter.Seq[sdk.Part] {
			current := step
			step++
			return func(yield func(sdk.Part) bool) {
				if current < todoMissingAfter+1 {
					if current == 0 {
						yield(sdk.Part{Type: "text", Text: "我先查看当前文件。"})
					}
					yield(lookMessageCall(current))
					yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
					return
				}
				yield(sdk.Part{Type: "finish", Reason: "stop"})
			}
		})
		var hintedAt []int
		for i, res := range results {
			if strings.Contains(res.content, todoMissingHint) {
				hintedAt = append(hintedAt, i)
			}
		}
		if len(hintedAt) != 1 || hintedAt[0] != todoMissingAfter-1 {
			t.Fatalf("missing hint indices = %v, want [%d]", hintedAt, todoMissingAfter-1)
		}
	})

	t.Run("settled pending usage with ContextInput=0 does not latch inference signal", func(t *testing.T) {
		repo, store, project := openTestEnv(t)
		thread, err := repo.CreateThread(t.Context(), project.ID, core.NewThread{Title: "历史结算usage不锁存"})
		if err != nil {
			t.Fatal(err)
		}
		conv := core.ConversationView{ID: thread.ID, ProjectID: project.ID, Role: "thread"}
		step := 0
		results := runToolTurn(t, repo, store, conv, nil, func(_ sdk.Request) iter.Seq[sdk.Part] {
			current := step
			step++
			return func(yield func(sdk.Part) bool) {
				if current < todoMissingAfter+1 {
					if current == 0 {
						zeroCtx := int64(0)
						in := int64(99000)
						out := int64(250)
						yield(sdk.Part{Type: "usage", Input: &in, Output: &out, ContextInput: &zeroCtx})
					}
					yield(lookMessageCall(current))
					yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
					return
				}
				yield(sdk.Part{Type: "finish", Reason: "stop"})
			}
		})
		var hintedAt []int
		for i, res := range results {
			if strings.Contains(res.content, todoMissingHint) {
				hintedAt = append(hintedAt, i)
			}
		}
		if len(hintedAt) != 1 || hintedAt[0] != todoMissingAfter-1 {
			t.Fatalf("missing hint indices = %v, want [%d]", hintedAt, todoMissingAfter-1)
		}
	})
}
