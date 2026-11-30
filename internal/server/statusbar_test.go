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
