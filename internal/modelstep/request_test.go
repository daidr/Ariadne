package modelstep

import (
	"context"
	"errors"
	"iter"
	"strings"
	"testing"
	"time"

	"github.com/daidr/Ariadne/sdk"
)

func scripted(scripts ...[]sdk.Part) sdk.ModelProvider {
	next := 0
	return sdk.ModelProvider{Stream: func(ctx context.Context, _ map[string]any, _ sdk.Request) iter.Seq[sdk.Part] {
		return func(yield func(sdk.Part) bool) {
			at := min(next, len(scripts)-1)
			next++
			for _, part := range scripts[at] {
				if ctx.Err() != nil || !yield(part) {
					return
				}
			}
		}
	}}
}
func TestRetryDropsFailedOutputAndKeepsFinalUsage(t *testing.T) {
	provider := scripted(
		[]sdk.Part{{Type: "text", Text: "discard me"}, {Type: "tool-input", Name: "send_message", Arguments: `{"content":"preview`}, {Type: "finish", Reason: "error", Error: "busy", Busy: true, Retryable: true, RetryAfterMS: new(int64(0))}},
		[]sdk.Part{{Type: "reasoning", Text: "thinking", StartedAt: 150}, {Type: "text", Text: "answer"}, {Type: "tool-call", ID: "call", Name: "read_file", Arguments: "{}"}, {Type: "usage", Input: new(int64(100)), Output: new(int64(10)), ContextInput: new(int64(0)), Cached: new(int64(20)), CostUSD: new(float64(0))}, {Type: "finish", Reason: "tool-calls"}},
	)
	retries, inputs, resets := []Retry{}, 0, 0
	var nowCalls int
	now := func() time.Time {
		nowCalls++
		if nowCalls <= 2 {
			return time.UnixMilli(100)
		}
		return time.UnixMilli(200)
	}
	result, err := Request(t.Context(), provider, nil, sdk.Request{}, Options{Now: now, OnRetry: func(retry Retry) error { retries = append(retries, retry); return nil }, OnInput: func(*int, string, string) { inputs++ }, Reset: func() { resets++; nowCalls = 0 }})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "answer" || len(result.ToolCalls) != 1 || result.Timing.StartedAt != 100 || result.Timing.FirstOutputAt == nil || *result.Timing.FirstOutputAt != 150 {
		t.Fatal("wrong final attempt", result)
	}
	if len(retries) != 1 || retries[0].Attempt != 1 || retries[0].DelayMS != 0 || inputs != 1 || resets != 1 {
		t.Fatal("retry callbacks", retries, inputs, resets)
	}
	if result.Usage == nil || result.Usage.Cached == nil || *result.Usage.Cached != 20 || result.Usage.Cost == nil || result.Usage.Cost.Amount != 0 || result.Usage.ContextInput == nil {
		t.Fatal("usage lost", result.Usage)
	}
}
func TestOnlyBusyFailureAllowsFallbackAndImagesAreLocalized(t *testing.T) {
	for _, busy := range []bool{false, true} {
		provider := scripted([]sdk.Part{{Type: "finish", Reason: "error", Error: strings.Repeat("detail", 200), Busy: busy, Retryable: true}})
		result, err := Request(t.Context(), provider, nil, sdk.Request{Messages: []sdk.Message{{Role: "user", Images: []sdk.Image{{MIME: "image/png"}}}}}, Options{Retries: new(0)})
		var failure *Failure
		if result != nil || !errors.As(err, &failure) || failure.Localized.Key != "error.modelRequestImages" || (failure.Exhausted != nil) != busy {
			t.Fatal("wrong terminal error", err)
		}
		if len(failure.Localized.Params["detail"].(string)) != 500 {
			t.Fatal("error detail not bounded")
		}
	}
}
func TestLengthLimitDropsIncompleteCallAndRetractsPreview(t *testing.T) {
	provider := scripted([]sdk.Part{{Type: "tool-call", ID: "good", Name: "read_file", Arguments: "{}"}, {Type: "tool-call", ID: "cut", Name: "write_file", Arguments: "{"}, {Type: "finish", Reason: "length"}})
	resets := 0
	result, err := Request(t.Context(), provider, nil, sdk.Request{}, Options{Reset: func() { resets++ }})
	if err != nil || !result.Cut || len(result.ToolCalls) != 1 || result.ToolCalls[0].ID != "good" || resets != 1 {
		t.Fatal("incomplete call retained", result, err)
	}
	all := result.ToolCalls[:cap(result.ToolCalls)]
	if len(all) > 1 && all[1].Arguments != "" {
		t.Fatal("removed arguments still retained")
	}
}
func TestWatchdogCancelsEachSilentAttemptAndCancellationStopsRetryWait(t *testing.T) {
	started, stopped := 0, 0
	provider := sdk.ModelProvider{Stream: func(ctx context.Context, _ map[string]any, _ sdk.Request) iter.Seq[sdk.Part] {
		return func(func(sdk.Part) bool) { started++; defer func() { stopped++ }(); <-ctx.Done() }
	}}
	retries := 0
	_, err := Request(t.Context(), provider, nil, sdk.Request{}, Options{Retries: new(1), BaseDelay: new(time.Duration(0)), Timeout: 20 * time.Millisecond, OnRetry: func(Retry) error { retries++; return nil }})
	var failure *Failure
	if !errors.As(err, &failure) || started != 2 || stopped != 2 || retries != 1 || failure.Exhausted != nil {
		t.Fatal("silent request retained", err, started, stopped, retries)
	}
	ctx, cancel := context.WithCancel(t.Context())
	provider = scripted([]sdk.Part{{Type: "finish", Reason: "error", Error: "busy", Retryable: true, Busy: true, RetryAfterMS: new(int64(60000))}})
	_, err = Request(ctx, provider, nil, sdk.Request{}, Options{OnRetry: func(Retry) error { cancel(); return nil }})
	if !errors.Is(err, context.Canceled) {
		t.Fatal("retry wait ignored cancellation", err)
	}
}
func TestActivityExtendsWatchdogAndFinishedRequestStopsTimer(t *testing.T) {
	var retained context.Context
	provider := sdk.ModelProvider{Stream: func(ctx context.Context, _ map[string]any, _ sdk.Request) iter.Seq[sdk.Part] {
		retained = ctx
		return func(yield func(sdk.Part) bool) {
			for range 5 {
				timer := time.NewTimer(15 * time.Millisecond)
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
				if !yield(sdk.Part{Type: "text", Text: "x"}) {
					return
				}
			}
		}
	}}
	result, err := Request(t.Context(), provider, nil, sdk.Request{}, Options{Timeout: 80 * time.Millisecond})
	if err != nil || result.Text != "xxxxx" {
		t.Fatal("active stream timed out", err)
	}
	if retained.Err() == nil || errors.Is(context.Cause(retained), errSilent) {
		t.Fatal("attempt lifetime not closed after completion")
	}
}
func TestResponseCapsStopProducerAndPanicIsContained(t *testing.T) {
	for _, part := range []sdk.Part{{Type: "text", Text: "12345"}, {Type: "reasoning", Text: ""}, {Type: "tool-call", ID: "a", Name: "tool", Arguments: "{}"}} {
		count := 0
		provider := sdk.ModelProvider{Stream: func(ctx context.Context, _ map[string]any, _ sdk.Request) iter.Seq[sdk.Part] {
			return func(yield func(sdk.Part) bool) {
				for {
					count++
					if ctx.Err() != nil || !yield(part) {
						return
					}
				}
			}
		}}
		_, err := Request(t.Context(), provider, nil, sdk.Request{}, Options{MaxOutputBytes: 20})
		if err == nil || count > maxBlocks+1 {
			t.Fatal("unbounded model response", err, count)
		}
	}
	provider := sdk.ModelProvider{Stream: func(context.Context, map[string]any, sdk.Request) iter.Seq[sdk.Part] { panic("provider failed") }}
	if _, err := Request(t.Context(), provider, nil, sdk.Request{}, Options{}); err == nil {
		t.Fatal("provider panic escaped")
	}
}
func TestUsageCacheCoverage(t *testing.T) {
	missing := UsageOf(sdk.Part{Input: new(int64(10))})
	zero := UsageOf(sdk.Part{Input: new(int64(10)), Cached: new(int64(0)), CacheWrite: new(int64(0))})
	if missing.Cached != nil || missing.CacheWrite != nil || zero.Cached == nil || zero.CacheWrite == nil || *zero.Cached != 0 || *zero.CacheWrite != 0 {
		t.Fatalf("missing=%+v, zero=%+v", missing, zero)
	}
}

func TestUsageAndCostPreserveReportedCostAndCountCachedTokens(t *testing.T) {
	usage := UsageOf(sdk.Part{Input: new(int64(100)), Output: new(int64(20)), Cached: new(int64(40)), CacheWrite: new(int64(10)), ContextInput: new(int64(0)), Reasoning: new(int64(0))})
	price := &sdk.ModelPrice{Currency: "CNY", Input: 2, Output: 4, CacheRead: new(.5), CacheWrite: new(float64(3))}
	priced := WithCost(usage, price)
	if priced.Cost.Amount != .00023 || priced.Cost.Currency != "CNY" || usage.Cost != nil || usage.Reasoning != nil {
		t.Fatal("wrong estimated usage", priced, usage)
	}
	if WithCost(priced, price) != priced || WithCost(nil, price) != nil || WithCost(usage, nil) != usage {
		t.Fatal("reported or missing price changed")
	}
}

func TestProgressAbortedOnSilenceAndCancellation(t *testing.T) {
	// 1. Silence watchdog timeout mid-stream must emit Aborted=true and never Done=true.
	silentProvider := sdk.ModelProvider{Stream: func(ctx context.Context, _ map[string]any, _ sdk.Request) iter.Seq[sdk.Part] {
		return func(yield func(sdk.Part) bool) {
			if !yield(sdk.Part{Type: "text", Text: "partial output before hang"}) {
				return
			}
			<-ctx.Done()
		}
	}}
	var silentEvents []Progress
	_, err := Request(t.Context(), silentProvider, nil, sdk.Request{}, Options{
		Retries: new(0),
		Timeout: 25 * time.Millisecond,
		OnProgress: func(p Progress) {
			silentEvents = append(silentEvents, p)
		},
	})
	if err == nil {
		t.Fatal("expected silence timeout error")
	}
	var sawDone, sawAborted bool
	for _, ev := range silentEvents {
		if ev.Done {
			sawDone = true
		}
		if ev.Aborted {
			sawAborted = true
		}
	}
	if sawDone || !sawAborted {
		t.Fatalf("expected Aborted=true and Done=false on silence timeout, got done=%v aborted=%v events=%+v", sawDone, sawAborted, silentEvents)
	}

	// 2. External context cancellation mid-stream must emit Aborted=true and never Done=true.
	ctx, cancel := context.WithCancel(t.Context())
	cancelProvider := sdk.ModelProvider{Stream: func(streamCtx context.Context, _ map[string]any, _ sdk.Request) iter.Seq[sdk.Part] {
		return func(yield func(sdk.Part) bool) {
			if !yield(sdk.Part{Type: "text", Text: "partial before cancel"}) {
				return
			}
			cancel()
			<-streamCtx.Done()
		}
	}}
	var cancelEvents []Progress
	_, err = Request(ctx, cancelProvider, nil, sdk.Request{}, Options{
		Retries: new(0),
		OnProgress: func(p Progress) {
			cancelEvents = append(cancelEvents, p)
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	sawDone, sawAborted = false, false
	for _, ev := range cancelEvents {
		if ev.Done {
			sawDone = true
		}
		if ev.Aborted {
			sawAborted = true
		}
	}
	if sawDone || !sawAborted {
		t.Fatalf("expected Aborted=true and Done=false on cancellation, got done=%v aborted=%v events=%+v", sawDone, sawAborted, cancelEvents)
	}
}

func TestTimingRequestStartOutputStartFinishedAtAndStepOutput(t *testing.T) {
	t.Run("request-start, output-start, finishedAt and StepOutput propagate accurately", func(t *testing.T) {
		var nowMs int64 = 1000
		now := func() time.Time { return time.UnixMilli(nowMs) }
		provider := sdk.ModelProvider{Stream: func(_ context.Context, _ map[string]any, _ sdk.Request) iter.Seq[sdk.Part] {
			return func(yield func(sdk.Part) bool) {
				// Simulate 500ms cold startup before actual prompt delivery.
				nowMs = 1500
				if !yield(sdk.Part{Type: "request-start", StartedAt: 1500}) {
					return
				}
				// Stale pre-start output-start must be ignored.
				if !yield(sdk.Part{Type: "output-start", StartedAt: 1400}) {
					return
				}
				// Thinking starts 300ms after delivery.
				nowMs = 1800
				if !yield(sdk.Part{Type: "output-start", StartedAt: 1800}) {
					return
				}
				// Late request-start after first output must not shift StartedAt.
				nowMs = 1900
				if !yield(sdk.Part{Type: "request-start", StartedAt: 1900}) {
					return
				}
				nowMs = 2300
				if !yield(sdk.Part{Type: "text", Text: "final answer"}) {
					return
				}
				// Simulate 100ms quiet/post-output wait; finish carries FinishedAt=2300.
				nowMs = 2400
				if !yield(sdk.Part{Type: "usage", Input: new(int64(500)), Output: new(int64(280)), StepOutput: new(int64(80))}) {
					return
				}
				yield(sdk.Part{Type: "finish", Reason: "stop", FinishedAt: 2300})
			}
		}}
		var doneProgress *Progress
		res, err := Request(t.Context(), provider, nil, sdk.Request{}, Options{
			Retries: new(0),
			Now:     now,
			OnProgress: func(p Progress) {
				if p.Done {
					cp := p
					doneProgress = &cp
				}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.Timing.StartedAt != 1500 {
			t.Fatalf("StartedAt = %d, want 1500", res.Timing.StartedAt)
		}
		if res.Timing.FirstOutputAt == nil || *res.Timing.FirstOutputAt != 1800 {
			t.Fatalf("FirstOutputAt = %v, want 1800", res.Timing.FirstOutputAt)
		}
		if res.Timing.FinishedAt == nil || *res.Timing.FinishedAt != 2300 {
			t.Fatalf("FinishedAt = %v, want 2300", res.Timing.FinishedAt)
		}
		if res.Usage == nil || res.Usage.Output != 280 || res.Usage.StepOutput == nil || *res.Usage.StepOutput != 80 {
			t.Fatalf("Usage = %+v, want Output=280 StepOutput=80", res.Usage)
		}
		if doneProgress == nil || doneProgress.Now != 2300 || doneProgress.StartedAt != 1500 || doneProgress.FirstOutputAt == nil || *doneProgress.FirstOutputAt != 1800 {
			t.Fatalf("doneProgress = %+v", doneProgress)
		}
	})

	t.Run("unstreamed tool-call without StartedAt does not fabricate FirstOutputAt", func(t *testing.T) {
		var nowMs int64 = 1000
		provider := sdk.ModelProvider{Stream: func(_ context.Context, _ map[string]any, _ sdk.Request) iter.Seq[sdk.Part] {
			return func(yield func(sdk.Part) bool) {
				nowMs = 1900
				if !yield(sdk.Part{Type: "tool-call", ID: "c1", Name: "lookup", Arguments: `{"q":"a"}`}) {
					return
				}
				yield(sdk.Part{Type: "finish", Reason: "tool-calls", FinishedAt: 1900})
			}
		}}
		res, err := Request(t.Context(), provider, nil, sdk.Request{}, Options{
			Retries: new(0),
			Now:     func() time.Time { return time.UnixMilli(nowMs) },
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.Timing.FirstOutputAt != nil {
			t.Fatalf("expected nil FirstOutputAt for unstreamed tool-call, got %d", *res.Timing.FirstOutputAt)
		}
	})

	t.Run("streamed tool-input and tool-call with StartedAt record TTFT at first delta", func(t *testing.T) {
		var nowMs int64 = 1000
		provider := sdk.ModelProvider{Stream: func(_ context.Context, _ map[string]any, _ sdk.Request) iter.Seq[sdk.Part] {
			return func(yield func(sdk.Part) bool) {
				idx := 0
				nowMs = 1350
				if !yield(sdk.Part{Type: "tool-input", Call: &idx, Name: "lookup", Arguments: `{"q":`, StartedAt: 1300}) {
					return
				}
				nowMs = 1900
				if !yield(sdk.Part{Type: "tool-call", ID: "c1", Name: "lookup", Arguments: `{"q":"a"}`, StartedAt: 1300}) {
					return
				}
				yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
			}
		}}
		res, err := Request(t.Context(), provider, nil, sdk.Request{}, Options{
			Retries: new(0),
			Now:     func() time.Time { return time.UnixMilli(nowMs) },
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.Timing.FirstOutputAt == nil || *res.Timing.FirstOutputAt != 1300 {
			t.Fatalf("FirstOutputAt = %v, want 1300", res.Timing.FirstOutputAt)
		}
	})

	t.Run("stale pre-delivery reasoning earlier than StartedAt does not poison FirstOutputAt", func(t *testing.T) {
		var nowMs int64 = 2000
		provider := sdk.ModelProvider{Stream: func(_ context.Context, _ map[string]any, _ sdk.Request) iter.Seq[sdk.Part] {
			return func(yield func(sdk.Part) bool) {
				if !yield(sdk.Part{Type: "request-start", StartedAt: 2000}) {
					return
				}
				// Stale reasoning from previous step (StartedAt=1500 < 2000).
				if !yield(sdk.Part{Type: "reasoning", Text: "previous step thought", StartedAt: 1500}) {
					return
				}
				// Real output for this step starts at 2300.
				nowMs = 2300
				if !yield(sdk.Part{Type: "output-start", StartedAt: 2300}) {
					return
				}
				nowMs = 2800
				if !yield(sdk.Part{Type: "text", Text: "hello world"}) {
					return
				}
				yield(sdk.Part{Type: "finish", Reason: "stop", FinishedAt: 2800})
			}
		}}
		var doneProgress *Progress
		res, err := Request(t.Context(), provider, nil, sdk.Request{}, Options{
			Retries: new(0),
			Now:     func() time.Time { return time.UnixMilli(nowMs) },
			OnProgress: func(p Progress) {
				if p.Done {
					cp := p
					doneProgress = &cp
				}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Reasoning) != 1 || res.Reasoning[0].Text != "previous step thought" {
			t.Fatalf("reasoning content should be preserved, got %+v", res.Reasoning)
		}
		if res.Timing.FirstOutputAt == nil || *res.Timing.FirstOutputAt != 2300 {
			t.Fatalf("FirstOutputAt = %v, want 2300 (stale reasoning must not poison TTFT)", res.Timing.FirstOutputAt)
		}
		wantEst := EstimateTextTokens("hello world")
		if doneProgress == nil || doneProgress.TotalEstTokens != wantEst {
			t.Fatalf("TotalEstTokens = %+v, want %v (stale reasoning must not inflate step estimate)", doneProgress, wantEst)
		}
	})
}

func TestSummariseClearsOnProgress(t *testing.T) {
	provider := scripted([]sdk.Part{
		{Type: "text", Text: "compacted summary"},
		{Type: "usage", Input: new(int64(100)), Output: new(int64(20))},
		{Type: "finish", Reason: "stop"},
	})
	called := 0
	sum, err := Summarise(t.Context(), provider, nil, sdk.Request{Conversation: "conv-1"}, Options{
		OnProgress: func(Progress) { called++ },
	})
	if err != nil || !sum.OK {
		t.Fatalf("Summarise failed: err=%v sum=%+v", err, sum)
	}
	if called != 0 {
		t.Fatalf("Summarise invoked OnProgress %d times, want 0", called)
	}
}
