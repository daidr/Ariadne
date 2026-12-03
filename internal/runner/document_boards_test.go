package runner

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/daidr/Ariadne/internal/collab"
	"github.com/daidr/Ariadne/internal/core"
)

func TestModelChangesEmbeddedBoardWithoutReplacingDrawings(t *testing.T) {
	t.Parallel()
	base := "# Plan\n\n" + boardFence("dou-whiteboard", `{"height":390,"board":{"version":1,"nodes":[{"id":"ink","type":"ink","x":30,"y":60,"data":{"points":[{"x":0,"y":0}]}},{"id":"todo","type":"sticky","x":160,"y":80,"data":{"text":"Before"}}],"edges":[]}}`)
	view := documentView(base)
	if strings.Contains(view, "points") || !strings.Contains(view, `"kind":"drawing"`) || strings.Contains(view, "dou-whiteboard") {
		t.Fatal(view)
	}
	unchanged, err := documentFromView(view, base, false)
	if err != nil || unchanged != base {
		t.Fatal(unchanged, err)
	}
	changed, err := documentFromView(strings.Replace(view, "Before", "After", 1), base, false)
	if err != nil {
		t.Fatal(err)
	}
	part := markdownParts(changed)[1]
	var board embeddedBoard
	if err := json.Unmarshal([]byte(part.body), &board); err != nil {
		t.Fatal(err)
	}
	items := boardItems(board.Board.Nodes)
	if board.Height != 390 || text(objectField(items["todo"], "data"), "text") != "After" ||
		objectField(items["ink"], "data")["points"] == nil || asNumber(items["ink"]["x"]) != 30 {
		t.Fatalf("edit lost saved board fields: %s", part.body)
	}
	preview, err := documentFromView("Start\n\n```whiteboard\n{", "", true)
	if err != nil || preview != "Start\n\n"+boardPlaceholder {
		t.Fatal(preview, err)
	}
	if _, err := documentFromView("Start\n\n```whiteboard\n{", "", false); err == nil {
		t.Fatal("unfinished whiteboard accepted as a saved edit")
	}
}

func TestBoardCommentAndPinCommitTogether(t *testing.T) {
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
	agent := &turn{Runner: &Runner{Repository: repo, Rooms: rooms}, conversation: core.ConversationView{
		ID: project.CoordinatorID, ProjectID: project.ID, Role: "coordinator",
	}}
	artifact, err := repo.CreateArtifact(ctx, project.ID, core.NewArtifact{Kind: "whiteboard", Title: "Board", Author: "user",
		Content: `{"version":1,"nodes":[{"id":"note","type":"sticky","x":30,"y":60,"data":{"text":"todo"}}],"edges":[]}`})
	if err != nil {
		t.Fatal(err)
	}
	input := args{"artifactId": artifact.ID, "on": "note", "at": args{"x": 0.8, "y": 0.1}}
	if _, err := agent.commentArtifact(ctx, input); err == nil {
		t.Fatal("empty comment accepted")
	}
	current, err := repo.GetArtifact(ctx, artifact.ID, nil)
	if err != nil || current.Version != artifact.Version {
		t.Fatal("invalid comment changed the board", current, err)
	}
	input["body"] = "Please review this point"
	result, err := agent.commentArtifact(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	var reply args
	if err := json.Unmarshal([]byte(result), &reply); err != nil {
		t.Fatal(err)
	}
	id := text(reply, "commentThread")
	current, err = repo.GetArtifact(ctx, artifact.ID, nil)
	if err != nil || current.Version != artifact.Version+1 || !strings.Contains(current.Content, id) || !strings.Contains(current.Content, `"x":0.8`) {
		t.Fatal("pin did not persist", current, err)
	}
	threads, err := repo.ListArtifactComments(ctx, artifact.ID)
	if err != nil || len(threads) != 1 || threads[0]["id"] != id {
		t.Fatal("comment did not persist", threads, err)
	}
}

func TestBoardLayoutRanksAndRoutesPastIntermediateItems(t *testing.T) {
	t.Parallel()
	board := whiteboard{Version: 1, Nodes: []args{}, Edges: []args{}}
	err := board.change([]args{{"id": "review"}, {"id": "publish"}, {"id": "draft"}},
		[]args{{"id": "skip", "from": "draft", "to": "publish"}, {"from": "draft", "to": "review"}, {"from": "review", "to": "publish"}},
		nil, nil, "down", false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	items := boardItems(board.Nodes)
	if bounds(items["draft"]).y >= bounds(items["review"]).y || bounds(items["review"]).y >= bounds(items["publish"]).y {
		t.Fatal("items are not ranked along their connectors", board.Nodes)
	}
	if points, ok := boardItems(board.Edges)["skip"]["points"].([]args); !ok || len(points) != 2 || asNumber(points[0]["x"]) <= bounds(items["review"]).x+bounds(items["review"]).w {
		t.Fatal("long connector was not routed outside the middle rank", board.Edges)
	}
}

func TestBoardLayoutBreaksCycleFromSourcesAndRoutesBackEdgeCleanly(t *testing.T) {
	t.Parallel()
	// Mirror real restart state-machine graph where `quiet` appears before `waiting` in JSON.
	board := whiteboard{Version: 1, Nodes: []args{}, Edges: []args{}}
	err := board.change(
		[]args{
			{"id": "ready", "text": "预约重启"},
			{"id": "quiet", "text": "安静窗口倒计时"},
			{"id": "atomic", "text": "原子提交重启"},
			{"id": "waiting", "text": "等待活跃任务结束"},
			{"id": "now", "text": "立即重启"},
			{"id": "reset", "text": "重置计时器"},
			{"id": "done", "text": "服务重启完成"},
		},
		[]args{
			{"id": "b1", "from": "ready", "to": "waiting", "label": "默认预约"},
			{"id": "b2", "from": "ready", "to": "now", "label": "主动点击"},
			{"id": "b3", "from": "waiting", "to": "quiet", "label": "全部空闲"},
			{"id": "b4", "from": "quiet", "to": "reset", "label": "新活动"},
			{"id": "b5", "from": "reset", "to": "waiting", "label": "继续等待"},
			{"id": "b6", "from": "quiet", "to": "atomic", "label": "安静窗口届满"},
			{"id": "b7", "from": "atomic", "to": "done"},
			{"id": "b8", "from": "now", "to": "done"},
		},
		nil, nil, "down", false, nil, nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	items := boardItems(board.Nodes)
	if bounds(items["ready"]).y >= bounds(items["waiting"]).y ||
		bounds(items["waiting"]).y >= bounds(items["quiet"]).y ||
		bounds(items["quiet"]).y >= bounds(items["reset"]).y ||
		bounds(items["atomic"]).y >= bounds(items["done"]).y {
		t.Fatalf("DFS source-first ranking broke main forward flow: %+v", board.Nodes)
	}
	edges := boardItems(board.Edges)
	for _, id := range []string{"b1", "b2", "b3", "b4", "b6", "b7", "b8"} {
		e := edges[id]
		if text(objectField(e, "source"), "port") != "bottom" || text(objectField(e, "target"), "port") != "top-in" {
			t.Fatalf("forward edge %s flipped ports: source=%v target=%v", id, e["source"], e["target"])
		}
	}
	back := edges["b5"]
	if text(objectField(back, "source"), "port") != "top" || text(objectField(back, "target"), "port") != "bottom-in" {
		t.Fatalf("back-edge b5 ports = (%v -> %v), want (top -> bottom-in)", back["source"], back["target"])
	}
	backPts := boardEdgePoints(back)
	if len(backPts) != 2 {
		t.Fatalf("back-edge b5 expected 2 outer-lane waypoints, got %v", backPts)
	}
	skipPts := boardEdgePoints(edges["b8"])
	if len(skipPts) != 2 {
		t.Fatalf("forward skip edge b8 expected 2 outer-lane waypoints, got %v", skipPts)
	}
	// Back-edge and forward skip edge should separate onto opposite sides of intermediate ranks.
	quietBox := bounds(items["quiet"])
	if !((backPts[0].x < quietBox.x && skipPts[0].x > quietBox.x+quietBox.w) ||
		(backPts[0].x > quietBox.x+quietBox.w && skipPts[0].x < quietBox.x)) {
		t.Fatalf("expected back-edge (x=%.1f) and forward skip edge (x=%.1f) on opposite sides of quiet (x=%.1f..%.1f)",
			backPts[0].x, skipPts[0].x, quietBox.x, quietBox.x+quietBox.w)
	}
	if probs := board.problems(); len(probs) > 0 {
		t.Fatalf("expected zero layout problems on cyclic flowchart, got %v", probs)
	}
}

func TestBoardLayoutFanOutFanInNeverFlipsPorts(t *testing.T) {
	t.Parallel()
	board := whiteboard{Version: 1, Nodes: []args{}, Edges: []args{}}
	err := board.change(
		[]args{
			{"id": "proj", "text": "Event Projector"},
			{"id": "t1", "text": "model_stats"},
			{"id": "t2", "text": "tool_stats"},
			{"id": "t3", "text": "conv_stats"},
			{"id": "t4", "text": "signal_stats"},
			{"id": "rpc", "text": "Insights RPC"},
		},
		[]args{
			{"id": "e1", "from": "proj", "to": "t1"},
			{"id": "e2", "from": "proj", "to": "t2"},
			{"id": "e3", "from": "proj", "to": "t3"},
			{"id": "e4", "from": "proj", "to": "t4"},
			{"id": "e5", "from": "t1", "to": "rpc"},
			{"id": "e6", "from": "t2", "to": "rpc"},
			{"id": "e7", "from": "t3", "to": "rpc"},
			{"id": "e8", "from": "t4", "to": "rpc"},
		},
		nil, nil, "down", false, nil, nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, edge := range board.Edges {
		if text(objectField(edge, "source"), "port") != "bottom" || text(objectField(edge, "target"), "port") != "top-in" {
			t.Fatalf("edge %s flipped port: %+v", text(edge, "id"), edge)
		}
	}
	if probs := board.problems(); len(probs) > 0 {
		t.Fatalf("expected zero problems for fan-out/fan-in layout, got %v", probs)
	}
}

func TestBoardLayoutBidirectionalPairSeparatesReturnEdge(t *testing.T) {
	t.Parallel()
	board := whiteboard{Version: 1, Nodes: []args{}, Edges: []args{}}
	err := board.change(
		[]args{{"id": "a", "text": "提交审核"}, {"id": "b", "text": "修订返工"}},
		[]args{
			{"id": "fwd", "from": "a", "to": "b", "label": "送审"},
			{"id": "rev", "from": "b", "to": "a", "label": "退回"},
		},
		nil, nil, "down", false, nil, nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	edges := boardItems(board.Edges)
	if len(boardEdgePoints(edges["fwd"])) != 0 {
		t.Fatalf("expected forward edge to stay direct, got %v", edges["fwd"]["points"])
	}
	if pts := boardEdgePoints(edges["rev"]); len(pts) != 1 {
		t.Fatalf("expected adjacent return edge in bidirectional pair to route via 1 side waypoint, got %v", pts)
	}
	if probs := board.problems(); len(probs) > 0 {
		t.Fatalf("expected zero problems for bidirectional pair, got %v", probs)
	}
}

func TestEmbeddedBoardAutoHeightRespectsPaddingAndEdgeWaypoints(t *testing.T) {
	t.Parallel()
	view := "```whiteboard\n" + `{
		"direction": "right",
		"items": [
			{"id":"n1","text":"事件写入"},
			{"id":"n2","text":"增量缓冲"},
			{"id":"n3","text":"批处理投影"},
			{"id":"n4","text":"快照表"},
			{"id":"n5","text":"查询接口"},
			{"id":"n6","text":"前端展示"}
		],
		"connectors": [
			{"id":"c1","from":"n1","to":"n2","label":"Append 事务内"},
			{"id":"c2","from":"n2","to":"n3"},
			{"id":"c3","from":"n3","to":"n4"},
			{"id":"c4","from":"n4","to":"n5"},
			{"id":"c5","from":"n5","to":"n6"},
			{"id":"c6","from":"n6","to":"n2","label":"回溯重试"}
		]
	}` + "\n```"
	stored, err := documentFromView(view, "", false)
	if err != nil {
		t.Fatal(err)
	}
	part := markdownParts(stored)[0]
	var eb embeddedBoard
	if err := json.Unmarshal([]byte(part.body), &eb); err != nil {
		t.Fatal(err)
	}
	if eb.Height < 200 {
		t.Fatalf("expected embedded horizontal board height >= 200 to avoid over-compression, got %d", eb.Height)
	}
	items := boardItems(eb.Board.Nodes)
	// Per-rank gap: unlabeled gap n2->n3 should stay tighter than labeled gap n1->n2.
	gap1 := bounds(items["n2"]).x - (bounds(items["n1"]).x + bounds(items["n1"]).w)
	gap2 := bounds(items["n3"]).x - (bounds(items["n2"]).x + bounds(items["n2"]).w)
	if gap2 >= gap1 {
		t.Fatalf("expected unlabeled gap n2->n3 (%.1f) to be narrower than labeled gap n1->n2 (%.1f)", gap2, gap1)
	}
	if probs := eb.Board.problems(); len(probs) > 0 {
		t.Fatalf("expected zero layout problems, got %v", probs)
	}
}

func TestArtifactProblemsDetectsCurvedCrossingAndCJKLabelOverlap(t *testing.T) {
	t.Parallel()
	// Flipped side port curve bowing through an intermediate node (missed by straight-chord checks).
	board := whiteboard{
		Version: 1,
		Nodes: []args{
			{"id": "top", "type": "shape", "x": 300.0, "y": 0.0, "width": 160.0, "height": 90.0, "data": args{"text": "Top"}},
			{"id": "mid", "type": "shape", "x": 140.0, "y": 130.0, "width": 140.0, "height": 110.0, "data": args{"text": "Mid"}},
			{"id": "left", "type": "shape", "x": 0.0, "y": 150.0, "width": 110.0, "height": 90.0, "data": args{"text": "Left"}},
		},
		Edges: []args{
			{
				"id":     "e1",
				"source": args{"node": "top", "port": "left"},
				"target": args{"node": "left", "port": "right-in"},
				"data":   args{"route": "curve"},
			},
		},
	}
	probs := board.problems()
	if !slices.ContainsFunc(probs, func(p string) bool { return strings.Contains(p, `connector "e1" runs through item "mid"`) }) {
		t.Fatalf("expected curved crossing through mid to be detected, got %v", probs)
	}

	// Two adjacent edges with wide CJK labels placed 95px apart horizontally (overlap with real CJK width ~112px).
	labelBoard := whiteboard{
		Version: 1,
		Nodes: []args{
			{"id": "a1", "type": "shape", "x": 0.0, "y": 0.0, "width": 80.0, "height": 60.0, "data": args{"text": "A1"}},
			{"id": "b1", "type": "shape", "x": 0.0, "y": 160.0, "width": 80.0, "height": 60.0, "data": args{"text": "B1"}},
			{"id": "a2", "type": "shape", "x": 95.0, "y": 0.0, "width": 80.0, "height": 60.0, "data": args{"text": "A2"}},
			{"id": "b2", "type": "shape", "x": 95.0, "y": 160.0, "width": 80.0, "height": 60.0, "data": args{"text": "B2"}},
		},
		Edges: []args{
			{"id": "l1", "source": args{"node": "a1", "port": "bottom"}, "target": args{"node": "b1", "port": "top-in"}, "label": "并发投递状态变更", "data": args{"route": "straight"}},
			{"id": "l2", "source": args{"node": "a2", "port": "bottom"}, "target": args{"node": "b2", "port": "top-in"}, "label": "并发投递离线通知", "data": args{"route": "straight"}},
		},
	}
	labelProbs := labelBoard.problems()
	if !slices.ContainsFunc(labelProbs, func(p string) bool { return strings.Contains(p, `the labels of connectors "l1" and "l2" overlap`) }) {
		t.Fatalf("expected CJK label overlap to be detected, got %v", labelProbs)
	}
}
