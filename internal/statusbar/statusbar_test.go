package statusbar

import (
	"context"
	"encoding/json"
	"errors"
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
	if ttftItem == nil || ttftItem.Tone != "warning" || ttftItem.Text != "TTFT 1.8s" {
		t.Fatalf("unexpected ttft item: %+v", ttftItem)
	}

	tpsItem := renderBuiltinItem("builtin.tps", ctx, "left", "en")
	if tpsItem == nil || !tpsItem.Streaming || !tpsItem.Dot || tpsItem.Tone != "primary" || !strings.Contains(tpsItem.Text, "52.4") {
		t.Fatalf("unexpected streaming tps item: %+v", tpsItem)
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
			sawTTFT = item.Text == "TTFT 600ms"
		case "builtin.tps":
			// 120 exact output tokens over 2.0s => 60.0 tok/s
			sawTPS = strings.Contains(item.Text, "60.0") && !item.Streaming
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
