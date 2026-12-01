package statusbar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/eventstore"
	"github.com/daidr/Ariadne/internal/modelstep"
	"github.com/daidr/Ariadne/internal/realtime"
	"github.com/daidr/Ariadne/internal/settings"
	"github.com/daidr/Ariadne/sdk"
)

func TestSanitizePluginItems(t *testing.T) {
	t.Parallel()

	longText := strings.Repeat("A", 60)
	raw := []sdk.StatusBarItem{
		{
			ID:      "first",
			Text:    "  line1\nline2\t" + longText,
			Tone:    "invalid-tone",
			Icon:    "not-an-icon",
			Align:   "center",
			Tooltip: "tip\nwith\nlines",
			Detail: &sdk.StatusBarDetail{
				Title: "Detail\nTitle",
				Rows: []sdk.StatusBarDetailRow{
					{Label: "Quota", Value: "80%", Tone: "warning"},
					{Label: "BadTone", Value: "1", Tone: "weird"},
				},
			},
			Action: &sdk.StatusBarAction{Kind: "open_pr", Value: "javascript:alert(1)"},
		},
		{
			ID:     "first",
			Text:   "duplicate id",
			Tone:   "success",
			Icon:   "bolt",
			Align:  "right",
			Action: &sdk.StatusBarAction{Kind: "open_pr", Value: "https://github.com/daidr/Ariadne/pull/1"},
		},
		{ID: "empty", Text: "   \n\t  "},
		{ID: "third", Text: "three", Tone: "primary", Icon: "gauge", Action: &sdk.StatusBarAction{Kind: "copy", Value: "hello"}},
		{ID: "fourth", Text: "four"},
		{ID: "fifth", Text: "five should be dropped"},
	}

	got := SanitizePluginItems("quota", "left", raw)
	// Raw index 0..3 are inspected (maxPluginRenderItems=4); index 2 has empty text and is skipped, leaving 3 items.
	if len(got) != 3 {
		t.Fatalf("expected 3 sanitized items, got %d: %+v", len(got), got)
	}
	if got[0].ID != "plugin:quota:first" {
		t.Fatalf("unexpected first id: %q", got[0].ID)
	}
	if strings.ContainsAny(got[0].Text, "\n\t") || len([]rune(got[0].Text)) > maxItemTextRunes {
		t.Fatalf("text not sanitized: %q", got[0].Text)
	}
	if got[0].Tone != "neutral" || got[0].Icon != "" || got[0].Align != "left" {
		t.Fatalf("unexpected defaults: tone=%q icon=%q align=%q", got[0].Tone, got[0].Icon, got[0].Align)
	}
	if got[0].Action != nil {
		t.Fatalf("expected javascript: URL action to be stripped, got %+v", got[0].Action)
	}
	if got[0].Detail == nil || len(got[0].Detail.Rows) != 2 || got[0].Detail.Rows[1].Tone != "" {
		t.Fatalf("unexpected detail: %+v", got[0].Detail)
	}
	if got[1].ID != "plugin:quota:first:2" || got[1].Action == nil || got[1].Action.Kind != "open_pr" {
		t.Fatalf("unexpected second item: %+v", got[1])
	}
	if got[2].ID != "plugin:quota:third" || got[2].Action == nil || got[2].Action.Value != "hello" {
		t.Fatalf("unexpected third item: %+v", got[2])
	}
}

func TestRegistryNetworkBoundsAndLifecycle(t *testing.T) {
	t.Parallel()

	reg := NewRegistry()
	var changes atomic.Int32
	reg.OnChange(func() { changes.Add(1) })

	remove, err := reg.Register(sdk.StatusBarProvider{
		Kind:           "remote-quota",
		Title:          sdk.LocalizedText{"en": "Remote Quota"},
		UsesNetwork:    true,
		MinIntervalSec: 3, // Below 15s floor; host must clamp to 15.
		Settings: sdk.SettingsSchema{
			Properties: map[string]sdk.SettingField{
				"apiKey": {Type: "string", Secret: true},
			},
			Required: []string{"apiKey"},
		},
		Render: func(context.Context, sdk.StatusBarContext, map[string]any) ([]sdk.StatusBarItem, error) {
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if changes.Load() != 1 {
		t.Fatalf("expected OnChange once, got %d", changes.Load())
	}

	kinds := reg.Kinds()
	if len(kinds) != 1 || kinds[0].MinIntervalSec != MinNetworkIntervalSec {
		t.Fatalf("expected MinIntervalSec clamped to %d, got %+v", MinNetworkIntervalSec, kinds)
	}
	if kinds[0].Scope != ScopeAll || kinds[0].CacheScope != CacheScopeConversation {
		t.Fatalf("unexpected default scopes: %+v", kinds[0])
	}
	if reg.Ready("remote-quota", map[string]any{}) {
		t.Fatal("expected Ready=false when required secret is missing")
	}
	if !reg.Ready("remote-quota", map[string]any{"apiKey": "sk-test"}) {
		t.Fatal("expected Ready=true when required secret is provided")
	}

	// Duplicate registration is rejected.
	if _, err := reg.Register(sdk.StatusBarProvider{
		Kind: "remote-quota",
		Render: func(context.Context, sdk.StatusBarContext, map[string]any) ([]sdk.StatusBarItem, error) {
			return nil, nil
		},
	}); err == nil {
		t.Fatal("expected duplicate kind registration to fail")
	}

	remove()
	if _, ok := reg.Get("remote-quota"); ok {
		t.Fatal("expected provider to be removed")
	}
	if changes.Load() != 2 {
		t.Fatalf("expected OnChange on remove, got %d", changes.Load())
	}
}

func TestBuiltinRenderers(t *testing.T) {
	t.Parallel()

	ttft := int64(1800)
	tps := 60.0
	liveTPS := 52.4
	ctx := sdk.StatusBarContext{
		Project: sdk.StatusBarProjectContext{
			ID:            "prj_1",
			Name:          "Ariadne",
			ActiveThreads: 2,
		},
		Conversation: sdk.StatusBarConversationContext{
			ID:            "thr_1",
			Role:          "thread",
			Model:         "claude-sonnet",
			ModelLabel:    "Claude Sonnet",
			ContextTokens: 184_000,
			CompactAt:     200_000,
			Usage: &sdk.StatusBarUsageContext{
				Input:  120_000,
				Output: 8_000,
				Cached: 96_000,
				Cost:   map[string]float64{"USD": 0.42},
			},
		},
		Metrics: &sdk.StatusBarMetricsContext{
			TTFTMs:    &ttft,
			TPS:       &tps,
			LiveTPS:   &liveTPS,
			Streaming: true,
		},
		Thread: &sdk.StatusBarThreadContext{
			ID:     "thr_1",
			Title:  "Status Bar",
			Branch: "feat/status-bar-implementation-extra-long-name",
		},
	}

	ttftItem := renderBuiltinItem("builtin.ttft", ctx, "left", "zh-CN")
	if ttftItem == nil || ttftItem.Tone != "neutral" || ttftItem.Dot || ttftItem.Streaming || ttftItem.Text != "TTFT 1.8s" {
		t.Fatalf("unexpected ttft item: %+v", ttftItem)
	}

	// Even high TTFT values keep neutral styling without warning/danger color switches.
	slowTTFT := int64(5200)
	slowCtx := ctx
	slowMetrics := *ctx.Metrics
	slowMetrics.TTFTMs = &slowTTFT
	slowCtx.Metrics = &slowMetrics
	slowItem := renderBuiltinItem("builtin.ttft", slowCtx, "left", "zh-CN")
	if slowItem == nil || slowItem.Tone != "neutral" || slowItem.Dot || slowItem.Streaming || slowItem.Text != "TTFT 5.2s" {
		t.Fatalf("expected high TTFT to stay neutral without style change, got %+v", slowItem)
	}

	// While a new step waits for its first token, TTFT must keep the previous completed value
	// without switching to a primary/dot/streaming waiting state.
	waiting := int64(2300)
	waitingCtx := ctx
	waitingMetrics := *ctx.Metrics
	waitingMetrics.WaitingFirstTokenMs = &waiting
	waitingCtx.Metrics = &waitingMetrics
	waitingItem := renderBuiltinItem("builtin.ttft", waitingCtx, "left", "zh-CN")
	if waitingItem == nil || waitingItem.Streaming || waitingItem.Dot || waitingItem.Tone != "neutral" || waitingItem.Text != "TTFT 1.8s" {
		t.Fatalf("expected waiting state to preserve previous TTFT neutrally, got %+v", waitingItem)
	}

	// Before any step has completed (TTFTMs == nil), waiting state renders nothing.
	firstWaitCtx := ctx
	firstWaitMetrics := sdk.StatusBarMetricsContext{
		WaitingFirstTokenMs: &waiting,
		LiveTPS:             &liveTPS,
		Streaming:           true,
	}
	firstWaitCtx.Metrics = &firstWaitMetrics
	if item := renderBuiltinItem("builtin.ttft", firstWaitCtx, "left", "zh-CN"); item != nil {
		t.Fatalf("expected nil TTFT before first completed value, got %+v", item)
	}
	if item := renderBuiltinItem("builtin.tps", firstWaitCtx, "left", "en"); item != nil {
		t.Fatalf("expected nil TPS when only LiveTPS is present, got %+v", item)
	}

	modelItem := renderBuiltinItem("builtin.model", ctx, "right", "en")
	if modelItem == nil || modelItem.Icon != "cpu" {
		t.Fatalf("expected builtin.model icon cpu, got %+v", modelItem)
	}

	// TPS ignores live streaming estimates and keeps the last completed exact TPS neutrally.
	tpsItem := renderBuiltinItem("builtin.tps", ctx, "left", "en")
	if tpsItem == nil || tpsItem.Streaming || tpsItem.Dot || tpsItem.Tone != "neutral" || tpsItem.Text != "60.0 tok/s" {
		t.Fatalf("unexpected lazy tps item: %+v", tpsItem)
	}

	ctxItem := renderBuiltinItem("builtin.context", ctx, "left", "en")
	if ctxItem == nil || ctxItem.Tone != "danger" || !strings.Contains(ctxItem.Text, "92%") {
		t.Fatalf("unexpected context item: %+v", ctxItem)
	}

	costItem := renderBuiltinItem("builtin.cost", ctx, "left", "en")
	if costItem == nil || costItem.Text != "$0.42" {
		t.Fatalf("unexpected cost item: %+v", costItem)
	}

	branchItem := renderBuiltinItem("builtin.branch", ctx, "left", "en")
	if branchItem == nil || branchItem.Action == nil || branchItem.Action.Kind != "copy" || branchItem.Action.Value != ctx.Thread.Branch {
		t.Fatalf("unexpected branch item: %+v", branchItem)
	}

	cacheItem := renderBuiltinItem("builtin.cache_rate", ctx, "left", "en")
	if cacheItem == nil || cacheItem.Tone != "success" || !strings.Contains(cacheItem.Text, "80%") {
		t.Fatalf("unexpected cache item: %+v", cacheItem)
	}

	// Active threads only renders for coordinator.
	if item := renderBuiltinItem("builtin.active_threads", ctx, "right", "en"); item != nil {
		t.Fatalf("expected active_threads nil for thread role, got %+v", item)
	}
	coordCtx := ctx
	coordCtx.Conversation.Role = "coordinator"
	coordCtx.Thread = nil
	activeItem := renderBuiltinItem("builtin.active_threads", coordCtx, "right", "en")
	if activeItem == nil || !strings.Contains(activeItem.Text, "2") {
		t.Fatalf("unexpected coordinator active_threads item: %+v", activeItem)
	}
}

func TestServiceStreamingCachingAndErrorIsolation(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	now := time.UnixMilli(1800000000000)
	nowFn := func() time.Time { return now }

	repo, err := core.Open(t.Context(), core.Options{
		Path: filepath.Join(dir, "ariadne.sqlite"),
		Now:  nowFn,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	if _, err := repo.Store.Append(t.Context(), []eventstore.NewEvent{
		{Type: "project.created", ProjectID: "prj_sb", Data: json.RawMessage(`{"name":"StatusTest","coordinatorId":"crd_sb"}`)},
		{Type: "thread.created", ProjectID: "prj_sb", Data: json.RawMessage(`{"threadId":"thr_sb","title":"Test Thread"}`)},
	}); err != nil {
		t.Fatal(err)
	}

	store, err := settings.Open(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}

	reg := NewRegistry()
	var renderCalls atomic.Int32
	if _, err := reg.Register(sdk.StatusBarProvider{
		Kind:           "quota",
		Title:          sdk.LocalizedText{"en": "Quota"},
		UsesNetwork:    true,
		MinIntervalSec: 30,
		CacheScope:     CacheScopeGlobal,
		Capabilities:   sdk.StatusBarCapabilities{SupportsCheck: true},
		Render: func(context.Context, sdk.StatusBarContext, map[string]any) ([]sdk.StatusBarItem, error) {
			renderCalls.Add(1)
			return []sdk.StatusBarItem{
				{ID: "rem", Text: "Quota 82%", Tone: "success", Icon: "sparkles"},
			}, nil
		},
		Check: func(context.Context, map[string]any) (sdk.StatusBarCheckResult, error) {
			return sdk.StatusBarCheckResult{OK: true, Message: sdk.LocalizedText{"en": "OK"}}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := reg.Register(sdk.StatusBarProvider{
		Kind:  "broken",
		Title: sdk.LocalizedText{"en": "Broken"},
		Render: func(context.Context, sdk.StatusBarContext, map[string]any) ([]sdk.StatusBarItem, error) {
			return nil, errors.New("boom")
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Enable both plugins alongside default builtins.
	if err := store.UpdateStatusBar(settings.Object{
		"enabled": true,
		"entries": []any{
			settings.Object{"id": "builtin.ttft", "enabled": true, "scope": "all", "align": "left"},
			settings.Object{"id": "builtin.tps", "enabled": true, "scope": "all", "align": "left"},
			settings.Object{"id": "plugin:quota", "enabled": true, "scope": "all", "align": "right"},
			settings.Object{"id": "plugin:broken", "enabled": true, "scope": "all", "align": "right"},
		},
	}, reg.Kinds(), reg.Validate); err != nil {
		t.Fatal(err)
	}

	hub := realtime.NewHub()
	defer hub.Close()
	rt := realtime.NewState(hub)
	svc, err := NewService(Options{
		Repository: repo,
		Settings:   store,
		Registry:   reg,
		State:      rt,
		Now:        nowFn,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = svc.Stop(context.Background()) }()

	// Simulate streaming progress and step completion.
	started := now.UnixMilli()
	firstOut := started + 600
	svc.ReportStepProgress("prj_sb", "thr_sb", modelstep.Progress{
		StartedAt:      started,
		FirstOutputAt:  &firstOut,
		Now:            started + 1600,
		DeltaTokens:    40,
		TotalEstTokens: 40,
	})
	svc.ReportStepProgress("prj_sb", "thr_sb", modelstep.Progress{
		StartedAt:      started,
		FirstOutputAt:  &firstOut,
		Now:            started + 2600,
		TotalEstTokens: 100,
		Done:           true,
		Usage:          &core.TokenUsage{Input: 500, Output: 120},
	})

	// First Refresh (force=true) executes network plugin synchronously and isolates the failing plugin.
	update1, err := svc.Refresh(t.Context(), "thr_sb", "", true)
	if err != nil {
		t.Fatalf("Refresh 1 failed: %v", err)
	}
	if renderCalls.Load() != 1 {
		t.Fatalf("expected quota render called once, got %d", renderCalls.Load())
	}
	if svc.LastError("broken") == "" {
		t.Fatal("expected broken plugin error to be recorded")
	}

	var sawTTFT, sawTPS, sawQuota bool
	for _, item := range update1.Items {
		switch item.ID {
		case "builtin.ttft":
			sawTTFT = item.Text == "TTFT 600ms" && item.Tone == "neutral" && !item.Dot && !item.Streaming
		case "builtin.tps":
			// 120 exact output tokens over 2.0s => 60.0 tok/s
			sawTPS = strings.Contains(item.Text, "60.0") && item.Tone == "neutral" && !item.Dot && !item.Streaming
		case "plugin:quota:rem":
			sawQuota = item.Text == "Quota 82%" && item.Align == "right"
		}
	}
	if !sawTTFT || !sawTPS || !sawQuota {
		t.Fatalf("unexpected rendered items (ttft=%v tps=%v quota=%v): %+v", sawTTFT, sawTPS, sawQuota, update1.Items)
	}

	// Second Refresh (force=false) within TTL reuses global cache for quota plugin.
	now = now.Add(5 * time.Second)
	update2, err := svc.Refresh(t.Context(), "thr_sb", "", false)
	if err != nil {
		t.Fatalf("Refresh 2 failed: %v", err)
	}
	if renderCalls.Load() != 1 {
		t.Fatalf("expected quota plugin cache hit within TTL, got %d calls", renderCalls.Load())
	}
	var sawCachedQuota bool
	for _, item := range update2.Items {
		if item.ID == "plugin:quota:rem" && item.Text == "Quota 82%" {
			sawCachedQuota = true
		}
	}
	if !sawCachedQuota {
		t.Fatalf("expected cached quota item on second refresh, got %+v", update2.Items)
	}

	// Verify snapshot was published to realtime.State under kind "statusBar".
	foundSnapshot := false
	for snap := range rt.Snapshots("") {
		if snap.Kind == "statusBar" && snap.ConversationID == "thr_sb" {
			foundSnapshot = true
			break
		}
	}
	if !foundSnapshot {
		t.Fatal("expected statusBar snapshot in realtime.State")
	}

	// CheckProvider works with draft values.
	checkRes, err := svc.CheckProvider(t.Context(), "quota", nil)
	if err != nil || !checkRes.OK {
		t.Fatalf("CheckProvider failed: res=%+v err=%v", checkRes, err)
	}
}

func TestBuiltinTTFTAndTPSLazyUpdateAndShowCostGuard(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	now := time.UnixMilli(1800000000000)
	nowFn := func() time.Time { return now }

	repo, err := core.Open(t.Context(), core.Options{
		Path: filepath.Join(dir, "ariadne.sqlite"),
		Now:  nowFn,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	if _, err := repo.Store.Append(t.Context(), []eventstore.NewEvent{
		{Type: "project.created", ProjectID: "prj_c", Data: json.RawMessage(`{"name":"CostTest","coordinatorId":"crd_c"}`)},
		{Type: "thread.created", ProjectID: "prj_c", Data: json.RawMessage(`{"threadId":"thr_c","title":"Cost Thread"}`)},
		{Type: "turn.started", ProjectID: "prj_c", Data: json.RawMessage(`{"conversationId":"thr_c","turnId":"trn_c1","model":"gpt-test"}`)},
		{Type: "turn.step", ProjectID: "prj_c", Data: json.RawMessage(`{"conversationId":"thr_c","sawSeq":1,"usage":{"input":1000,"output":200,"cost":{"amount":0.42,"currency":"USD"}}}`)},
	}); err != nil {
		t.Fatal(err)
	}

	store, err := settings.Open(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}

	svc, err := NewService(Options{
		Repository: repo,
		Settings:   store,
		Registry:   NewRegistry(),
		State:      realtime.NewState(realtime.NewHub()),
		Now:        nowFn,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = svc.Stop(context.Background()) }()

	findItem := func(items []ItemView, id string) *ItemView {
		for i := range items {
			if items[i].ID == id {
				return &items[i]
			}
		}
		return nil
	}

	// Step 1 finishes with 500ms TTFT and 50.0 tok/s (50 tokens over 1.0s).
	step1Start := now.UnixMilli()
	step1First := step1Start + 500
	svc.ReportStepProgress("prj_c", "thr_c", modelstep.Progress{
		StartedAt:      step1Start,
		FirstOutputAt:  &step1First,
		Now:            step1Start + 1500,
		TotalEstTokens: 50,
		Done:           true,
	})
	// Clear pending timer from Step 1 so we can assert subsequent in-flight updates schedule nothing.
	svc.mu.Lock()
	if p, ok := svc.pending["thr_c"]; ok {
		if p.timer != nil {
			p.timer.Stop()
		}
		delete(svc.pending, "thr_c")
	}
	svc.mu.Unlock()

	// Step 2 begins, waits 1.4s for first token, then streams tokens, then aborts.
	// Throughout waiting, streaming, and abort, no intermediate render is scheduled
	// and both TTFT and TPS keep Step 1's completed values in neutral style.
	now = now.Add(3 * time.Second)
	step2Start := now.UnixMilli()
	svc.ReportStepProgress("prj_c", "thr_c", modelstep.Progress{
		StartedAt: step2Start,
		Now:       step2Start,
	})
	now = now.Add(1400 * time.Millisecond)
	step2First := now.UnixMilli()
	svc.ReportStepProgress("prj_c", "thr_c", modelstep.Progress{
		StartedAt:      step2Start,
		FirstOutputAt:  &step2First,
		Now:            step2First + 600,
		DeltaTokens:    60,
		TotalEstTokens: 60,
	})

	svc.mu.Lock()
	hasPendingDuringStream := svc.pending["thr_c"] != nil
	svc.mu.Unlock()
	if hasPendingDuringStream {
		t.Fatal("expected no status bar render scheduled during waiting/streaming")
	}

	updateHiddenCost, err := svc.Refresh(t.Context(), "thr_c", "", false)
	if err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}
	ttftItem := findItem(updateHiddenCost.Items, "builtin.ttft")
	if ttftItem == nil || ttftItem.Text != "TTFT 500ms" || ttftItem.Tone != "neutral" || ttftItem.Dot || ttftItem.Streaming {
		t.Fatalf("expected previous TTFT 500ms preserved neutrally during stream, got %+v", ttftItem)
	}
	tpsItem := findItem(updateHiddenCost.Items, "builtin.tps")
	if tpsItem == nil || tpsItem.Text != "50.0 tok/s" || tpsItem.Tone != "neutral" || tpsItem.Dot || tpsItem.Streaming {
		t.Fatalf("expected previous TPS 50.0 tok/s preserved neutrally during stream, got %+v", tpsItem)
	}
	if findItem(updateHiddenCost.Items, "builtin.cost") != nil {
		t.Fatalf("expected builtin.cost omitted when models.showCost is false, got %+v", updateHiddenCost.Items)
	}

	// Aborting Step 2 also leaves Step 1's values untouched and schedules no render.
	svc.ReportStepProgress("prj_c", "thr_c", modelstep.Progress{
		StartedAt: step2Start,
		Now:       step2First + 900,
		Aborted:   true,
	})
	svc.mu.Lock()
	hasPendingAfterAbort := svc.pending["thr_c"] != nil
	svc.mu.Unlock()
	if hasPendingAfterAbort {
		t.Fatal("expected no status bar render scheduled on aborted step")
	}

	// Step 3 completes with 4.5s TTFT and 80.0 tok/s (160 tokens over 2.0s).
	// Both values silently replace the previous numbers while staying neutral.
	now = now.Add(5 * time.Second)
	step3Start := now.UnixMilli()
	step3First := step3Start + 4500
	svc.ReportStepProgress("prj_c", "thr_c", modelstep.Progress{
		StartedAt:     step3Start,
		FirstOutputAt: &step3First,
		Now:           step3First + 2000,
		Done:          true,
		Usage:         &core.TokenUsage{Input: 1000, Output: 160},
	})
	svc.mu.Lock()
	hasPendingAfterDone := svc.pending["thr_c"] != nil
	svc.mu.Unlock()
	if !hasPendingAfterDone {
		t.Fatal("expected status bar render scheduled when step finishes")
	}

	// Enable models.showCost and verify builtin.cost now renders alongside updated TTFT/TPS.
	if _, err := store.UpdateModels(settings.Object{
		"providers": []any{},
		"models":    []any{},
		"showCost":  true,
	}, nil); err != nil {
		t.Fatalf("UpdateModels failed: %v", err)
	}
	updateShownCost, err := svc.Refresh(t.Context(), "thr_c", "", false)
	if err != nil {
		t.Fatalf("Refresh with showCost failed: %v", err)
	}
	ttftAfter := findItem(updateShownCost.Items, "builtin.ttft")
	if ttftAfter == nil || ttftAfter.Text != "TTFT 4.5s" || ttftAfter.Tone != "neutral" || ttftAfter.Dot || ttftAfter.Streaming {
		t.Fatalf("expected updated TTFT 4.5s in neutral style, got %+v", ttftAfter)
	}
	tpsAfter := findItem(updateShownCost.Items, "builtin.tps")
	if tpsAfter == nil || tpsAfter.Text != "80.0 tok/s" || tpsAfter.Tone != "neutral" || tpsAfter.Dot || tpsAfter.Streaming {
		t.Fatalf("expected updated TPS 80.0 tok/s in neutral style, got %+v", tpsAfter)
	}
	costItem := findItem(updateShownCost.Items, "builtin.cost")
	if costItem == nil || costItem.Text != "$0.42" {
		t.Fatalf("expected builtin.cost $0.42 when models.showCost is true, got %+v", updateShownCost.Items)
	}
}

func TestInvalidateAllAndDropProjectDoNotStallWaitersOrPolluteCache(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	now := time.UnixMilli(1800000000000)
	nowFn := func() time.Time { return now }

	repo, err := core.Open(t.Context(), core.Options{
		Path: filepath.Join(dir, "ariadne.sqlite"),
		Now:  nowFn,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	if _, err := repo.Store.Append(t.Context(), []eventstore.NewEvent{
		{Type: "project.created", ProjectID: "prj_race", Data: json.RawMessage(`{"name":"RaceTest","coordinatorId":"crd_race"}`)},
		{Type: "thread.created", ProjectID: "prj_race", Data: json.RawMessage(`{"threadId":"thr_race","title":"Race Thread"}`)},
	}); err != nil {
		t.Fatal(err)
	}

	store, err := settings.Open(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}

	reg := NewRegistry()
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var callNum atomic.Int32
	if _, err := reg.Register(sdk.StatusBarProvider{
		Kind:           "slow-net",
		Title:          sdk.LocalizedText{"en": "Slow Net"},
		UsesNetwork:    true,
		MinIntervalSec: 30,
		CacheScope:     CacheScopeProject,
		Render: func(context.Context, sdk.StatusBarContext, map[string]any) ([]sdk.StatusBarItem, error) {
			n := callNum.Add(1)
			if n == 1 {
				close(firstStarted)
				<-releaseFirst
				return []sdk.StatusBarItem{{ID: "val", Text: "STALE"}}, errors.New("stale failure")
			}
			return []sdk.StatusBarItem{{ID: "val", Text: "FRESH"}}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	if err := store.UpdateStatusBar(settings.Object{
		"enabled": true,
		"entries": []any{
			settings.Object{"id": "plugin:slow-net", "enabled": true, "scope": "all", "align": "right"},
		},
	}, reg.Kinds(), reg.Validate); err != nil {
		t.Fatal(err)
	}

	hub := realtime.NewHub()
	defer hub.Close()
	svc, err := NewService(Options{
		Repository: repo,
		Settings:   store,
		Registry:   reg,
		State:      realtime.NewState(hub),
		Now:        nowFn,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Launch first in-flight fetch (async via force=false on network plugin).
	if _, err := svc.Refresh(t.Context(), "thr_race", "", false); err != nil {
		t.Fatalf("initial Refresh failed: %v", err)
	}
	<-firstStarted

	// Launch a concurrent force=true caller that attaches to entry.waiters.
	waiterDone := make(chan *Update, 1)
	go func() {
		u, _ := svc.Refresh(t.Context(), "thr_race", "", true)
		waiterDone <- u
	}()

	// Wait briefly until waiter is queued on the in-flight entry.
	deadline := time.Now().Add(2 * time.Second)
	for {
		svc.mu.Lock()
		e := svc.pluginCache["slow-net:project:prj_race"]
		queued := e != nil && len(e.waiters) > 0
		svc.mu.Unlock()
		if queued {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for force waiter to attach")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// InvalidateAll must wake the waiter immediately without waiting for releaseFirst.
	svc.InvalidateAll()
	select {
	case u := <-waiterDone:
		if u == nil {
			t.Fatal("expected non-nil update from woken waiter")
		}
		for _, item := range u.Items {
			if item.ID == "plugin:slow-net:val" {
				t.Fatalf("woken waiter should not return evicted item: %+v", item)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("force waiter hung after InvalidateAll")
	}

	// Start a fresh fetch after invalidation and verify it populates "FRESH".
	freshUpdate, err := svc.Refresh(t.Context(), "thr_race", "", true)
	if err != nil {
		t.Fatalf("fresh Refresh failed: %v", err)
	}
	if len(freshUpdate.Items) != 1 || freshUpdate.Items[0].Text != "FRESH" {
		t.Fatalf("expected FRESH item after invalidation, got %+v", freshUpdate.Items)
	}

	// Release the old stale fetch (which returns an error). It must NOT overwrite
	// the fresh cache entry or record a provider error.
	close(releaseFirst)
	svc.wg.Wait()

	if errMsg := svc.LastError("slow-net"); errMsg != "" {
		t.Fatalf("stale fetch polluted LastError: %q", errMsg)
	}
	afterStale, err := svc.Refresh(t.Context(), "thr_race", "", false)
	if err != nil {
		t.Fatalf("post-stale Refresh failed: %v", err)
	}
	if len(afterStale.Items) != 1 || afterStale.Items[0].Text != "FRESH" {
		t.Fatalf("stale fetch corrupted fresh cache: %+v", afterStale.Items)
	}

	// Now verify DropProject also wakes waiters and discards in-flight completions.
	dropStarted := make(chan struct{})
	releaseDrop := make(chan struct{})
	reg2 := NewRegistry()
	if _, err := reg2.Register(sdk.StatusBarProvider{
		Kind:           "drop-net",
		Title:          sdk.LocalizedText{"en": "Drop Net"},
		UsesNetwork:    true,
		MinIntervalSec: 30,
		CacheScope:     CacheScopeProject,
		Render: func(context.Context, sdk.StatusBarContext, map[string]any) ([]sdk.StatusBarItem, error) {
			close(dropStarted)
			<-releaseDrop
			return nil, errors.New("deleted project failure")
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatusBar(settings.Object{
		"enabled": true,
		"entries": []any{
			settings.Object{"id": "plugin:drop-net", "enabled": true, "scope": "all", "align": "right"},
		},
	}, reg2.Kinds(), reg2.Validate); err != nil {
		t.Fatal(err)
	}
	svc2, err := NewService(Options{
		Repository: repo,
		Settings:   store,
		Registry:   reg2,
		State:      realtime.NewState(hub),
		Now:        nowFn,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc2.Refresh(t.Context(), "thr_race", "", false); err != nil {
		t.Fatalf("svc2 initial Refresh failed: %v", err)
	}
	<-dropStarted
	dropWaiterDone := make(chan struct{})
	go func() {
		_, _ = svc2.Refresh(t.Context(), "thr_race", "", true)
		close(dropWaiterDone)
	}()
	deadline = time.Now().Add(2 * time.Second)
	for {
		svc2.mu.Lock()
		e := svc2.pluginCache["drop-net:project:prj_race"]
		queued := e != nil && len(e.waiters) > 0
		svc2.mu.Unlock()
		if queued {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for drop waiter to attach")
		}
		time.Sleep(5 * time.Millisecond)
	}
	svc2.DropProject("prj_race")
	select {
	case <-dropWaiterDone:
	case <-time.After(2 * time.Second):
		t.Fatal("force waiter hung after DropProject")
	}
	close(releaseDrop)
	svc2.wg.Wait()
	svc2.mu.Lock()
	remaining := len(svc2.pluginCache)
	svc2.mu.Unlock()
	if remaining != 0 || svc2.LastError("drop-net") != "" {
		t.Fatalf("stale fetch repopulated cache or error after DropProject: cacheLen=%d err=%q", remaining, svc2.LastError("drop-net"))
	}
}

func TestStepMetricsStepOutputFinishedAtAndHydration(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	repo, err := core.Open(t.Context(), core.Options{Path: filepath.Join(dir, "state.sqlite")})
	if err != nil {
		t.Fatalf("core.Open failed: %v", err)
	}
	defer repo.Close()

	store, err := settings.Open(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatalf("settings.Open failed: %v", err)
	}
	reg := NewRegistry()
	if err := store.UpdateStatusBar(settings.Object{
		"enabled": true,
		"entries": []any{
			settings.Object{"id": "builtin.ttft", "enabled": true, "scope": "all", "align": "right"},
			settings.Object{"id": "builtin.tps", "enabled": true, "scope": "all", "align": "right"},
		},
	}, reg.Kinds(), reg.Validate); err != nil {
		t.Fatalf("UpdateStatusBar failed: %v", err)
	}

	now := time.UnixMilli(1_700_000_000_000)
	nowFn := func() time.Time { return now }
	seed := func(convID string) {
		evts := []eventstore.NewEvent{
			{Type: "project.created", ProjectID: "prj_m", Data: json.RawMessage(`{"name":"Metrics","coordinatorId":"crd_m"}`)},
			{Type: "thread.created", ProjectID: "prj_m", Data: json.RawMessage(`{"threadId":"` + convID + `","title":"Metrics","creator":"user"}`)},
		}
		if _, err := repo.Store.Append(t.Context(), evts); err != nil {
			t.Fatalf("append seed failed: %v", err)
		}
	}
	newSvc := func() *Service {
		hub := realtime.NewHub()
		svc, err := NewService(Options{
			Repository: repo,
			Settings:   store,
			Registry:   reg,
			State:      realtime.NewState(hub),
			Now:        nowFn,
		})
		if err != nil {
			t.Fatalf("NewService failed: %v", err)
		}
		return svc
	}

	seed("thr_m")
	turnID, err := repo.StartTurn(t.Context(), "thr_m", "test-model")
	if err != nil {
		t.Fatalf("StartTurn failed: %v", err)
	}
	svc := newSvc()
	findItem := func(items []ItemView, id string) *ItemView {
		for i := range items {
			if items[i].ID == id {
				return &items[i]
			}
		}
		return nil
	}

	// Step 1: Output=280 includes 200 late/drained tokens, StepOutput=80 is this step's output.
	// StartedAt=1000, FirstOutputAt=1300 (TTFT=300ms), FinishedAt=2100 (genMs=800ms -> 80 / 0.8 = 100.0 tok/s).
	// Event DB timestamp is intentionally delayed (+500ms) to verify timing.finishedAt takes precedence.
	s1Start := int64(1_700_000_001_000)
	s1First := s1Start + 300
	s1Finish := s1First + 800
	step1Usage := &core.TokenUsage{Input: 1000, Output: 280, StepOutput: new(int64(80))}
	svc.ReportStepProgress("prj_m", "thr_m", modelstep.Progress{
		StartedAt:     s1Start,
		FirstOutputAt: &s1First,
		Now:           s1Finish,
		Done:          true,
		Usage:         step1Usage,
	})
	if err := repo.RecordStep(t.Context(), "thr_m", turnID, core.Step{
		Text:  "step one answer",
		Usage: step1Usage,
		Timing: core.CallTiming{
			StartedAt:     s1Start,
			FirstOutputAt: &s1First,
			FinishedAt:    &s1Finish,
		},
	}); err != nil {
		t.Fatalf("RecordStep 1 failed: %v", err)
	}

	live1, err := svc.Refresh(t.Context(), "thr_m", "", false)
	if err != nil {
		t.Fatalf("Refresh live1 failed: %v", err)
	}
	hydrated1, err := newSvc().Refresh(t.Context(), "thr_m", "", false)
	if err != nil {
		t.Fatalf("Refresh hydrated1 failed: %v", err)
	}
	for label, view := range map[string]*Update{"live1": live1, "hydrated1": hydrated1} {
		ttft := findItem(view.Items, "builtin.ttft")
		tps := findItem(view.Items, "builtin.tps")
		if ttft == nil || ttft.Text != "TTFT 300ms" || tps == nil || tps.Text != "100.0 tok/s" {
			t.Fatalf("%s: expected TTFT 300ms and 100.0 tok/s, got ttft=%+v tps=%+v", label, ttft, tps)
		}
	}

	// Step 2: Explicit StepOutput=0 with FirstOutputAt==nil (e.g. second split tool call).
	// Must preserve Step 1's TTFT and TPS on both live and cold-hydrated services.
	s2Start := s1Finish + 200
	s2Finish := s2Start + 50
	step2Usage := &core.TokenUsage{Input: 0, Output: 120, StepOutput: new(int64(0))}
	svc.ReportStepProgress("prj_m", "thr_m", modelstep.Progress{
		StartedAt: s2Start,
		Now:       s2Finish,
		Done:      true,
		Usage:     step2Usage,
	})
	if err := repo.RecordStep(t.Context(), "thr_m", turnID, core.Step{
		ToolCalls: []sdk.ToolCall{{ID: "c2", Name: "lookup", Arguments: `{"q":"2"}`}},
		Usage:     step2Usage,
		Timing: core.CallTiming{
			StartedAt:  s2Start,
			FinishedAt: &s2Finish,
		},
	}); err != nil {
		t.Fatalf("RecordStep 2 failed: %v", err)
	}

	live2, err := svc.Refresh(t.Context(), "thr_m", "", false)
	if err != nil {
		t.Fatalf("Refresh live2 failed: %v", err)
	}
	hydrated2, err := newSvc().Refresh(t.Context(), "thr_m", "", false)
	if err != nil {
		t.Fatalf("Refresh hydrated2 failed: %v", err)
	}
	for label, view := range map[string]*Update{"live2": live2, "hydrated2": hydrated2} {
		ttft := findItem(view.Items, "builtin.ttft")
		tps := findItem(view.Items, "builtin.tps")
		if ttft == nil || ttft.Text != "TTFT 300ms" || tps == nil || tps.Text != "100.0 tok/s" {
			t.Fatalf("%s: zero-StepOutput non-streaming step corrupted metrics: ttft=%+v tps=%+v", label, ttft, tps)
		}
	}

	// Step 3: Explicit StepOutput=0 WITH FirstOutputAt != nil (e.g. ACP multi-step final answer).
	// Output=500 is turn-wide; both live and hydrated must fall back to estimated tokens for this step's text.
	step3Text := strings.Repeat("word ", 40) // 200 ASCII chars -> 50 estimated tokens
	est3 := modelstep.EstimateTextTokens(step3Text)
	s3Start := s2Finish + 100
	s3First := s3Start + 400
	s3Finish := s3First + 1000
	step3Usage := &core.TokenUsage{Input: 2000, Output: 500, StepOutput: new(int64(0))}
	svc.ReportStepProgress("prj_m", "thr_m", modelstep.Progress{
		StartedAt:      s3Start,
		FirstOutputAt:  &s3First,
		Now:            s3Finish,
		TotalEstTokens: est3,
		Done:           true,
		Usage:          step3Usage,
	})
	if err := repo.RecordStep(t.Context(), "thr_m", turnID, core.Step{
		Text:  step3Text,
		Usage: step3Usage,
		Timing: core.CallTiming{
			StartedAt:     s3Start,
			FirstOutputAt: &s3First,
			FinishedAt:    &s3Finish,
		},
	}); err != nil {
		t.Fatalf("RecordStep 3 failed: %v", err)
	}

	live3, err := svc.Refresh(t.Context(), "thr_m", "", false)
	if err != nil {
		t.Fatalf("Refresh live3 failed: %v", err)
	}
	hydrated3, err := newSvc().Refresh(t.Context(), "thr_m", "", false)
	if err != nil {
		t.Fatalf("Refresh hydrated3 failed: %v", err)
	}
	wantEstTPS := fmt.Sprintf("%.1f tok/s", math.Round(est3))
	if est3 < 10 || est3 > 100 {
		t.Fatalf("unexpected estimated tokens %v", est3)
	}
	for label, view := range map[string]*Update{"live3": live3, "hydrated3": hydrated3} {
		ttft := findItem(view.Items, "builtin.ttft")
		tps := findItem(view.Items, "builtin.tps")
		if ttft == nil || ttft.Text != "TTFT 400ms" || tps == nil || tps.Text != wantEstTPS {
			t.Fatalf("%s: expected fallback TTFT 400ms and %s (not 500.0 tok/s), got ttft=%+v tps=%+v", label, wantEstTPS, ttft, tps)
		}
	}

	// Step 4: Clock guard (nowMs < genStart) must preserve BOTH lastTPS and lastStepOutputTokens
	// on live updates AND cold hydration.
	prevOutTokens := int64(math.Round(est3))
	s4Start := s3Finish + 500
	s4First := s3Finish + 900
	s4Finish := s3Finish + 800
	svc.ReportStepProgress("prj_m", "thr_m", modelstep.Progress{
		StartedAt:     s4Start,
		FirstOutputAt: &s4First,
		Now:           s4Finish,
		Done:          true,
		Usage:         &core.TokenUsage{Output: 999},
	})
	live4, err := svc.Refresh(t.Context(), "thr_m", "", false)
	if err != nil {
		t.Fatalf("Refresh live4 failed: %v", err)
	}
	if tps := findItem(live4.Items, "builtin.tps"); tps == nil || tps.Text != wantEstTPS {
		t.Fatalf("clock skew step overwrote TPS: got %+v, want %s", tps, wantEstTPS)
	}
	svc.mu.Lock()
	gotLastOut := svc.metrics["thr_m"].lastStepOutputTokens
	svc.mu.Unlock()
	if gotLastOut != prevOutTokens {
		t.Fatalf("clock skew step overwrote lastStepOutputTokens: got %d, want %d", gotLastOut, prevOutTokens)
	}

	// Verify hydration path also keeps lastStepOutputTokens intact on clock skew and rejects firstOutputAt < startedAt.
	mHyd := &conversationMetrics{}
	applyStepEventMetricsLocked(mHyd, map[string]any{
		"usage":  map[string]any{"output": float64(100), "stepOutput": float64(100)},
		"timing": map[string]any{"startedAt": float64(1000), "firstOutputAt": float64(1300), "finishedAt": float64(2300)},
	}, 2300)
	// Clock skew step (finishedAt < firstOutputAt): must NOT overwrite lastStepOutputTokens or lastTPS.
	applyStepEventMetricsLocked(mHyd, map[string]any{
		"usage":  map[string]any{"output": float64(777), "stepOutput": float64(777)},
		"timing": map[string]any{"startedAt": float64(3000), "firstOutputAt": float64(3500), "finishedAt": float64(3400)},
	}, 3400)
	if mHyd.lastStepOutputTokens != 100 || mHyd.lastTPS == nil || math.Abs(*mHyd.lastTPS-100.0) > 0.1 {
		t.Fatalf("hydrated clock skew corrupted metrics: out=%d tps=%v", mHyd.lastStepOutputTokens, mHyd.lastTPS)
	}
	// Step with firstOutputAt < startedAt: must NOT use stale firstOutputAt as genStart or trigger estimation fallback.
	applyStepEventMetricsLocked(mHyd, map[string]any{
		"text":   strings.Repeat("word ", 40),
		"usage":  map[string]any{"output": float64(500), "stepOutput": float64(0)},
		"timing": map[string]any{"startedAt": float64(4000), "firstOutputAt": float64(3500), "finishedAt": float64(5000)},
	}, 5000)
	if mHyd.lastStepOutputTokens != 100 || mHyd.lastTPS == nil || math.Abs(*mHyd.lastTPS-100.0) > 0.1 {
		t.Fatalf("stale firstOutputAt < startedAt triggered fallback estimation: out=%d tps=%v", mHyd.lastStepOutputTokens, mHyd.lastTPS)
	}
	// Step with exact StepOutput=200 and stale firstOutputAt < startedAt must use startedAt (4000->5000 = 1s => 200 tok/s),
	// NOT stale firstOutputAt (1000->5000 = 4s => 50 tok/s).
	applyStepEventMetricsLocked(mHyd, map[string]any{
		"usage":  map[string]any{"output": float64(200), "stepOutput": float64(200)},
		"timing": map[string]any{"startedAt": float64(4000), "firstOutputAt": float64(1000), "finishedAt": float64(5000)},
	}, 5000)
	if mHyd.lastTPS == nil || math.Abs(*mHyd.lastTPS-200.0) > 0.1 {
		t.Fatalf("stale firstOutputAt < startedAt diluted hydrated TPS: got %v, want ~200.0", mHyd.lastTPS)
	}
	// Live ReportStepProgress with exact StepOutput=200 and stale firstOutputAt < startedAt must also use startedAt.
	svc.ReportStepProgress("prj_m", "thr_m", modelstep.Progress{
		StartedAt:     s4Start + 2000,
		FirstOutputAt: new(s4Start + 1000),
		Now:           s4Start + 3000,
		Done:          true,
		Usage:         &core.TokenUsage{Output: 200, StepOutput: new(int64(200))},
	})
	svc.mu.Lock()
	liveStaleTPS := svc.metrics["thr_m"].lastTPS
	svc.mu.Unlock()
	if liveStaleTPS == nil || math.Abs(*liveStaleTPS-200.0) > 0.1 {
		t.Fatalf("stale firstOutputAt < startedAt diluted live TPS: got %v, want ~200.0", liveStaleTPS)
	}
}
