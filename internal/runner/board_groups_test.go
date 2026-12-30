package runner

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"slices"
	"strings"
	"testing"

	"github.com/daidr/Ariadne/internal/collab"
	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/files"
	"github.com/daidr/Ariadne/internal/trace"
	"github.com/daidr/Ariadne/internal/transcript"
)

func TestWhiteboardFeedbackModelInput(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		picks []string
	}{
		{"comment alone", []string{}},
		{"partial answer", []string{"files"}},
		{"multiple manual picks including one recommendation", []string{"files", "photos"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
			if err != nil {
				t.Fatal(err)
			}
			defer repo.Close()
			project, err := repo.CreateProject(ctx, new("Fixture"), core.ProjectStart{})
			if err != nil {
				t.Fatal(err)
			}
			board := whiteboard{Version: 1, Edges: []args{}, Nodes: []args{
				{"id": "sync", "type": "group", "data": args{"label": "Sync", "round": 1, "pick": "many"}},
				{"id": "photos", "type": "option", "parent": "sync", "data": args{"title": "Photos", "recommended": true}},
				{"id": "notes", "type": "option", "parent": "sync", "data": args{"title": "Notes", "recommended": true}},
				{"id": "files", "type": "option", "parent": "sync", "data": args{"title": "Files"}},
				{"id": "policy", "type": "group", "data": args{"label": "Policy", "round": 1, "pick": "one"}},
				{"id": "overwrite", "type": "option", "parent": "policy", "data": args{"title": "Overwrite", "recommended": true}},
			}}
			for i, node := range board.Nodes {
				node["x"], node["y"] = 0, i*200
			}
			initial, _ := json.Marshal(board)
			a, err := repo.CreateArtifact(ctx, project.ID, core.NewArtifact{Kind: "whiteboard", Title: "Sync setup", Author: project.CoordinatorID, Content: string(initial)})
			if err != nil {
				t.Fatal(err)
			}
			byID := boardItems(board.Nodes)
			// A deselection used to round-trip through shared JSON as an empty object.
			objectField(byID["overwrite"], "data")["chosen"] = args{}
			items, _ := board.summary(false)
			if _, present := boardItems(items)["overwrite"]["chosen"]; present {
				t.Fatal("read_artifact must not show a cleared answer as chosen")
			}
			for _, id := range tc.picks {
				objectField(byID[id], "data")["chosen"] = true
			}
			byID["policy"]["commentPins"] = args{"question": args{"x": 0.2, "y": 0.3}}
			draft, _ := json.Marshal(board)
			updated, err := repo.ReviseArtifact(ctx, a.ID, core.ArtifactRevision{Author: "user", BaseVersion: &a.Version, Content: string(draft), Shared: true})
			if err != nil {
				t.Fatal(err)
			}
			const question = "What does the second question mean?"
			if _, err := repo.CommentOnArtifact(ctx, a.ID, "user", args{"type": "create", "threadId": "question", "commentId": "comment", "anchor": args{"node": "policy"}, "body": question}); err != nil {
				t.Fatal(err)
			}
			checkBaseline := func(version int64, notes int) {
				t.Helper()
				detail, err := repo.GetArtifactDetail(ctx, a.ID, nil, false, 0, "")
				if err != nil {
					t.Fatal(err)
				}
				if b := detail.WhiteboardBaseline; b == nil || b.Version != version || b.PendingComments != notes {
					t.Fatalf("expected baseline version %d with %d notes, got %+v", version, notes, b)
				}
			}
			checkBaseline(a.Version, 1)
			if fb, err := repo.SendAutoPendingArtifactFeedback(ctx, a.ID, nil); err != nil || fb != nil {
				t.Fatalf("idle send: %v, %v", fb, err)
			}
			// The comment must not go out separately or with a stale pick when the
			// send request arrives before the last selection update.
			mismatch := []string{}
			if len(tc.picks) == 0 {
				mismatch = []string{"files"}
			}
			submission := core.FeedbackSubmission{Explicit: true, Selection: &core.WhiteboardSelection{OptionIDs: mismatch}}
			if fb, err := repo.SubmitArtifactFeedback(ctx, a.ID, nil, submission); err != nil || fb != nil {
				t.Fatalf("out-of-sync send: %v, %v", fb, err)
			}
			checkBaseline(a.Version, 1)
			submission.Selection = &core.WhiteboardSelection{OptionIDs: tc.picks, Baseline: &core.WhiteboardFeedbackBaseline{Version: a.Version, PendingComments: 1}}
			if fb, err := repo.SubmitArtifactFeedback(ctx, a.ID, nil, submission); err != nil || fb == nil {
				t.Fatalf("explicit send: %v, %v", fb, err)
			}
			checkBaseline(updated.Version, 0)
			if fb, err := repo.SendPendingArtifactFeedback(ctx, a.ID, nil); err != nil || fb != nil {
				t.Fatalf("unchanged resubmission: %v, %v", fb, err)
			}
			rows, err := repo.ListTranscript(ctx, project.CoordinatorID, core.TranscriptOptions{ModelContext: true})
			if err != nil {
				t.Fatal(err)
			}
			entries := make([]transcript.Entry, 0, len(rows))
			for _, row := range rows {
				entries = append(entries, row)
			}
			options, title := trace.ModelInput(ctx, repo, project.ID, nil, true)
			var input string
			for _, msg := range transcript.ToMessages(entries, title, options) {
				input += msg.Content
			}
			if strings.Count(input, question) != 1 || strings.Contains(input, "They picked") != (len(tc.picks) > 0) {
				t.Fatalf("unexpected answers or missing comment in model input: %s", input)
			}
			for _, id := range []string{"files", "photos", "notes", "overwrite"} {
				if strings.Contains(input, "("+id+")") != slices.Contains(tc.picks, id) {
					t.Errorf("expected only %v in model input: %s", tc.picks, input)
				}
			}
			if ok, err := repo.WithdrawArtifactFeedback(ctx, a.ID, 1); err != nil || !ok {
				t.Fatalf("withdraw: %t, %v", ok, err)
			}
			checkBaseline(a.Version, 1)
		})
	}
}

func TestWhiteboardNewRoundDoesNotConfirmAnAnswerClearedSinceBaseVersion(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	project, err := repo.CreateProject(ctx, new("Fixture"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	initial := `{"version":1,"nodes":[
		{"id":"layout","type":"group","x":0,"y":0,"data":{"label":"Layout","round":1,"pick":"one"}},
		{"id":"list","type":"option","x":20,"y":50,"parent":"layout","data":{"title":"List","recommended":true,"chosen":false}}
	],"edges":[]}`
	a, err := repo.CreateArtifact(ctx, project.ID, core.NewArtifact{Kind: "whiteboard", Title: "Layout", Author: project.CoordinatorID, Content: initial})
	if err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{strings.Replace(initial, `"chosen":false`, `"chosen":true`, 1), initial} {
		a, err = repo.ReviseArtifact(ctx, a.ID, core.ArtifactRevision{Author: "user", BaseVersion: &a.Version, Content: content, Shared: true})
		if err != nil {
			t.Fatal(err)
		}
	}
	rooms := collab.NewRooms(repo, nil)
	defer rooms.Close()
	agent := &turn{Runner: &Runner{Repository: repo, Rooms: rooms}, conversation: core.ConversationView{ID: project.CoordinatorID, ProjectID: project.ID, Role: "coordinator"}}
	if _, err := agent.updateWhiteboard(ctx, args{
		"artifactId": a.ID, "baseVersion": float64(a.Version - 1), "reason": "Add density",
		"groups":  []any{args{"id": "density", "title": "Density", "round": float64(2), "pick": "one"}},
		"options": []any{args{"id": "compact", "title": "Compact", "group": "density"}},
	}); err != nil {
		t.Fatal(err)
	}
	updated, err := repo.GetArtifact(ctx, a.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	var merged whiteboard
	if err := json.Unmarshal([]byte(updated.Content), &merged); err != nil {
		t.Fatal(err)
	}
	nodes := boardItems(merged.Nodes)
	if objectField(nodes["list"], "data")["chosen"] == true || objectField(nodes["layout"], "data")["confirmed"] == true || core.CountPendingDecisionGroups(updated.Content) != 2 {
		t.Fatalf("expected both questions to stay open after clearing the only pick: %s", updated.Content)
	}
}

func TestWhiteboardDecisionGroupsAndRounds(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	rooms := collab.NewRooms(repo, nil)
	defer rooms.Close()

	project, err := repo.CreateProject(ctx, new("Fixture"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	agent := &turn{
		Runner: &Runner{Repository: repo, Rooms: rooms},
		conversation: core.ConversationView{
			ID:        project.CoordinatorID,
			ProjectID: project.ID,
			Role:      "coordinator",
		},
	}

	// Round 1: create board with 2 decision groups and recommended options.
	created, err := agent.createWhiteboard(ctx, args{
		"title": "Design Decisions",
		"groups": []any{
			args{"id": "grp-nav", "title": "Navigation", "note": "Choose top-level nav", "pick": "one", "round": float64(1)},
			args{"id": "grp-accent", "title": "Accents", "pick": "many", "round": float64(1)},
		},
		"options": []any{
			args{"id": "nav-side", "title": "Sidebar", "group": "grp-nav", "recommended": true, "text": "Collapsible rail"},
			args{"id": "nav-top", "title": "Top Bar", "group": "grp-nav", "text": "Horizontal header"},
			args{"id": "acc-warm", "title": "Warm Amber", "group": "grp-accent", "recommended": true},
			args{"id": "acc-cool", "title": "Cool Slate", "group": "grp-accent"},
		},
	})
	if err != nil {
		t.Fatalf("createWhiteboard failed: %v", err)
	}
	var createReply args
	if err := json.Unmarshal([]byte(created), &createReply); err != nil {
		t.Fatal(err)
	}
	artifactID := text(createReply, "artifactId")
	if artifactID == "" {
		t.Fatalf("missing artifactId in reply: %s", created)
	}

	// The user picks a non-recommended option for Navigation but leaves Accents open.
	initial, err := repo.GetArtifact(ctx, artifactID, nil)
	if err != nil {
		t.Fatal(err)
	}
	var first whiteboard
	if err := json.Unmarshal([]byte(initial.Content), &first); err != nil {
		t.Fatal(err)
	}
	objectField(boardItems(first.Nodes)["nav-top"], "data")["chosen"] = true
	content, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ReviseArtifact(ctx, artifactID, core.ArtifactRevision{Author: "user", BaseVersion: &initial.Version, Content: string(content), Shared: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SendPendingArtifactFeedback(ctx, artifactID, nil); err != nil {
		t.Fatal(err)
	}

	// Round 2: append a new round group via update_whiteboard.
	if _, err := agent.updateWhiteboard(ctx, args{
		"artifactId": artifactID,
		"reason":     "Add round 2 density decision",
		"groups": []any{
			args{"id": "grp-density", "title": "Density", "round": float64(2), "pick": "one"},
		},
		"options": []any{
			args{"id": "den-compact", "title": "Compact", "group": "grp-density", "recommended": true},
			args{"id": "den-airy", "title": "Airy", "group": "grp-density"},
		},
	}); err != nil {
		t.Fatalf("updateWhiteboard round 2 failed: %v", err)
	}

	artifact, err := repo.GetArtifact(ctx, artifactID, nil)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Nodes []struct {
			ID     string         `json:"id"`
			Type   string         `json:"type"`
			Parent string         `json:"parent"`
			Y      float64        `json:"y"`
			Height float64        `json:"height"`
			Data   map[string]any `json:"data"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(artifact.Content), &doc); err != nil {
		t.Fatal(err)
	}
	byID := map[string]int{}
	for i, n := range doc.Nodes {
		byID[n.ID] = i
	}
	navGroup := doc.Nodes[byID["grp-nav"]]
	densityGroup := doc.Nodes[byID["grp-density"]]
	if confirmed, _ := navGroup.Data["confirmed"].(bool); !confirmed {
		t.Fatalf("expected round 1 group grp-nav to be auto-confirmed when round 2 is appended, data=%+v", navGroup.Data)
	}
	if doc.Nodes[byID["grp-accent"]].Data["confirmed"] == true || core.CountPendingDecisionGroups(artifact.Content) != 2 {
		t.Fatal("an unanswered group must remain open alongside round 2")
	}
	if confirmed, _ := densityGroup.Data["confirmed"].(bool); confirmed {
		t.Fatalf("expected round 2 group grp-density to remain unconfirmed, data=%+v", densityGroup.Data)
	}
	if densityGroup.Y < navGroup.Y+navGroup.Height {
		t.Fatalf("expected round 2 group to be placed vertically below round 1 (r1 bottom=%.1f, r2 y=%.1f)", navGroup.Y+navGroup.Height, densityGroup.Y)
	}
	navSide := doc.Nodes[byID["nav-side"]]
	if navSide.Parent != "grp-nav" || navSide.Data["recommended"] != true || navSide.Data["group"] != "grp-nav" {
		t.Fatalf("unexpected option node nav-side: %+v", navSide)
	}

	// read_artifact should summarize group metadata and recommended flag cleanly.
	summary, err := agent.readArtifact(ctx, args{"artifactId": artifactID})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"grp-nav", "grp-density", `"recommended":true`} {
		if !strings.Contains(summary, want) {
			t.Fatalf("expected readArtifact summary to contain %q, got:\n%s", want, summary)
		}
	}
}

func TestWhiteboardStandaloneImagesAndBaselineComparison(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	rooms := collab.NewRooms(repo, nil)
	defer rooms.Close()
	store := files.Store{Events: repo.Store}

	project, err := repo.CreateProject(ctx, new("Fixture"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}

	// Save a tiny valid PNG into the project file store.
	img := image.NewRGBA(image.Rect(0, 0, 120, 80))
	img.Set(0, 0, color.RGBA{R: 60, G: 130, B: 240, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	saved, err := store.Save(ctx, project.ID, "image/png", buf.Bytes(), true)
	if err != nil {
		t.Fatal(err)
	}

	agent := &turn{
		Runner: &Runner{Repository: repo, Rooms: rooms},
		conversation: core.ConversationView{
			ID:        project.CoordinatorID,
			ProjectID: project.ID,
			Role:      "coordinator",
		},
	}

	created, err := agent.createWhiteboard(ctx, args{
		"title": "视觉对照与参考图",
		"items": []any{
			args{"id": "ref-shot", "kind": "image", "file": saved.ID, "alt": "设计参考截图"},
		},
		"groups": []any{
			args{"id": "grp-compare", "title": "首页改动对照", "round": float64(1), "note": "请在图上直接打点评论"},
		},
		"options": []any{
			args{
				"id":             "v-hero",
				"title":          "Hero 区域",
				"group":          "grp-compare",
				"baselineImages": []any{args{"file": saved.ID, "alt": "设计稿"}},
				"images":         []any{args{"file": saved.ID, "alt": "当前实现"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("createWhiteboard failed: %v", err)
	}
	var createReply args
	if err := json.Unmarshal([]byte(created), &createReply); err != nil {
		t.Fatal(err)
	}
	artifactID := text(createReply, "artifactId")
	artifact, err := repo.GetArtifact(ctx, artifactID, nil)
	if err != nil {
		t.Fatal(err)
	}

	var doc struct {
		Nodes []struct {
			ID     string         `json:"id"`
			Type   string         `json:"type"`
			Parent string         `json:"parent"`
			Width  float64        `json:"width"`
			Height float64        `json:"height"`
			Data   map[string]any `json:"data"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(artifact.Content), &doc); err != nil {
		t.Fatal(err)
	}
	byID := map[string]int{}
	for i, n := range doc.Nodes {
		byID[n.ID] = i
	}
	imgNode := doc.Nodes[byID["ref-shot"]]
	if imgNode.Type != "image" {
		t.Fatalf("expected ref-shot to be type image, got %+v", imgNode)
	}
	if src, _ := imgNode.Data["src"].(string); !strings.HasPrefix(src, "/api/files/") {
		t.Fatalf("expected uploaded image src, got %q", src)
	}
	if alt, _ := imgNode.Data["alt"].(string); alt != "设计参考截图" {
		t.Fatalf("expected alt to be preserved, got %q", alt)
	}
	if _, ok := byID["v-hero-baseline-1"]; !ok {
		t.Fatalf("expected side-by-side baseline image node v-hero-baseline-1, got nodes=%+v", byID)
	}
	if _, ok := byID["v-hero-image-1"]; !ok {
		t.Fatalf("expected side-by-side actual image node v-hero-image-1, got nodes=%+v", byID)
	}
}

func TestWhiteboardOptionNoteInsetAndPureTextHeight(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	rooms := collab.NewRooms(repo, nil)
	defer rooms.Close()

	project, err := repo.CreateProject(ctx, new("Fixture"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	agent := &turn{
		Runner: &Runner{Repository: repo, Rooms: rooms},
		conversation: core.ConversationView{
			ID:        project.CoordinatorID,
			ProjectID: project.ID,
			Role:      "coordinator",
		},
	}

	longMixedText := "采用三栏工作台：左侧对话列表 + 中间主内容区 + 右侧产物预览面板，支持 Responsive 自适应折叠与 Keyboard 快捷键切换。\n第二段补充说明：验证中英文混排、全角标点「——」以及多行段落底部不会出现裁切。"
	longNote := "适合高频多任务切换场景，将标题与说明分层展示并支持自动换行，避免溢出到右侧相邻决策卡片。"

	created, err := agent.createWhiteboard(ctx, args{
		"title": "决策选项排版验证",
		"groups": []any{
			args{"id": "grp-1", "title": "方案对比", "pick": "one", "round": float64(1)},
		},
		"options": []any{
			args{
				"id":          "opt-plain",
				"title":       "纯文字方案",
				"group":       "grp-1",
				"recommended": true,
				"text":        longMixedText,
			},
			args{
				"id":    "opt-with-note",
				"title": "带长说明方案",
				"group": "grp-1",
				"note":  longNote,
				"text":  longMixedText,
			},
		},
	})
	if err != nil {
		t.Fatalf("createWhiteboard failed: %v", err)
	}
	var createReply args
	if err := json.Unmarshal([]byte(created), &createReply); err != nil {
		t.Fatal(err)
	}
	artifactID := text(createReply, "artifactId")
	artifact, err := repo.GetArtifact(ctx, artifactID, nil)
	if err != nil {
		t.Fatal(err)
	}

	var board whiteboard
	if err := json.Unmarshal([]byte(artifact.Content), &board); err != nil {
		t.Fatal(err)
	}
	byID := boardItems(board.Nodes)

	optPlain := byID["opt-plain"]
	optWithNote := byID["opt-with-note"]
	if optPlain == nil || optWithNote == nil {
		t.Fatalf("expected option nodes to exist")
	}
	if byID["opt-plain-text"] != nil || byID["opt-with-note-text"] != nil {
		t.Fatalf("expected pure-text options to inline body into option.data.text instead of creating child text nodes")
	}
	if got := text(objectField(optPlain, "data"), "text"); got != longMixedText {
		t.Fatalf("expected opt-plain data.text to hold pure-text body, got %q", got)
	}
	if got := text(objectField(optWithNote, "data"), "text"); got != longMixedText {
		t.Fatalf("expected opt-with-note data.text to hold pure-text body, got %q", got)
	}

	// Plain inline-text option height reserves 40px header + inline body height + 1px bottom border.
	wantBodyH := optionBodyTextHeight(longMixedText, asNumber(optPlain["width"]))
	if got, want := asNumber(optPlain["height"]), 40+wantBodyH+1; got != want || wantBodyH < 150 {
		t.Fatalf("expected plain inline-text option height %.1f (body %.1f >= 150), got %.1f", want, wantBodyH, got)
	}
	// With multi-line note, option reserves >= 88px header inset above the inline body.
	wantNoteInset := optionHeaderInset(longNote, asNumber(optWithNote["width"]))
	if wantNoteInset < 88 {
		t.Fatalf("expected multi-line note inset >= 88, got %.1f", wantNoteInset)
	}
	if got, want := asNumber(optWithNote["height"]), wantNoteInset+wantBodyH+1; got != want {
		t.Fatalf("expected noted inline-text option height %.1f, got %.1f", want, got)
	}
	// Layout problem checker should report zero issues.
	if problems := board.problems(); len(problems) > 0 {
		t.Fatalf("expected zero whiteboard layout problems, got: %v", problems)
	}
	// read_artifact summary should include inline option text.
	summary, err := agent.readArtifact(ctx, args{"artifactId": artifactID})
	if err != nil {
		t.Fatalf("readArtifact failed: %v", err)
	}
	if !strings.Contains(summary, "第二段补充说明") {
		t.Fatalf("expected readArtifact summary to include inline option text, got:\n%s", summary)
	}

	// Updating without passing note preserves existing note inset; clearing note resets inset to 40.
	if _, err := agent.updateWhiteboard(ctx, args{
		"artifactId": artifactID,
		"reason":     "update text while keeping existing note",
		"options": []any{
			args{"id": "opt-with-note", "title": "带长说明方案", "group": "grp-1", "text": "更新后的正文"},
		},
	}); err != nil {
		t.Fatalf("updateWhiteboard preserve note failed: %v", err)
	}
	updatedArt, err := repo.GetArtifact(ctx, artifactID, nil)
	if err != nil {
		t.Fatal(err)
	}
	var updatedBoard whiteboard
	if err := json.Unmarshal([]byte(updatedArt.Content), &updatedBoard); err != nil {
		t.Fatal(err)
	}
	uByID := boardItems(updatedBoard.Nodes)
	updatedBodyH := optionBodyTextHeight("更新后的正文", asNumber(uByID["opt-with-note"]["width"]))
	if got, want := asNumber(uByID["opt-with-note"]["height"]), max(wantNoteInset+updatedBodyH+1, 120.0); got != want {
		t.Fatalf("expected preserved note option height %.1f, got %.1f", want, got)
	}
	if got := text(objectField(uByID["opt-with-note"], "data"), "note"); got != longNote {
		t.Fatalf("expected existing note to be preserved, got %q", got)
	}

	if _, err := agent.updateWhiteboard(ctx, args{
		"artifactId": artifactID,
		"reason":     "clear note",
		"options": []any{
			args{"id": "opt-with-note", "title": "带长说明方案", "group": "grp-1", "note": "", "text": "更新后的正文"},
		},
	}); err != nil {
		t.Fatalf("updateWhiteboard clear note failed: %v", err)
	}
	clearedArt, err := repo.GetArtifact(ctx, artifactID, nil)
	if err != nil {
		t.Fatal(err)
	}
	var clearedBoard whiteboard
	if err := json.Unmarshal([]byte(clearedArt.Content), &clearedBoard); err != nil {
		t.Fatal(err)
	}
	cByID := boardItems(clearedBoard.Nodes)
	if got, want := asNumber(cByID["opt-with-note"]["height"]), max(40+updatedBodyH+1, 120.0); got != want {
		t.Fatalf("expected cleared note option height %.1f, got %.1f", want, got)
	}
	if _, exists := objectField(cByID["opt-with-note"], "data")["note"]; exists {
		t.Fatalf("expected empty note to be deleted from option data")
	}

	// Standalone free-floating text items should omit persisted height so they expand naturally in the canvas.
	if _, err := agent.updateWhiteboard(ctx, args{
		"artifactId": artifactID,
		"reason":     "add standalone text note",
		"items": []any{
			args{"id": "free-note", "kind": "text", "text": longMixedText},
		},
	}); err != nil {
		t.Fatalf("updateWhiteboard standalone text failed: %v", err)
	}
	freeArt, err := repo.GetArtifact(ctx, artifactID, nil)
	if err != nil {
		t.Fatal(err)
	}
	var freeBoard whiteboard
	if err := json.Unmarshal([]byte(freeArt.Content), &freeBoard); err != nil {
		t.Fatal(err)
	}
	freeNode := boardItems(freeBoard.Nodes)["free-note"]
	if freeNode == nil {
		t.Fatalf("expected standalone text node free-note to exist")
	}
	if _, hasHeight := freeNode["height"]; hasHeight {
		t.Fatalf("expected standalone text node to omit fixed height, got %v", freeNode["height"])
	}
	if got := bounds(freeNode).h; got < 100 {
		t.Fatalf("expected bounds() to estimate natural height for text node without stored height, got %.1f", got)
	}
}

func TestWhiteboardOptionWithExternalChildrenKeepsTextChildWithoutOverlap(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	rooms := collab.NewRooms(repo, nil)
	defer rooms.Close()

	project, err := repo.CreateProject(ctx, new("Fixture"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	agent := &turn{
		Runner: &Runner{Repository: repo, Rooms: rooms},
		conversation: core.ConversationView{
			ID:        project.CoordinatorID,
			ProjectID: project.ID,
			Role:      "coordinator",
		},
	}

	res, err := agent.createWhiteboard(ctx, args{
		"title": "含外部子节点的选项测试",
		"options": []any{
			args{
				"id":    "opt-ext",
				"title": "带自定义便签的方案",
				"text":  "初始纯文本正文",
			},
		},
	})
	if err != nil {
		t.Fatalf("createWhiteboard failed: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(res), &out); err != nil {
		t.Fatal(err)
	}
	artifactID := text(out, "artifactId")

	// Simulate a user dragging an external sticky note into the option card and saving the board.
	art, err := repo.GetArtifact(ctx, artifactID, nil)
	if err != nil {
		t.Fatal(err)
	}
	var stickyY float64
	const stickyH = 96.0
	if _, err := rooms.Edit(ctx, artifactID, core.ArtifactRevision{
		Author: "user",
		Reason: "user dropped sticky into option",
	}, &art.Version, func(content string) (string, error) {
		var board whiteboard
		if err := json.Unmarshal([]byte(content), &board); err != nil {
			return "", err
		}
		optNode := boardItems(board.Nodes)["opt-ext"]
		if optNode == nil {
			t.Fatalf("expected opt-ext to exist")
		}
		stickyY = asNumber(optNode["y"]) + 52
		board.Nodes = append(board.Nodes, args{
			"id":     "user-sticky-1",
			"type":   "sticky",
			"parent": "opt-ext",
			"x":      asNumber(optNode["x"]) + 16,
			"y":      stickyY,
			"width":  200.0,
			"height": stickyH,
			"data":   args{"text": "用户拖入的便签"},
		})
		raw, err := json.Marshal(board)
		return string(raw), err
	}); err != nil {
		t.Fatalf("rooms.Edit failed: %v", err)
	}

	// Updating the option with text must preserve a child text node positioned below the sticky note.
	if _, err := agent.updateWhiteboard(ctx, args{
		"artifactId": artifactID,
		"reason":     "update option text with existing external child",
		"options": []any{
			args{
				"id":    "opt-ext",
				"title": "带自定义便签的方案",
				"text":  "更新后的方案说明，应该显示在外部便签下方且不重叠。",
			},
		},
	}); err != nil {
		t.Fatalf("updateWhiteboard failed: %v", err)
	}

	updatedArt, err := repo.GetArtifact(ctx, artifactID, nil)
	if err != nil {
		t.Fatal(err)
	}
	var updatedBoard whiteboard
	if err := json.Unmarshal([]byte(updatedArt.Content), &updatedBoard); err != nil {
		t.Fatal(err)
	}
	byID := boardItems(updatedBoard.Nodes)
	optAfter := byID["opt-ext"]
	textChild := byID["opt-ext-text"]
	if optAfter == nil || textChild == nil {
		t.Fatalf("expected opt-ext and opt-ext-text to exist, got opt=%v text=%v", optAfter != nil, textChild != nil)
	}
	if _, hasInline := objectField(optAfter, "data")["text"]; hasInline {
		t.Fatalf("expected option.data.text to be removed when external children exist")
	}
	if got, wantMin := asNumber(textChild["y"]), stickyY+stickyH+12; got < wantMin {
		t.Fatalf("expected opt-ext-text y >= %.1f below external sticky, got %.1f", wantMin, got)
	}
	if problems := updatedBoard.problems(); len(problems) > 0 {
		t.Fatalf("expected zero layout problems with external child + text child, got %v", problems)
	}
}
