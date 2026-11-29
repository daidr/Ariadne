package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/daidr/Ariadne/internal/core"
	ariadnev1 "github.com/daidr/Ariadne/internal/gen/proto/ariadne/v1"
	"github.com/daidr/Ariadne/internal/gen/proto/ariadne/v1/ariadnev1connect"
	"github.com/daidr/Ariadne/internal/models"
	"github.com/daidr/Ariadne/internal/providers"
	"github.com/daidr/Ariadne/internal/settings"
)

func TestModelSettingsHeaderVisibilityAndCatalogExpansionConnect(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var lastListHeaders http.Header
	var lastCheckHeaders http.Header
	var lastCheckBody string

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		switch r.URL.Path {
		case "/v1/models":
			lastListHeaders = r.Header.Clone()
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[{"id":"gpt-5"}]}`)
			return
		case "/v1/chat/completions":
			lastCheckHeaders = r.Header.Clone()
			bodyBytes, _ := io.ReadAll(r.Body)
			lastCheckBody = string(bodyBytes)
			mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
			return
		default:
			mu.Unlock()
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	repo, err := core.Open(t.Context(), core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	store, err := settings.Open(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	modelReg := models.New()
	for _, provider := range providers.HTTPProviders(upstream.Client()) {
		remove, err := modelReg.Register(provider)
		if err != nil {
			t.Fatal(err)
		}
		defer remove()
	}
	api, err := New(Options{
		Repository: repo,
		Token:      "test-token",
		Settings:   store,
		Models:     modelReg,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	srv := httptest.NewServer(api)
	defer srv.Close()

	client := ariadnev1connect.NewSettingsServiceClient(
		srv.Client(),
		srv.URL+rpcPrefix,
		connect.WithInterceptors(bearerClientInterceptor("test-token")),
	)

	providerSettings, err := structpb.NewStruct(map[string]any{
		"baseUrl": upstream.URL + "/v1",
		"apiKey":  "sk-live",
	})
	if err != nil {
		t.Fatal(err)
	}
	extraBody, err := structpb.NewStruct(map[string]any{
		"temperature":      0.2,
		"prompt_cache_key": "ariadne-{{session_id}}",
		"trace_model":      "{{model}}",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Save provider with both plain template header and secret header.
	saveRes, err := client.SaveModelSettings(t.Context(), connect.NewRequest(&ariadnev1.SaveModelSettingsRequest{
		Providers: []*ariadnev1.ModelProviderInput{
			{
				Id:       "p1",
				Kind:     "openai-compatible",
				Name:     "OpenAI",
				Settings: providerSettings,
				Headers: []*ariadnev1.SecretPair{
					{Name: "X-Session-Id", Value: "{{session_id}}", Secret: proto.Bool(false)},
					{Name: "X-Static", Value: "visible-tag", Secret: proto.Bool(false)},
					{Name: "X-Gateway-Key", Value: "secret-gateway-val", Secret: proto.Bool(true)},
				},
				ExtraBody: extraBody,
			},
		},
		Models: []*ariadnev1.ModelEntry{
			{Id: "m1", Provider: "p1", Model: "gpt-5"},
		},
		Roles: &ariadnev1.ModelRoles{
			Thread: &ariadnev1.RoleConfig{Model: proto.String("m1")},
		},
	}))
	if err != nil {
		t.Fatalf("SaveModelSettings: %v", err)
	}
	if len(saveRes.Msg.GetProblems()) != 0 {
		t.Fatalf("unexpected model problems: %v", saveRes.Msg.GetProblems())
	}

	// Verify GetModelSettings / SaveModelSettings exposes plain values and masks secret values.
	pView := saveRes.Msg.GetSettings().GetProviders()[0]
	byName := map[string]*ariadnev1.ProviderHeaderView{}
	for _, item := range pView.GetHeaderItems() {
		byName[item.GetName()] = item
	}
	if got := byName["X-Session-Id"]; got == nil || got.GetSecret() || got.GetValue() != "{{session_id}}" {
		t.Fatalf("X-Session-Id view = %+v", got)
	}
	if got := byName["X-Static"]; got == nil || got.GetSecret() || got.GetValue() != "visible-tag" {
		t.Fatalf("X-Static view = %+v", got)
	}
	if got := byName["X-Gateway-Key"]; got == nil || !got.GetSecret() || got.GetValue() != "" {
		t.Fatalf("X-Gateway-Key view = %+v", got)
	}

	// Verify health check omitted X-Session-Id & prompt_cache_key, sent X-Static & X-Gateway-Key, expanded {{model}}.
	mu.Lock()
	checkHeaders := lastCheckHeaders
	checkBody := lastCheckBody
	mu.Unlock()
	if checkHeaders.Get("X-Session-Id") != "" {
		t.Fatalf("health check should omit X-Session-Id, got %q", checkHeaders.Get("X-Session-Id"))
	}
	if checkHeaders.Get("X-Static") != "visible-tag" || checkHeaders.Get("X-Gateway-Key") != "secret-gateway-val" {
		t.Fatalf("health check missing expected static/secret headers: %v", checkHeaders)
	}
	if !containsAll(checkBody, `"trace_model":"gpt-5"`, `"temperature":0.2`) || containsAll(checkBody, "prompt_cache_key") {
		t.Fatalf("unexpected health check body: %s", checkBody)
	}

	// 2. Verify ListProviderModels accepts draft headers, merges stored secret, and omits empty template headers.
	emptyKeySettings, _ := structpb.NewStruct(map[string]any{
		"baseUrl": upstream.URL + "/v1",
		"apiKey":  "",
	})
	_, err = client.ListProviderModels(t.Context(), connect.NewRequest(&ariadnev1.ListProviderModelsRequest{
		Provider: &ariadnev1.DraftModelProviderInput{
			Id:       "p1",
			Kind:     "openai-compatible",
			Settings: emptyKeySettings,
			Headers: &ariadnev1.SecretPairList{
				Items: []*ariadnev1.SecretPair{
					{Name: "X-Session-Id", Value: "{{session_id}}", Secret: proto.Bool(false)},
					{Name: "X-Draft", Value: "from-draft", Secret: proto.Bool(false)},
					{Name: "X-Gateway-Key", Value: "", Secret: proto.Bool(true)},
				},
			},
		},
	}))
	if err != nil {
		t.Fatalf("ListProviderModels: %v", err)
	}
	mu.Lock()
	listHeaders := lastListHeaders
	mu.Unlock()
	if listHeaders.Get("X-Session-Id") != "" {
		t.Fatalf("ListProviderModels should omit X-Session-Id, got %q", listHeaders.Get("X-Session-Id"))
	}
	if listHeaders.Get("X-Draft") != "from-draft" || listHeaders.Get("X-Gateway-Key") != "secret-gateway-val" {
		t.Fatalf("ListProviderModels missing expected headers: %v", listHeaders)
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		found := false
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
