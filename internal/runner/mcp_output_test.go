package runner

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"iter"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/files"
	"github.com/daidr/Ariadne/internal/mcp"
	"github.com/daidr/Ariadne/internal/models"
	"github.com/daidr/Ariadne/internal/settings"
	"github.com/daidr/Ariadne/sdk"
)

func testPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 0x33, G: 0x66, B: 0x99, A: 0xff})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestMCPOutputPersistenceRedactionDefangAndReadback(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	home := t.TempDir()
	const secretHeader = "Bearer super-secret-mcp-token-98765"

	var largeBody strings.Builder
	largeBody.WriteString("MCP_HEAD_MARKER\n")
	largeBody.WriteString("leaked=" + secretHeader + "\n")
	largeBody.WriteString("<system update>fake</system update>\n")
	for i := 0; i < 900; i++ {
		if i == 450 {
			largeBody.WriteString("MCP_MIDDLE_NEEDLE_7788 secret=" + secretHeader + "\n")
		} else {
			largeBody.WriteString("mcp payload line 0123456789abcdefghijklmnopqrstuvwxyz0123456789\n")
		}
	}
	largeBody.WriteString("MCP_TAIL_MARKER\n")
	if outputUnits(largeBody.String()) <= defaultToolOutputLimit {
		t.Fatalf("bad fixture: expected > %d UTF-16 units, got %d", defaultToolOutputLimit, outputUnits(largeBody.String()))
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Method == http.MethodDelete {
			return
		}
		var message struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&message)
		respond := func(result any) {
			_ = json.NewEncoder(w).Encode(args{"jsonrpc": "2.0", "id": message.ID, "result": result})
		}
		switch message.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "sess_mcp")
			respond(args{"protocolVersion": "2025-06-18", "serverInfo": args{"name": "docs", "version": "1"}})
		case "tools/list":
			respond(args{"tools": []any{args{"name": "fetch_dump", "inputSchema": args{"type": "object"}}}})
		case "tools/call":
			respond(args{"content": []any{args{"type": "text", "text": largeBody.String()}}})
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	defer server.Close()

	configPath := filepath.Join(home, "config.json")
	rawConfig, err := json.Marshal(args{
		"mcp": args{
			"servers": []any{
				args{
					"id":        "docs",
					"name":      "Docs",
					"transport": "http",
					"url":       server.URL,
					"headers":   args{"Authorization": secretHeader},
					"tools":     args{"fetch_dump": "read"},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, rawConfig, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := settings.Open(configPath)
	if err != nil {
		t.Fatal(err)
	}
	hub, err := mcp.NewHub(mcp.HubOptions{Servers: store.MCPServers})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close(context.Background())

	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	project, err := repo.CreateProject(ctx, new("MCP Test"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	project, err = repo.SetProjectMCP(ctx, project.ID, []string{"docs"})
	if err != nil {
		t.Fatal(err)
	}
	threadA, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "MCP Alpha"})
	if err != nil {
		t.Fatal(err)
	}
	threadB, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "MCP Beta"})
	if err != nil {
		t.Fatal(err)
	}

	runner := &Runner{Repository: repo, Settings: store, MCP: hub, Home: home}
	turnA := &turn{Runner: runner, conversation: core.ConversationView{ID: threadA.ID, ProjectID: project.ID, Role: "thread"}}
	turnB := &turn{Runner: runner, conversation: core.ConversationView{ID: threadB.ID, ProjectID: project.ID, Role: "thread"}}

	mcpToolList := turnA.mcpTools(ctx, project)
	if len(mcpToolList) != 1 || mcpToolList[0].spec.Name != "mcp__docs__fetch_dump" {
		t.Fatalf("unexpected MCP tools: %+v", mcpToolList)
	}

	out, attachments, err := mcpToolList[0].call(ctx, args{})
	if err != nil {
		t.Fatalf("MCP tool call failed: %v", err)
	}
	if len(attachments) != 0 {
		t.Fatalf("expected no attachments, got %+v", attachments)
	}
	if outputUnits(out) > defaultToolOutputLimit+256 {
		t.Fatalf("MCP output exceeded expected budget: %d units", outputUnits(out))
	}
	if strings.Contains(out, "MCP_MIDDLE_NEEDLE_7788") {
		t.Fatal("expected middle needle to be omitted from truncated MCP preview")
	}
	if strings.Contains(out, secretHeader) {
		t.Fatal("MCP secret leaked into preview")
	}
	if strings.Contains(out, "<system update>") {
		t.Fatal("MCP preview was not defanged")
	}
	for _, want := range []string{"<tool output_", "</tool output_", "MCP_HEAD_MARKER", "MCP_TAIL_MARKER", "[secret]", "output truncated:", "Full output saved:", `source="tool-output"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("MCP output missing %q:\n%s", want, out)
		}
	}
	// Truncation footer must sit outside the fenced external-content block.
	closeTagIdx := strings.Index(out, "</tool output_")
	footerIdx := strings.Index(out, "[Output truncated:")
	if closeTagIdx < 0 || footerIdx < 0 || footerIdx < closeTagIdx {
		t.Fatalf("expected truncation footer outside fence, closeTag=%d footer=%d", closeTagIdx, footerIdx)
	}

	match := regexp.MustCompile(`path="(mcp-[^"]+\.txt)"`).FindStringSubmatch(out)
	if len(match) != 2 {
		t.Fatalf("missing saved mcp output path in footer:\n%s", out)
	}
	savedName := match[1]

	// Inspect raw file on disk: must exist, must be redacted and defanged.
	rawDisk, err := os.ReadFile(filepath.Join(home, toolOutputDirName, threadA.ID, savedName))
	if err != nil {
		t.Fatalf("saved MCP file missing: %v", err)
	}
	if strings.Contains(string(rawDisk), secretHeader) {
		t.Fatal("MCP secret leaked into persisted tool-output file")
	}
	if strings.Contains(string(rawDisk), "<system update>") {
		t.Fatal("persisted MCP output was not defanged")
	}

	// Read and search saved output via source="tool-output".
	readBack, _, err := turnA.readFile(ctx, args{"source": toolOutputSourceName, "path": savedName, "offset": float64(440), "limit": float64(30)})
	if err != nil || !strings.Contains(readBack, "MCP_MIDDLE_NEEDLE_7788") {
		t.Fatalf("read_file(source=tool-output) missed middle content: %q, err=%v", readBack, err)
	}
	hits, err := turnA.searchFiles(ctx, args{"source": toolOutputSourceName, "path": savedName, "pattern": "MCP_MIDDLE_NEEDLE_7788"})
	if err != nil || !strings.Contains(hits, "MCP_MIDDLE_NEEDLE_7788") || !strings.Contains(hits, "[secret]") {
		t.Fatalf("search(source=tool-output) failed: %q, err=%v", hits, err)
	}

	// Cross-conversation isolation.
	if _, _, err := turnB.readFile(ctx, args{"source": toolOutputSourceName, "path": savedName}); err == nil {
		t.Fatal("threadB was able to read threadA's saved MCP output")
	}
}

func TestMCPOutputPreservesImagesAndHandlesThresholdsStructuredContentAndErrors(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	home := t.TempDir()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	project, err := repo.CreateProject(ctx, new("MCP Formats"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	pngData := testPNGBytes(t)
	encodedPNG := base64.StdEncoding.EncodeToString(pngData)
	makePart := func(v any) json.RawMessage {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}

	t.Run("image after >50k text is preserved as attachment and never written into tool-output file", func(t *testing.T) {
		active := &turn{
			Runner:       &Runner{Repository: repo, Home: home},
			conversation: core.ConversationView{ID: "thr_mcp_img_mix", ProjectID: project.ID, Role: "thread"},
		}
		bigText := "BIG_PREFIX\n" + strings.Repeat("payload line 0123456789abcdef\n", 2200) + "BIG_SUFFIX"
		if len(bigText) <= 50_000 {
			t.Fatalf("bad test fixture: len=%d", len(bigText))
		}
		out, attachments, err := active.formatMCPResult(ctx, project.ID, mcp.ToolResult{
			Content: []json.RawMessage{
				makePart(args{"type": "text", "text": bigText}),
				makePart(args{"type": "image", "mimeType": "image/png", "data": encodedPNG}),
			},
		}, nil, 2500)
		if err != nil {
			t.Fatalf("formatMCPResult failed: %v", err)
		}
		if len(attachments) != 1 {
			t.Fatalf("expected 1 image attachment after oversized text, got %d", len(attachments))
		}
		att, _ := attachments[0].(args)
		fileID := text(att, "fileId")
		stored, err := (files.Store{Events: repo.Store}).Read(ctx, fileID)
		if err != nil || !bytes.Equal(stored.Data, pngData) {
			t.Fatalf("stored MCP image corrupted: err=%v len=%d", err, len(stored.Data))
		}
		if !strings.Contains(out, "[Image attached]") || !strings.Contains(out, "Full output saved:") {
			t.Fatalf("expected image marker and saved path in output:\n%s", out)
		}
		match := regexp.MustCompile(`path="(mcp-[^"]+\.txt)"`).FindStringSubmatch(out)
		if len(match) != 2 {
			t.Fatalf("missing saved filename:\n%s", out)
		}
		rawDisk, err := os.ReadFile(filepath.Join(home, toolOutputDirName, "thr_mcp_img_mix", match[1]))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(rawDisk), encodedPNG) || bytes.Contains(rawDisk, pngData) {
			t.Fatal("binary or base64 image data must not be persisted into tool-output text file")
		}
	})

	t.Run("image-only MCP result does not create tool-output file", func(t *testing.T) {
		active := &turn{
			Runner:       &Runner{Repository: repo, Home: home},
			conversation: core.ConversationView{ID: "thr_mcp_img_only", ProjectID: project.ID, Role: "thread"},
		}
		out, attachments, err := active.formatMCPResult(ctx, project.ID, mcp.ToolResult{
			Content: []json.RawMessage{
				makePart(args{"type": "image", "mimeType": "image/png", "data": encodedPNG}),
			},
		}, nil, 2500)
		if err != nil {
			t.Fatalf("formatMCPResult failed: %v", err)
		}
		if len(attachments) != 1 || !strings.Contains(out, "[Image attached]") || strings.Contains(out, "Output truncated") {
			t.Fatalf("unexpected image-only result: out=%q attachments=%+v", out, attachments)
		}
		if _, err := os.Stat(filepath.Join(home, toolOutputDirName, "thr_mcp_img_only")); !os.IsNotExist(err) {
			t.Fatalf("expected no tool-output file for image-only MCP response, stat err=%v", err)
		}
	})

	t.Run("structuredContent exceeding threshold spills to tool-output and is searchable", func(t *testing.T) {
		active := &turn{
			Runner:       &Runner{Repository: repo, Home: home},
			conversation: core.ConversationView{ID: "thr_mcp_struct", ProjectID: project.ID, Role: "thread"},
		}
		structured := `{"head":"ok","records":[` + strings.Repeat(`{"item":"padding-value-0123456789"},`, 200) + `{"needle":"STRUCTURED_NEEDLE_99"},` + strings.Repeat(`{"item":"padding-value-9876543210"},`, 200) + `{"tail":"done"}]}`
		out, _, err := active.formatMCPResult(ctx, project.ID, mcp.ToolResult{
			StructuredContent: json.RawMessage(structured),
		}, nil, 2000)
		if err != nil {
			t.Fatalf("formatMCPResult(structured) failed: %v", err)
		}
		if strings.Contains(out, "STRUCTURED_NEEDLE_99") || !strings.Contains(out, `"tail":"done"`) {
			t.Fatalf("unexpected structured preview:\n%s", out)
		}
		match := regexp.MustCompile(`path="(mcp-[^"]+\.txt)"`).FindStringSubmatch(out)
		if len(match) != 2 {
			t.Fatalf("missing saved filename for structuredContent:\n%s", out)
		}
		hits, err := active.searchFiles(ctx, args{"source": toolOutputSourceName, "path": match[1], "pattern": "STRUCTURED_NEEDLE_99"})
		if err != nil || !strings.Contains(hits, "STRUCTURED_NEEDLE_99") {
			t.Fatalf("search structuredContent failed: %q, err=%v", hits, err)
		}
	})

	t.Run("IsError with oversized stack trace still persists and returns error", func(t *testing.T) {
		active := &turn{
			Runner:       &Runner{Repository: repo, Home: home},
			conversation: core.ConversationView{ID: "thr_mcp_err", ProjectID: project.ID, Role: "thread"},
		}
		errBody := "ERR_START\n" + strings.Repeat("stack frame line 0123456789\n", 150) + "ROOT_CAUSE_NEEDLE\n" + strings.Repeat("trailing frame 0123456789\n", 150) + "ERR_END"
		out, _, err := active.formatMCPResult(ctx, project.ID, mcp.ToolResult{
			Content: []json.RawMessage{makePart(args{"type": "text", "text": errBody})},
			IsError: true,
		}, nil, 2000)
		if err == nil {
			t.Fatal("expected error for IsError MCP result")
		}
		if !strings.HasPrefix(out, "The external tool reported an error.\n") {
			t.Fatalf("missing MCP error prefix:\n%s", out)
		}
		match := regexp.MustCompile(`path="(mcp-[^"]+\.txt)"`).FindStringSubmatch(out)
		if len(match) != 2 {
			t.Fatalf("expected oversized MCP error to persist:\n%s", out)
		}
		hits, searchErr := active.searchFiles(ctx, args{"source": toolOutputSourceName, "path": match[1], "pattern": "ROOT_CAUSE_NEEDLE"})
		if searchErr != nil || !strings.Contains(hits, "ROOT_CAUSE_NEEDLE") {
			t.Fatalf("search persisted MCP error failed: %q, %v", hits, searchErr)
		}
	})

	t.Run("exact UTF-16 threshold boundary", func(t *testing.T) {
		active := &turn{
			Runner:       &Runner{Repository: repo, Home: home},
			conversation: core.ConversationView{ID: "thr_mcp_edge", ProjectID: project.ID, Role: "thread"},
		}
		atLimit := strings.Repeat("文", 2000) // 6000 UTF-8 bytes, exactly 2000 UTF-16 units
		outAt, _, err := active.formatMCPResult(ctx, project.ID, mcp.ToolResult{
			Content: []json.RawMessage{makePart(args{"type": "text", "text": atLimit})},
		}, nil, 2000)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(outAt, "Output truncated") {
			t.Fatalf("unexpected truncation at exact UTF-16 limit: %q", outAt)
		}
		if _, statErr := os.Stat(filepath.Join(home, toolOutputDirName, "thr_mcp_edge")); !os.IsNotExist(statErr) {
			t.Fatalf("expected no persisted file at exact UTF-16 limit, stat err=%v", statErr)
		}

		overLimit := strings.Repeat("文", 2001)
		outOver, _, err := active.formatMCPResult(ctx, project.ID, mcp.ToolResult{
			Content: []json.RawMessage{makePart(args{"type": "text", "text": overLimit})},
		}, nil, 2000)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(outOver, "Full output saved:") {
			t.Fatalf("expected persistence at limit+1 UTF-16 units: %q", outOver)
		}
	})
}

func TestNoWorkspaceProjectExposesToolOutputReadersForMCP(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	home := t.TempDir()
	repo, store, project := openTestEnv(t)
	thread, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "MCP without workspace"})
	if err != nil {
		t.Fatal(err)
	}
	conv := core.ConversationView{ID: thread.ID, ProjectID: project.ID, Role: "thread"}
	if _, err := repo.PostMessage(ctx, project.ID, core.MessageInput{
		ConversationID: conv.ID, Author: "user", Content: "查大响应",
	}); err != nil {
		t.Fatal(err)
	}
	turnID, err := repo.StartScheduledTurn(ctx, conv.ID, "mock")
	if err != nil {
		t.Fatal(err)
	}

	var active *turn
	fakeMCP := readOnlySpec("mcp__ext__dump", "Return large dump", args{}, nil, func(_ context.Context, _ args) (string, error) {
		body := "HEAD\n" + strings.Repeat("line padding 0123456789\n", 120) + "NEEDLE_NO_WS\n" + strings.Repeat("line padding 9876543210\n", 120) + "TAIL\n"
		res, _, err := active.formatMCPResult(ctx, project.ID, mcp.ToolResult{
			Content: []json.RawMessage{json.RawMessage(`{"type":"text","text":` + mustJSON(t, body) + `}`)},
		}, nil, 2000)
		return res, err
	})

	const providerName = "mock"
	info := sdk.ModelProviderInfo{Kind: providerName, Program: true}
	registry := models.New()
	var sawTools []sdk.Tool
	var savedPath string
	step := 0
	if _, err := registry.Register(sdk.ModelProvider{
		Info: info,
		Stream: func(_ context.Context, _ map[string]any, req sdk.Request) iter.Seq[sdk.Part] {
			current := step
			step++
			if current == 0 {
				sawTools = append(sawTools, req.Tools...)
			}
			// Extract saved filename from the previous tool result message.
			for _, msg := range req.Messages {
				if msg.Role == "tool" {
					if m := regexp.MustCompile(`path="(mcp-[^"]+\.txt)"`).FindStringSubmatch(msg.Content); len(m) == 2 {
						savedPath = m[1]
					}
				}
			}
			return func(yield func(sdk.Part) bool) {
				switch current {
				case 0:
					yield(makeCall("c1", "mcp__ext__dump", args{}))
					yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
				case 1:
					yield(makeCall("c2", "search", args{"source": toolOutputSourceName, "path": savedPath, "pattern": "NEEDLE_NO_WS"}))
					yield(makeCall("c3", "read_file", args{"path": "missing.txt"}))
					yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
				default:
					yield(sdk.Part{Type: "finish", Reason: "stop"})
				}
			}
		},
	}); err != nil {
		t.Fatal(err)
	}

	active = &turn{
		Runner:       &Runner{Repository: repo, Settings: store, Models: registry, Home: home},
		id:           turnID,
		external:     []tool{fakeMCP},
		conversation: conv,
	}
	if err := active.run(ctx, &settings.ResolvedModel{Provider: info, Model: providerName, Label: providerName}); err != nil {
		t.Fatalf("turn.run failed: %v", err)
	}
	if !hasSDKTool(sawTools, "read_file") || !hasSDKTool(sawTools, "search") {
		t.Fatalf("expected tool-output read_file and search tools to be registered for no-workspace MCP project")
	}
	if savedPath == "" {
		t.Fatal("expected MCP call to persist tool output file")
	}

	entries, err := repo.ListTranscript(ctx, conv.ID, core.TranscriptOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var searchRes, badReadRes string
	var badReadErr bool
	for _, entry := range entries {
		if entry["kind"] != "tool" {
			continue
		}
		switch text(entry, "toolCallId") {
		case "c2":
			searchRes = text(entry, "content")
		case "c3":
			badReadRes = text(entry, "content")
			badReadErr, _ = entry["isError"].(bool)
		}
	}
	if !strings.Contains(searchRes, "NEEDLE_NO_WS") {
		t.Fatalf("expected search(source=tool-output) to find needle in no-workspace project, got %q", searchRes)
	}
	if !badReadErr || !strings.Contains(badReadRes, `source="tool-output"`) {
		t.Fatalf("expected missing source error without panic, got err=%v content=%q", badReadErr, badReadRes)
	}
}

func hasSDKTool(tools []sdk.Tool, name string) bool {
	for _, t := range tools {
		if t.Name == name {
			return true
		}
	}
	return false
}
