package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/eventstore"
	ariadnev1 "github.com/daidr/Ariadne/internal/gen/proto/ariadne/v1"
	"github.com/daidr/Ariadne/internal/gen/proto/ariadne/v1/ariadnev1connect"
	"github.com/daidr/Ariadne/internal/realtime"
	"github.com/daidr/Ariadne/internal/settings"
	"github.com/daidr/Ariadne/internal/statusbar"
	"github.com/daidr/Ariadne/sdk"
)

func TestStatusBarSettingsCheckRefreshAndStreamConnect(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	now := time.UnixMilli(1800000000000)
	repo, err := core.Open(t.Context(), core.Options{
		Path: filepath.Join(dir, "ariadne.sqlite"),
		Now:  func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	if _, err := repo.Store.Append(t.Context(), []eventstore.NewEvent{
		{Type: "project.created", ProjectID: "prj_s", Data: json.RawMessage(`{"name":"StatusRPC","coordinatorId":"crd_s"}`)},
		{Type: "thread.created", ProjectID: "prj_s", Data: json.RawMessage(`{"threadId":"thr_s","title":"RPC Thread"}`)},
	}); err != nil {
		t.Fatal(err)
	}

	store, err := settings.Open(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}

	reg := statusbar.NewRegistry()
	if _, err := reg.Register(sdk.StatusBarProvider{
		Kind:         "demo-bar",
		Title:        sdk.LocalizedText{"en": "Demo Bar"},
		Capabilities: sdk.StatusBarCapabilities{SupportsCheck: true},
		Settings: sdk.SettingsSchema{
			Properties: map[string]sdk.SettingField{
				"label": {Type: "string"},
				"token": {Type: "string", Secret: true},
			},
			Required: []string{"token"},
		},
		Render: func(_ context.Context, _ sdk.StatusBarContext, cfg map[string]any) ([]sdk.StatusBarItem, error) {
			label, _ := cfg["label"].(string)
			if label == "" {
				label = "demo"
			}
			return []sdk.StatusBarItem{
				{ID: "main", Text: label + " OK", Tone: "success", Icon: "check"},
			}, nil
		},
		Check: func(_ context.Context, cfg map[string]any) (sdk.StatusBarCheckResult, error) {
			ok := cfg["token"] == "valid-secret"
			return sdk.StatusBarCheckResult{
				OK:      ok,
				Message: sdk.LocalizedText{"en": "checked"},
			}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	hub := realtime.NewHub()
	defer hub.Close()
	rt := realtime.NewState(hub)
	sbService, err := statusbar.NewService(statusbar.Options{
		Repository: repo,
		Settings:   store,
		Registry:   reg,
		State:      rt,
		Now:        func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	api, err := New(Options{
		Repository: repo,
		Settings:   store,
		Hub:        hub,
		State:      rt,
		StatusBars: reg,
		StatusBar:  sbService,
		Token:      "test-token",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	srv := httptest.NewServer(api.handler)
	defer srv.Close()

	settingsClient := ariadnev1connect.NewSettingsServiceClient(
		srv.Client(),
		srv.URL+rpcPrefix,
		connect.WithInterceptors(bearerClientInterceptor("test-token")),
	)
	eventClient := ariadnev1connect.NewEventServiceClient(
		srv.Client(),
		srv.URL+rpcPrefix,
		connect.WithInterceptors(bearerClientInterceptor("test-token")),
	)

	// 1. GetStatusBarSettings returns default builtins + demo-bar provider.
	got, err := settingsClient.GetStatusBarSettings(t.Context(), connect.NewRequest(&ariadnev1.GetStatusBarSettingsRequest{}))
	if err != nil {
		t.Fatalf("GetStatusBarSettings: %v", err)
	}
	if !got.Msg.GetStatusBar().GetEnabled() || len(got.Msg.GetStatusBar().GetProviders()) != 1 {
		t.Fatalf("unexpected initial status bar settings: %+v", got.Msg.GetStatusBar())
	}

	// 2. CheckStatusBarProvider evaluates unsaved draft values.
	draftStruct, _ := structpb.NewStruct(map[string]any{"token": "valid-secret"})
	checkResp, err := settingsClient.CheckStatusBarProvider(t.Context(), connect.NewRequest(&ariadnev1.CheckStatusBarProviderRequest{
		Kind:  "demo-bar",
		Draft: &ariadnev1.StatusBarProviderInput{Values: draftStruct},
	}))
	if err != nil || !checkResp.Msg.GetOk() {
		t.Fatalf("CheckStatusBarProvider failed: resp=%+v err=%v", checkResp, err)
	}

	// 3. SaveStatusBarSettings persists entries and plugin secret.
	saveStruct, _ := structpb.NewStruct(map[string]any{"label": "Quota", "token": "valid-secret"})
	saved, err := settingsClient.SaveStatusBarSettings(t.Context(), connect.NewRequest(&ariadnev1.SaveStatusBarSettingsRequest{
		Enabled: true,
		Entries: []*ariadnev1.StatusBarEntryConfig{
			{Id: "builtin.ttft", Enabled: true, Scope: "all", Align: "left"},
			{Id: "plugin:demo-bar", Enabled: true, Scope: "all", Align: "right"},
		},
		Providers: map[string]*ariadnev1.StatusBarProviderInput{
			"demo-bar": {Values: saveStruct},
		},
	}))
	if err != nil {
		t.Fatalf("SaveStatusBarSettings: %v", err)
	}
	if !saved.Msg.GetStatusBar().GetProviders()[0].GetReady() {
		t.Fatal("expected demo-bar provider ready after saving secret")
	}

	// 4. RefreshStatusBar renders plugin item and publishes snapshot.
	refreshed, err := settingsClient.RefreshStatusBar(t.Context(), connect.NewRequest(&ariadnev1.RefreshStatusBarRequest{
		ConversationId: "thr_s",
		Force:          true,
	}))
	if err != nil || !refreshed.Msg.GetOk() {
		t.Fatalf("RefreshStatusBar failed: resp=%+v err=%v", refreshed, err)
	}
	items := refreshed.Msg.GetUpdate().GetItems()
	if len(items) != 1 || items[0].GetText() != "Quota OK" {
		t.Fatalf("unexpected refreshed items: %+v", items)
	}

	// 5. StreamEvents replays the published statusBar snapshot on connect.
	streamCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stream, err := eventClient.StreamEvents(streamCtx, connect.NewRequest(&ariadnev1.StreamEventsRequest{}))
	if err != nil {
		t.Fatalf("StreamEvents: %v", err)
	}
	defer stream.Close()

	var sawStatusBar bool
	for stream.Receive() {
		if sb := stream.Msg().GetStatusBar(); sb != nil && sb.GetConversationId() == "thr_s" {
			if len(sb.GetItems()) == 1 && sb.GetItems()[0].GetText() == "Quota OK" {
				sawStatusBar = true
				break
			}
		}
	}
	if !sawStatusBar {
		t.Fatalf("did not receive replayed statusBar frame over StreamEvents (err=%v)", stream.Err())
	}
}

func TestSaveWorkSettingsAndUpdateProjectRefreshStatusBar(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	now := time.UnixMilli(1800000000000)
	repo, err := core.Open(t.Context(), core.Options{
		Path: filepath.Join(dir, "ariadne.sqlite"),
		Now:  func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	if _, err := repo.Store.Append(t.Context(), []eventstore.NewEvent{
		{Type: "project.created", ProjectID: "prj_u", Data: json.RawMessage(`{"name":"Alpha","coordinatorId":"crd_u"}`)},
		{Type: "thread.created", ProjectID: "prj_u", Data: json.RawMessage(`{"threadId":"thr_u","title":"Thread U"}`)},
		{Type: "turn.started", ProjectID: "prj_u", Data: json.RawMessage(`{"conversationId":"thr_u","turnId":"trn_u1","model":"gpt-test"}`)},
		{Type: "turn.step", ProjectID: "prj_u", Data: json.RawMessage(`{"conversationId":"thr_u","sawSeq":1,"usage":{"input":50000,"output":500,"contextInput":50000}}`)},
	}); err != nil {
		t.Fatal(err)
	}

	store, err := settings.Open(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Configure a model with 100k context so compactShare change directly affects builtin.context %.
	if _, err := store.UpdateModels(settings.Object{
		"providers": []any{
			settings.Object{"id": "p1", "kind": "openai", "name": "P1", "settings": settings.Object{}},
		},
		"models": []any{
			settings.Object{"id": "m1", "provider": "p1", "model": "gpt-test", "contextTokens": float64(100000)},
		},
		"roles": settings.Object{
			"thread": settings.Object{"model": "m1"},
		},
	}, []sdk.ModelProviderInfo{{Kind: "openai"}}); err != nil {
		t.Fatalf("UpdateModels: %v", err)
	}

	reg := statusbar.NewRegistry()
	if _, err := reg.Register(sdk.StatusBarProvider{
		Kind:       "proj-name",
		Title:      sdk.LocalizedText{"en": "Project Name"},
		CacheScope: statusbar.CacheScopeProject,
		Render: func(_ context.Context, sbCtx sdk.StatusBarContext, _ map[string]any) ([]sdk.StatusBarItem, error) {
			return []sdk.StatusBarItem{{ID: "name", Text: "P:" + sbCtx.Project.Name}}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	if err := store.UpdateStatusBar(settings.Object{
		"enabled": true,
		"entries": []any{
			settings.Object{"id": "builtin.context", "enabled": true, "scope": "all", "align": "left"},
			settings.Object{"id": "plugin:proj-name", "enabled": true, "scope": "all", "align": "right"},
		},
	}, reg.Kinds(), reg.Validate); err != nil {
		t.Fatal(err)
	}

	hub := realtime.NewHub()
	defer hub.Close()
	rt := realtime.NewState(hub)
	sbService, err := statusbar.NewService(statusbar.Options{
		Repository: repo,
		Settings:   store,
		Registry:   reg,
		State:      rt,
		Now:        func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	api, err := New(Options{
		Repository: repo,
		Settings:   store,
		Hub:        hub,
		State:      rt,
		StatusBars: reg,
		StatusBar:  sbService,
		Token:      "test-token",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	srv := httptest.NewServer(api.handler)
	defer srv.Close()

	settingsClient := ariadnev1connect.NewSettingsServiceClient(
		srv.Client(),
		srv.URL+rpcPrefix,
		connect.WithInterceptors(bearerClientInterceptor("test-token")),
	)
	projectClient := ariadnev1connect.NewProjectServiceClient(
		srv.Client(),
		srv.URL+rpcPrefix,
		connect.WithInterceptors(bearerClientInterceptor("test-token")),
	)

	// Track thr_u with initial render (compactShare defaults to 0.75 => compactAt=75k => 50k/75k = 67%; project=Alpha).
	initial, err := sbService.Refresh(t.Context(), "thr_u", "", true)
	if err != nil {
		t.Fatalf("initial Refresh: %v", err)
	}
	findText := func(items []statusbar.ItemView, id string) string {
		for _, item := range items {
			if item.ID == id {
				return item.Text
			}
		}
		return ""
	}
	if got := findText(initial.Items, "builtin.context"); got != "Ctx 67%" {
		t.Fatalf("expected initial Ctx 67%%, got %q (%+v)", got, initial.Items)
	}
	if got := findText(initial.Items, "plugin:proj-name:name"); got != "P:Alpha" {
		t.Fatalf("expected initial P:Alpha, got %q (%+v)", got, initial.Items)
	}

	waitSnapshot := func(wantID, wantText string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			for snap := range rt.Snapshots("prj_u") {
				if snap.Kind == "statusBar" && snap.ConversationID == "thr_u" {
					if upd, ok := snap.Value.(*statusbar.Update); ok && findText(upd.Items, wantID) == wantText {
						return
					}
				}
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for statusBar %s=%q", wantID, wantText)
	}

	// 1. SaveWorkSettings lowers compactShare to 0.5 => compactAt=50k => 50k/50k = 100%.
	newShare := 0.5
	if _, err := settingsClient.SaveWorkSettings(t.Context(), connect.NewRequest(&ariadnev1.SaveWorkSettingsRequest{
		Limits: &ariadnev1.WorkLimitsInput{CompactShare: &newShare},
	})); err != nil {
		t.Fatalf("SaveWorkSettings: %v", err)
	}
	waitSnapshot("builtin.context", "Ctx 100%")

	// 2. UpdateProject renames project to Beta => project-scoped plugin refreshes to P:Beta.
	newName := "Beta"
	if _, err := projectClient.UpdateProject(t.Context(), connect.NewRequest(&ariadnev1.UpdateProjectRequest{
		ProjectId: "prj_u",
		Name:      &newName,
	})); err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	waitSnapshot("plugin:proj-name:name", "P:Beta")
}
