package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/daidr/Ariadne/internal/config"
	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/eventstore"
	"github.com/daidr/Ariadne/internal/files"
	ariadnev1 "github.com/daidr/Ariadne/internal/gen/proto/ariadne/v1"
	"github.com/daidr/Ariadne/internal/gen/proto/ariadne/v1/ariadnev1connect"
	"github.com/daidr/Ariadne/internal/process"
	"github.com/daidr/Ariadne/internal/service"
)

func TestManagedRestartWaitsForLedgerRelease(t *testing.T) {
	home := t.TempDir()
	old, next := process.NewLedger(), process.NewLedger()
	defer old.Close()
	defer next.Close()
	if left, err := old.Open(t.Context(), filepath.Join(home, "processes.json")); err != nil || left.OwnerAlive {
		t.Fatal(left, err)
	}
	if err := openLedger(t.Context(), next, home, nil); err == nil {
		t.Fatal("foreground instance took over a live home")
	}
	rt := &service.RuntimeInfo{ManagedBy: service.ManagedWindowsRun}
	wait, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := openLedger(wait, next, home, rt); err != context.DeadlineExceeded {
		t.Fatalf("managed instance did not wait for ownership: %v", err)
	}
	released := make(chan error, 1)
	time.AfterFunc(50*time.Millisecond, func() { released <- old.Close() })
	if err := openLedger(t.Context(), next, home, rt); err != nil {
		t.Fatal(err)
	}
	if err := <-released; err != nil {
		t.Fatal(err)
	}
}

func bearerInterceptor(token string) connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			req.Header().Set("Authorization", "Bearer "+token)
			return next(ctx, req)
		}
	}
}

func TestGitHubSourceUsesAutomaticCredentials(t *testing.T) {
	const token = "fixture-github-token"
	t.Setenv("GH_TOKEN", token)
	home := t.TempDir()
	cfg := config.Config{Home: home, DatabasePath: filepath.Join(home, "ariadne.sqlite"), Token: "fixture-session"}
	app, err := Open(t.Context(), Options{Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close(context.Background())
	httpServer := httptest.NewServer(app.Handler)
	defer httpServer.Close()
	auth := connect.WithInterceptors(bearerInterceptor(cfg.Token))
	metaClient := ariadnev1connect.NewMetaServiceClient(httpServer.Client(), httpServer.URL+"/api/rpc", auth)
	pluginClient := ariadnev1connect.NewPluginServiceClient(httpServer.Client(), httpServer.URL+"/api/rpc", auth)

	kindsRes, err := metaClient.ListSourceKinds(t.Context(), connect.NewRequest(&ariadnev1.ListSourceKindsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(kindsRes.Msg.String(), token) {
		t.Fatal("unredacted response from ListSourceKinds")
	}
	available := map[string]bool{}
	for _, kind := range kindsRes.Msg.GetKinds() {
		if kind.GetPlugin() != nil {
			available[kind.GetKind()] = kind.GetPlugin().GetReady()
		}
	}
	if !available["github"] || available["gitlab"] {
		t.Fatal("the GitHub credential should enable only the GitHub source")
	}
	cfgRes, err := pluginClient.GetPluginConfig(t.Context(), connect.NewRequest(&ariadnev1.GetPluginConfigRequest{PluginId: "github"}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(cfgRes.Msg.String(), token) {
		t.Fatal("unredacted response from GetPluginConfig")
	}
	if !cfgRes.Msg.GetConfig().GetReady() || len(cfgRes.Msg.GetConfig().GetSecretsSet()) > 0 {
		t.Fatal("automatic token was missed or displayed as a stored secret")
	}
}

func TestNativeHTTPExecutesTurnAndRebuildsRequests(t *testing.T) {
	const userText = "请用模拟服务回复，并把外部交付要求设为通过集成平台交付"
	const newText = "这条是模型请求发出之后补充的"
	const replyText = "这是 Go 后端写入的回复。"
	const secret = "fixture-provider-secret"
	tipSeen := make(chan struct{})
	unblock := make(chan struct{})
	var steps atomic.Int64
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+secret {
			t.Error("mock got the wrong path or auth")
		}
		var request struct {
			Tools    []any            `json:"tools"`
			Messages []map[string]any `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(value map[string]any) {
			data, _ := json.Marshal(value)
			fmt.Fprintf(w, "data: %s\n\n", data)
		}
		choice := func(delta map[string]any, finish any) {
			send(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
		}
		if len(request.Tools) == 0 {
			choice(map[string]any{"content": "model check"}, "stop")
		} else {
			switch steps.Add(1) {
			case 1:
				content, _ := json.Marshal(request.Messages)
				if !bytes.Contains(content, []byte(userText)) {
					t.Error("first request did not include the user message")
				}
				close(tipSeen)
				select {
				case <-unblock:
				case <-r.Context().Done():
					return
				}
				args, _ := json.Marshal(map[string]any{"text": replyText})
				function := map[string]any{"name": "send_message", "arguments": string(args)}
				call := map[string]any{"index": 0, "id": "reply-1", "type": "function", "function": function}
				delivery := map[string]any{"index": 1, "id": "set-delivery-1", "type": "function", "function": map[string]any{
					"name": "set_delivery", "arguments": `{"mode":"external","instructions":"通过集成平台交付"}`,
				}}
				choice(map[string]any{"tool_calls": []any{call, delivery}}, nil)
				choice(map[string]any{}, "tool_calls")
			case 2:
				messages, _ := json.Marshal(request.Messages)
				if !bytes.Contains(messages, []byte(newText)) || !bytes.Contains(messages, []byte("\"tool_call_id\":\"reply-1\"")) {
					t.Error("second request missed the new user message or the tool result")
				}
				choice(map[string]any{}, "stop")
			default:
				t.Error("turn was unexpectedly started again")
				choice(map[string]any{}, "stop")
			}
			send(map[string]any{"choices": []any{}, "usage": map[string]any{"prompt_tokens": 23, "completion_tokens": 6}})
		}
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer model.Close()
	home := t.TempDir()
	cfg := config.Config{Home: home, DatabasePath: filepath.Join(home, "ariadne.sqlite"), Token: "fixture-session"}
	open := func() *Application {
		t.Helper()
		app, err := Open(t.Context(), Options{Config: cfg, Client: model.Client(), Web: fstest.MapFS{"index.html": {Data: []byte("web shell")}}, OnError: func(err error) { t.Error(err) }})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := app.Close(ctx); err != nil {
				t.Error(err)
			}
		})
		return app
	}
	first := open()
	defer first.Close(context.Background())
	httpServer := httptest.NewServer(first.Handler)
	defer httpServer.Close()
	request := func(method, path string, body any, token string, status int) []byte {
		t.Helper()
		data, _ := json.Marshal(body)
		req, err := http.NewRequestWithContext(t.Context(), method, httpServer.URL+path, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := httpServer.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err = io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status {
			t.Fatalf("%s %s: %d %s %v", method, path, res.StatusCode, data, err)
		}
		return data
	}
	request("GET", "/api/health", nil, "", 200)
	request("GET", "/api/projects", nil, "", 401)
	if string(request("GET", "/", nil, "", 200)) != "web shell" {
		t.Fatal("native server did not serve configured frontend assets")
	}
	credentials, err := structpb.NewStruct(map[string]any{"baseUrl": model.URL + "/v1", "apiKey": secret})
	if err != nil {
		t.Fatal(err)
	}
	settingsClient := ariadnev1connect.NewSettingsServiceClient(
		httpServer.Client(),
		httpServer.URL+"/api/rpc",
		connect.WithInterceptors(bearerInterceptor(cfg.Token)),
	)
	threadModel := "m"
	savedModels, err := settingsClient.SaveModelSettings(t.Context(), connect.NewRequest(&ariadnev1.SaveModelSettingsRequest{
		Providers: []*ariadnev1.ModelProviderInput{
			{Id: "p", Kind: "openai-compatible", Name: "Mock", Settings: credentials},
		},
		Models: []*ariadnev1.ModelEntry{
			{Id: "m", Provider: "p", Model: "fixture"},
		},
		Roles: &ariadnev1.ModelRoles{
			Thread: &ariadnev1.RoleConfig{Model: &threadModel},
		},
	}))
	if err != nil {
		t.Fatalf("SaveModelSettings: %v", err)
	}
	if strings.Contains(savedModels.Msg.String(), secret) {
		t.Fatal("native settings included the provider secret")
	}
	projectClient := ariadnev1connect.NewProjectServiceClient(
		httpServer.Client(),
		httpServer.URL+"/api/rpc",
		connect.WithInterceptors(bearerInterceptor(cfg.Token)),
	)
	projectName := "Fixture"
	created, err := projectClient.CreateProject(t.Context(), connect.NewRequest(&ariadnev1.CreateProjectRequest{
		Name:    &projectName,
		Message: userText,
	}))
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	select {
	case <-tipSeen:
	case <-time.After(8 * time.Second):
		t.Fatal("coordinator never reached mock model")
	}
	project, conversation := created.Msg.GetProject().GetId(), created.Msg.GetProject().GetCoordinatorId()
	convClient := ariadnev1connect.NewConversationServiceClient(
		httpServer.Client(),
		httpServer.URL+"/api/rpc",
		connect.WithInterceptors(connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
			return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
				req.Header().Set("Authorization", "Bearer "+cfg.Token)
				return next(ctx, req)
			}
		})),
	)
	if _, err := convClient.PostMessage(t.Context(), connect.NewRequest(&ariadnev1.PostMessageRequest{
		ProjectId:      project,
		ConversationId: conversation,
		Content:        newText,
	})); err != nil {
		t.Fatalf("PostMessage failed: %v", err)
	}
	close(unblock)
	deadline := time.Now().Add(8 * time.Second)
	for {
		view, err := first.Repository.GetConversation(t.Context(), conversation)
		if err != nil {
			t.Fatal(err)
		}
		if view.Turn == nil && view.LastOutcome == "completed" && view.PendingSeq == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("turn did not finish: %+v", view)
		}
		time.Sleep(10 * time.Millisecond)
	}
	var seqs []int64
	all, err := first.Repository.Store.Read(t.Context(), eventstore.ReadOptions{Limit: 256})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range all {
		if item.Type == "turn.step" {
			seqs = append(seqs, item.Seq)
		}
	}
	if len(seqs) != 2 || steps.Load() != 2 {
		t.Fatalf("wanted two durable model steps, got %v, %d requests", seqs, steps.Load())
	}
	settings, err := first.Repository.GetProject(t.Context(), project)
	if err != nil || settings.Settings.Delivery.Mode != "external" || settings.Settings.Delivery.Instructions != "通过集成平台交付" {
		for _, item := range all {
			if item.Type == "tool.finished" {
				t.Log(string(item.Data))
			}
		}
		t.Fatal("coordinator could not save the user's requested delivery settings", settings.Settings.Delivery, err)
	}
	rebuild := func(seq int64) string {
		resp, err := convClient.GetTraceRequestDetail(t.Context(), connect.NewRequest(&ariadnev1.GetTraceRequestDetailRequest{
			ConversationId: conversation,
			Seq:            seq,
		}))
		if err != nil {
			t.Fatalf("GetTraceRequestDetail(%d) failed: %v", seq, err)
		}
		encoded, err := protojson.Marshal(resp.Msg)
		if err != nil {
			t.Fatal(err)
		}
		return string(encoded)
	}
	early, later := rebuild(seqs[0]), rebuild(seqs[1])
	if !strings.Contains(early, userText) || strings.Contains(early, newText) || !strings.Contains(later, newText) ||
		!strings.Contains(later, "reply-1") || strings.Contains(early+later, secret) {
		t.Fatal("trace did not reproduce the snapshots or redact credentials")
	}
	httpServer.Close()
	if err := first.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	second := open()
	messages, err := second.Repository.ListMessages(t.Context(), conversation)
	if err != nil || len(messages) != 3 || messages[2].Content != replyText || messages[2].Author != "coordinator" {
		t.Fatal("reopened database did not retain the reply", messages, err)
	}
}

func TestApplicationStartupMigratesLegacyInlineBlobs(t *testing.T) {
	home := t.TempDir()
	dbPath := filepath.Join(home, "ariadne.sqlite")
	ctx := t.Context()

	// Seed a database with a legacy inline BLOB before starting Application.
	seedRepo, err := core.Open(ctx, core.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	project, err := seedRepo.CreateProject(ctx, new("Legacy Blobs"), core.ProjectStart{})
	if err != nil {
		seedRepo.Close()
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("legacy-app-blob-"), 128)
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])
	if _, err := seedRepo.Store.DB().ExecContext(
		ctx,
		"INSERT INTO files (id, project_id, mime, size, sha256, data, created_at) VALUES ('fil_app_legacy', ?, 'text/plain', ?, ?, ?, 1800000000000)",
		project.ID, len(payload), digest, payload,
	); err != nil {
		seedRepo.Close()
		t.Fatal(err)
	}
	if err := seedRepo.Close(); err != nil {
		t.Fatal(err)
	}

	cfg := config.Config{Home: home, DatabasePath: dbPath, Token: "blob-migration-token"}
	app, err := Open(ctx, Options{Config: cfg, OnError: func(err error) { t.Errorf("background error: %v", err) }})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close(context.Background())

	blobPath := files.BlobPath(filepath.Join(home, "blobs"), digest)
	deadline := time.Now().Add(5 * time.Second)
	for {
		var inlineLen int64
		err := app.Repository.Store.DB().QueryRowContext(ctx, "SELECT length(data) FROM files WHERE id = 'fil_app_legacy'").Scan(&inlineLen)
		_, statErr := os.Stat(blobPath)
		if err == nil && inlineLen == 0 && statErr == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("startup blob migration did not finish: inlineLen=%d err=%v statErr=%v", inlineLen, err, statErr)
		}
		time.Sleep(15 * time.Millisecond)
	}

	got, err := (files.Store{Events: app.Repository.Store}).Read(ctx, "fil_app_legacy")
	if err != nil || !bytes.Equal(got.Data, payload) {
		t.Fatalf("migrated attachment read failed: len=%d err=%v", len(got.Data), err)
	}
	if _, err := os.Stat(filepath.Join(home, "backups")); !os.IsNotExist(err) {
		t.Fatalf("startup should not create a backups directory: %v", err)
	}
}
