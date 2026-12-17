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
	backSrcPort, backDstPort := text(objectField(back, "source"), "port"), text(objectField(back, "target"), "port")
	if !((backSrcPort == "left" && backDstPort == "left-in") || (backSrcPort == "right" && backDstPort == "right-in")) {
		t.Fatalf("back-edge b5 ports = (%v -> %v), want outer side ports (left/right)", back["source"], back["target"])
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
	rev := edges["rev"]
	revSrcPort, revDstPort := text(objectField(rev, "source"), "port"), text(objectField(rev, "target"), "port")
	if !((revSrcPort == "right" && revDstPort == "right-in") || (revSrcPort == "left" && revDstPort == "left-in")) {
		t.Fatalf("expected adjacent return edge in bidirectional pair to use outer side ports, got %v -> %v", rev["source"], rev["target"])
	}
	if pts := boardEdgePoints(rev); len(pts) != 2 || pts[0].x != pts[1].x {
		t.Fatalf("expected adjacent return edge in bidirectional pair to route via 2 aligned outer-lane waypoints, got %v", pts)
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

func TestEmbeddedBoardEditPreservesDirectionAndWaypoints(t *testing.T) {
	t.Parallel()
	// 1) Horizontal fan-out board edited via documentView (which omits direction):
	//    editing text/labels or running relayout:true must preserve horizontal direction and ports.
	horizView := "```whiteboard\n" + `{
		"direction": "right",
		"items": [
			{"id":"a","text":"入口节点"},
			{"id":"b","text":"上分支"},
			{"id":"m","text":"中分支"},
			{"id":"c","text":"下分支"},
			{"id":"d","text":"汇聚输出"}
		],
		"connectors": [
			{"id":"e1","from":"a","to":"b","label":"分支一"},
			{"id":"e2","from":"a","to":"m","label":"分支二"},
			{"id":"e3","from":"a","to":"c","label":"分支三"},
			{"id":"e4","from":"b","to":"d"},
			{"id":"e5","from":"m","to":"d"},
			{"id":"e6","from":"c","to":"d"}
		]
	}` + "\n```"
	storedHoriz, err := documentFromView(horizView, "", false)
	if err != nil {
		t.Fatal(err)
	}
	modelHoriz := documentView(storedHoriz)
	if strings.Contains(modelHoriz, `"direction"`) {
		t.Fatalf("expected documentView to omit direction, got %s", modelHoriz)
	}
	// Grow node a's text and change a connector label without specifying direction.
	editedHorizView := strings.Replace(modelHoriz, "入口节点", "入口分发调度网关节点（扩展文本）", 1)
	editedHorizView = strings.Replace(editedHorizView, "分支一", "路径 A", 1)
	updatedHoriz, err := documentFromView(editedHorizView, storedHoriz, false)
	if err != nil {
		t.Fatal(err)
	}
	var ebHoriz embeddedBoard
	if err := json.Unmarshal([]byte(markdownParts(updatedHoriz)[0].body), &ebHoriz); err != nil {
		t.Fatal(err)
	}
	if problems := ebHoriz.Board.problems(); len(problems) > 0 {
		t.Fatalf("expanded text crowded the horizontal branch labels: %v", problems)
	}
	for _, edge := range ebHoriz.Board.Edges {
		if text(objectField(edge, "source"), "port") != "right" || text(objectField(edge, "target"), "port") != "left-in" {
			t.Fatalf("horizontal edit flipped port on %s: source=%v target=%v", text(edge, "id"), edge["source"], edge["target"])
		}
	}
	// Adding a new diagonal branch connector or moving a node without specifying direction
	// must route via inferred horizontal direction ("right") rather than falling back to "down".
	var ebHorizNewEdge embeddedBoard
	if err := json.Unmarshal([]byte(markdownParts(storedHoriz)[0].body), &ebHorizNewEdge); err != nil {
		t.Fatal(err)
	}
	aBefore := bounds(boardItems(ebHorizNewEdge.Board.Nodes)["a"])
	if err := ebHorizNewEdge.Board.change(
		[]args{{"id": "a", "x": aBefore.x, "y": aBefore.y - 4}},
		[]args{{"id": "e7", "from": "a", "to": "c", "label": "备用分支"}},
		nil, nil, "", false, nil, nil,
	); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"e1", "e2", "e3", "e7"} {
		edge := boardItems(ebHorizNewEdge.Board.Edges)[id]
		if text(objectField(edge, "source"), "port") != "right" || text(objectField(edge, "target"), "port") != "left-in" {
			t.Fatalf("non-relayout horizontal reroute flipped port on %s: source=%v target=%v", id, edge["source"], edge["target"])
		}
	}
	// Relayout without rewriting direction must keep horizontal orientation.
	relayoutView := strings.Replace(modelHoriz, `{"connectors":[`, `{"relayout":true,"connectors":[`, 1)
	if relayoutView == modelHoriz {
		relayoutView = strings.Replace(modelHoriz, "{", `{"relayout":true,`, 1)
	}
	relaidHoriz, err := documentFromView(relayoutView, storedHoriz, false)
	if err != nil {
		t.Fatal(err)
	}
	var ebRelaid embeddedBoard
	if err := json.Unmarshal([]byte(markdownParts(relaidHoriz)[0].body), &ebRelaid); err != nil {
		t.Fatal(err)
	}
	relaidNodes := boardItems(ebRelaid.Board.Nodes)
	if bounds(relaidNodes["b"]).x <= bounds(relaidNodes["a"]).x+bounds(relaidNodes["a"]).w {
		t.Fatalf("relayout without explicit direction rotated horizontal board to vertical: a=%+v b=%+v", relaidNodes["a"], relaidNodes["b"])
	}
	for _, edge := range ebRelaid.Board.Edges {
		if text(objectField(edge, "source"), "port") != "right" || text(objectField(edge, "target"), "port") != "left-in" {
			t.Fatalf("horizontal relayout flipped port on %s: source=%v target=%v", text(edge, "id"), edge["source"], edge["target"])
		}
	}

	// 2) Cyclic board edited without relayout: editing endpoint text past default 160px width
	//    and editing connector labels must preserve outer-lane waypoints without introducing crossings.
	cyclicView := "```whiteboard\n" + `{
		"direction": "down",
		"items": [
			{"id":"ready","text":"预约重启"},
			{"id":"waiting","text":"等待活跃任务结束"},
			{"id":"now","text":"立即重启"},
			{"id":"quiet","text":"安静窗口倒计时"},
			{"id":"reset","text":"重置计时器"},
			{"id":"atomic","text":"原子提交重启"},
			{"id":"done","text":"服务重启完成"}
		],
		"connectors": [
			{"id":"b1","from":"ready","to":"waiting","label":"默认预约"},
			{"id":"b2","from":"ready","to":"now","label":"主动点击"},
			{"id":"b3","from":"waiting","to":"quiet","label":"全部空闲"},
			{"id":"b4","from":"quiet","to":"reset","label":"新活动"},
			{"id":"b5","from":"reset","to":"waiting","label":"继续等待"},
			{"id":"b6","from":"quiet","to":"atomic","label":"窗口届满"},
			{"id":"b7","from":"atomic","to":"done"},
			{"id":"b8","from":"now","to":"done"}
		]
	}` + "\n```"
	storedCyclic, err := documentFromView(cyclicView, "", false)
	if err != nil {
		t.Fatal(err)
	}
	modelCyclic := documentView(storedCyclic)
	editedCyclicView := strings.Replace(modelCyclic, "等待活跃任务结束", "等待所有活跃任务结束", 1)
	editedCyclicView = strings.Replace(editedCyclicView, "重置计时器", "重置安静窗口倒计时器", 1)
	editedCyclicView = strings.Replace(editedCyclicView, "继续等待", "返回等待", 1)
	updatedCyclic, err := documentFromView(editedCyclicView, storedCyclic, false)
	if err != nil {
		t.Fatal(err)
	}
	var ebCyclic embeddedBoard
	if err := json.Unmarshal([]byte(markdownParts(updatedCyclic)[0].body), &ebCyclic); err != nil {
		t.Fatal(err)
	}
	cyclicNodes := boardItems(ebCyclic.Board.Nodes)
	if bounds(cyclicNodes["waiting"]).w <= 160 || bounds(cyclicNodes["reset"]).w <= 160 {
		t.Fatalf("expected widened endpoint nodes > 160px, got waiting=%.1f reset=%.1f", bounds(cyclicNodes["waiting"]).w, bounds(cyclicNodes["reset"]).w)
	}
	cyclicEdges := boardItems(ebCyclic.Board.Edges)
	if pts := boardEdgePoints(cyclicEdges["b5"]); len(pts) < 2 {
		t.Fatalf("non-relayout text-widening edit wiped back-edge b5 waypoints: %+v", cyclicEdges["b5"])
	}
	if pts := boardEdgePoints(cyclicEdges["b8"]); len(pts) < 2 {
		t.Fatalf("non-relayout text-widening edit wiped skip-edge b8 waypoints: %+v", cyclicEdges["b8"])
	}
	if probs := ebCyclic.Board.problems(); len(probs) > 0 {
		t.Fatalf("expected zero problems after non-relayout text/label edit, got %v", probs)
	}
}

func TestBoardLayoutClearsWiderAndTallerSiblingsWhenEnteringOuterLane(t *testing.T) {
	t.Parallel()
	// Horizontal rank 0 has narrow n1 (w=160) above wide n2 (w=280); n1 skips to rank 2 via bottom lane.
	for _, route := range []string{"curve", "elbow", "straight"} {
		board := whiteboard{Version: 1, Nodes: []args{}, Edges: []args{}}
		err := board.change(
			[]args{
				{"id": "n1", "text": "短节点", "width": 160.0, "height": 90.0},
				{"id": "n2", "text": "同层超宽兄弟节点用于遮挡短节点右侧连线出口", "width": 280.0, "height": 90.0},
				{"id": "m1", "text": "中间层上", "width": 160.0, "height": 90.0},
				{"id": "m2", "text": "中间层下", "width": 160.0, "height": 90.0},
				{"id": "t1", "text": "目标上", "width": 160.0, "height": 90.0},
				{"id": "t2", "text": "目标下节点位置偏下诱导走底侧泳道", "width": 240.0, "height": 90.0},
			},
			[]args{
				{"id": "e1", "from": "n1", "to": "m1", "route": route},
				{"id": "e2", "from": "n2", "to": "m2", "route": route},
				{"id": "e3", "from": "m1", "to": "t1", "route": route},
				{"id": "e4", "from": "m2", "to": "t2", "route": route},
				{"id": "skip", "from": "n1", "to": "t2", "label": "跨层直连", "route": route},
			},
			nil, nil, "right", false, nil, nil,
		)
		if err != nil {
			t.Fatalf("route=%s: %v", route, err)
		}
		if probs := board.problems(); len(probs) > 0 {
			t.Fatalf("route=%s: expected skip edge to clear wider sibling n2, got problems: %v", route, probs)
		}
		skip := boardItems(board.Edges)["skip"]
		pts := boardEdgePoints(skip)
		items := boardItems(board.Nodes)
		n2Box := bounds(items["n2"])
		if len(pts) != 4 {
			t.Fatalf("route=%s: expected 4 symmetric waypoints (exit stub + lane + entry stub), got %d: %v", route, len(pts), pts)
		}
		if pts[0].x <= n2Box.x+n2Box.w {
			t.Fatalf("route=%s: exit stub x=%.1f did not clear sibling n2 right edge %.1f", route, pts[0].x, n2Box.x+n2Box.w)
		}
		// Middle of 4 points is average of pts[1] and pts[2] (the outer-lane span), keeping label on the lane.
		if pts[1].y != pts[2].y {
			t.Fatalf("route=%s: outer-lane segment waypoints should share lane y, got %v", route, pts)
		}
	}

	// Vertical rank 0 has standard rect a (h=90) beside taller diamond b (h>=132).
	for _, route := range []string{"curve", "elbow", "straight"} {
		board := whiteboard{Version: 1, Nodes: []args{}, Edges: []args{}}
		err := board.change(
			[]args{
				{"id": "a", "text": "短节点", "width": 160.0, "height": 90.0},
				{"id": "b", "kind": "diamond", "text": "条件判定菱形节点较高"},
				{"id": "m1", "text": "中间一"},
				{"id": "m2", "text": "中间二"},
				{"id": "z1", "text": "终态一"},
				{"id": "z2", "text": "终态二"},
			},
			[]args{
				{"id": "e1", "from": "a", "to": "m1", "route": route},
				{"id": "e2", "from": "b", "to": "m2", "route": route},
				{"id": "e3", "from": "m1", "to": "z1", "route": route},
				{"id": "e4", "from": "m2", "to": "z2", "route": route},
				{"id": "skip", "from": "a", "to": "z2", "label": "跨层分流", "route": route},
				{"id": "back", "from": "z2", "to": "a", "label": "回退重试", "route": route},
			},
			nil, nil, "down", false, nil, nil,
		)
		if err != nil {
			t.Fatalf("down route=%s: %v", route, err)
		}
		if probs := board.problems(); len(probs) > 0 {
			t.Fatalf("down route=%s: expected outer-lane edges to clear taller sibling diamond b, got problems: %v", route, probs)
		}
	}
}

func TestBoardLayoutLongCJKLabelMatchesDouUIMaxWidthWithoutFalsePositive(t *testing.T) {
	t.Parallel()
	longLabel1 := "当检测到所有活跃讨论串与后台任务空闲后触发自动重启"
	longLabel2 := "当用户在倒计时窗口内点击立即重启时跳过等待直接提交"
	if got := boardLabelWidth(longLabel1); got != boardMaxLabelWidth {
		t.Fatalf("boardLabelWidth(longLabel) = %.1f, want %.1f", got, boardMaxLabelWidth)
	}
	board := whiteboard{Version: 1, Nodes: []args{}, Edges: []args{}}
	err := board.change(
		[]args{
			{"id": "s1", "text": "阶段一"},
			{"id": "s2", "text": "阶段二中间节点"},
			{"id": "s3", "text": "阶段三"},
		},
		[]args{
			{"id": "e1", "from": "s1", "to": "s2"},
			{"id": "e2", "from": "s2", "to": "s3"},
			{"id": "skip1", "from": "s1", "to": "s3", "label": longLabel1},
			{"id": "skip2", "from": "s1", "to": "s3", "label": longLabel2},
		},
		nil, nil, "down", false, nil, nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	if probs := board.problems(); len(probs) > 0 {
		t.Fatalf("expected zero false-positive label problems for >=200px clipped labels on outer lanes, got %v", probs)
	}
}

func TestBoardEdgeSampleMatchesDouUIV35SidePortsAndLongestRun(t *testing.T) {
	t.Parallel()
	// Mirror @dou-ui/flow v0.1.0-alpha.35: a side-port back-edge leaving right/left
	// into a vertical outer lane must follow each segment's own dominant axis instead
	// of assuming a horizontal axis from source.side.
	src := boardPoint{x: 300, y: 650}
	dst := boardPoint{x: 300, y: 50}
	obstacle := boardBox{x: 100, y: 200, w: 200, h: 300}
	waypoints := []boardPoint{
		{x: 380, y: 560},
		{x: 380, y: 560}, // near-duplicate waypoint dropped by cleanWaypoints
		{x: 380, y: 140},
	}

	for _, route := range []string{"curve", "elbow"} {
		run, labelAt := boardEdgeSample(src, dst, "right", "right-in", args{"route": route}, waypoints)
		if labelAt.x != 380 || labelAt.y != 350 {
			t.Fatalf("route=%s: labelAt = %+v, want {380 350}", route, labelAt)
		}
		for i, p := range run[1:] {
			if obstacle.crosses(run[i], p) {
				t.Fatalf("route=%s: side-port outer-lane edge unexpectedly crossed obstacle on segment %+v -> %+v", route, run[i], p)
			}
		}
		// Every sampled point must stay strictly on or outside the right side (x >= 300).
		for _, p := range run {
			if p.x < 299.5 {
				t.Fatalf("route=%s: side-port outer-lane curve bent backward to x=%.2f", route, p.x)
			}
		}
	}

	// Longest axis-aligned straight run determines label placement even when diagonal
	// stubs precede or follow the main outer lane.
	ptsWithStubs := []boardPoint{
		{x: 100, y: 620},
		{x: 380, y: 560},
		{x: 380, y: 140},
		{x: 100, y: 80},
	}
	_, mid := boardEdgeSample(boardPoint{x: 100, y: 640}, boardPoint{x: 100, y: 60}, "top", "bottom-in", args{"route": "curve"}, ptsWithStubs)
	if mid.x != 380 || mid.y != 350 {
		t.Fatalf("expected label at longest straight run midpoint {380 350}, got %+v", mid)
	}

	// Non-waypoint same-side elbow edge should route via an outward U-bend instead of
	// falling back to a direct straight line.
	run, labelAt := boardEdgeSample(boardPoint{x: 200, y: 100}, boardPoint{x: 200, y: 260}, "right", "right-in", args{"route": "elbow"}, nil)
	if len(run) != 6 || run[1].x <= 200 || labelAt.x != 220 || labelAt.y != 180 {
		t.Fatalf("same-side elbow without waypoints = run:%+v label:%+v", run, labelAt)
	}
}

func TestBoardLayoutBackEdgesUseOuterSidePortsAndFallbackWhenBlocked(t *testing.T) {
	t.Parallel()
	// Horizontal cyclic state machine (same topology as daidr/dou-ui#575) should route
	// back-edge cleanly via outer ports in both curve and elbow modes with zero problems.
	for _, route := range []string{"curve", "elbow"} {
		board := whiteboard{Version: 1, Nodes: []args{}, Edges: []args{}}
		err := board.change(
			[]args{
				{"id": "ready", "text": "预约重启"},
				{"id": "waiting", "text": "等待活跃任务结束"},
				{"id": "now", "text": "立即重启"},
				{"id": "quiet", "text": "安静窗口倒计时"},
				{"id": "atomic", "text": "原子提交重启"},
				{"id": "reset", "text": "重置计时器"},
				{"id": "done", "text": "服务重启完成"},
			},
			[]args{
				{"id": "b1", "from": "ready", "to": "waiting", "label": "默认预约", "route": route},
				{"id": "b2", "from": "ready", "to": "now", "label": "主动点击", "route": route},
				{"id": "b3", "from": "waiting", "to": "quiet", "label": "全部空闲", "route": route},
				{"id": "b4", "from": "quiet", "to": "reset", "label": "新活动", "route": route},
				{"id": "b5", "from": "reset", "to": "waiting", "label": "继续等待", "route": route},
				{"id": "b6", "from": "quiet", "to": "atomic", "label": "安静窗口届满", "route": route},
				{"id": "b7", "from": "atomic", "to": "done", "route": route},
				{"id": "b8", "from": "now", "to": "done", "route": route},
			},
			nil, nil, "right", false, nil, nil,
		)
		if err != nil {
			t.Fatalf("right route=%s: %v", route, err)
		}
		back := boardItems(board.Edges)["b5"]
		srcPort, dstPort := text(objectField(back, "source"), "port"), text(objectField(back, "target"), "port")
		if srcPort != "top" && srcPort != "bottom" && dstPort != "top-in" && dstPort != "bottom-in" {
			t.Fatalf("right route=%s: expected at least one outer vertical port on back-edge b5, got %s -> %s", route, srcPort, dstPort)
		}
		if probs := board.problems(); len(probs) > 0 {
			t.Fatalf("right route=%s: expected zero problems, got %v", route, probs)
		}
	}

	// Middle nodes in 3-node ranks cannot use outer side ports; they must fall back to
	// top/bottom-in cleanly without crossing their siblings.
	board := whiteboard{Version: 1, Nodes: []args{}, Edges: []args{}}
	err := board.change(
		[]args{
			{"id": "root", "text": "入口"},
			{"id": "l1", "text": "左分支一"},
			{"id": "m1", "text": "中间主流程"},
			{"id": "r1", "text": "右分支一"},
			{"id": "lMid", "text": "左分支二"},
			{"id": "mMid", "text": "中间汇总"},
			{"id": "rMid", "text": "右分支二"},
			{"id": "l2", "text": "左终态"},
			{"id": "m2", "text": "中间终态"},
			{"id": "r2", "text": "右终态"},
		},
		[]args{
			{"id": "e1", "from": "root", "to": "l1"},
			{"id": "e2", "from": "root", "to": "m1"},
			{"id": "e3", "from": "root", "to": "r1"},
			{"id": "e4", "from": "l1", "to": "lMid"},
			{"id": "e5", "from": "m1", "to": "mMid"},
			{"id": "e6", "from": "r1", "to": "rMid"},
			{"id": "e7", "from": "lMid", "to": "l2"},
			{"id": "e8", "from": "mMid", "to": "m2"},
			{"id": "e9", "from": "rMid", "to": "r2"},
			{"id": "loop", "from": "m2", "to": "m1", "label": "回退重试"},
		},
		nil, nil, "down", false, nil, nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	loop := boardItems(board.Edges)["loop"]
	if srcPort, dstPort := text(objectField(loop, "source"), "port"), text(objectField(loop, "target"), "port"); srcPort != "top" || dstPort != "bottom-in" {
		t.Fatalf("blocked middle-node back-edge should fall back to top -> bottom-in, got %s -> %s", srcPort, dstPort)
	}
	if probs := board.problems(); len(probs) > 0 {
		t.Fatalf("blocked middle-node back-edge expected zero problems, got %v", probs)
	}
}

func TestInferBoardDirectionPreservesAxisWithOuterBackEdges(t *testing.T) {
	t.Parallel()
	// Horizontal 2-node bidirectional board: 1 forward right->left-in + 1 outer vertical back-edge.
	// Omitting direction on a later relayout or edit must keep it horizontal.
	horiz := whiteboard{Version: 1, Nodes: []args{}, Edges: []args{}}
	if err := horiz.change(
		[]args{{"id": "a", "text": "草稿"}, {"id": "b", "text": "评审"}},
		[]args{
			{"id": "e1", "from": "a", "to": "b", "label": "提交"},
			{"id": "e2", "from": "b", "to": "a", "label": "退回"},
		},
		nil, nil, "right", false, nil, nil,
	); err != nil {
		t.Fatal(err)
	}
	if got := inferBoardDirection(horiz.Edges); got != "right" {
		t.Fatalf("horizontal bidirectional inferBoardDirection = %q, want right", got)
	}
	// Incremental edit omitting direction (relayout=false) must keep horizontal flow.
	if err := horiz.change(
		[]args{{"id": "c", "text": "完成"}},
		[]args{{"id": "e3", "from": "b", "to": "c", "label": "通过"}},
		nil, nil, "", false, nil, nil,
	); err != nil {
		t.Fatal(err)
	}
	hNodes := boardItems(horiz.Nodes)
	if !(asNumber(hNodes["a"]["x"]) < asNumber(hNodes["b"]["x"]) && asNumber(hNodes["b"]["x"]) < asNumber(hNodes["c"]["x"])) {
		t.Fatalf("horizontal board drifted on incremental edit without direction: a=%v b=%v c=%v", hNodes["a"], hNodes["b"], hNodes["c"])
	}
	// Full relayout omitting direction (relayout=true) must also keep horizontal flow.
	if err := horiz.change(nil, nil, nil, nil, "", true, nil, nil); err != nil {
		t.Fatal(err)
	}
	hNodes = boardItems(horiz.Nodes)
	if !(asNumber(hNodes["a"]["x"]) < asNumber(hNodes["b"]["x"]) && asNumber(hNodes["b"]["x"]) < asNumber(hNodes["c"]["x"])) {
		t.Fatalf("horizontal board rotated after relayout without direction: a=%v b=%v c=%v", hNodes["a"], hNodes["b"], hNodes["c"])
	}
	if e1 := boardItems(horiz.Edges)["e1"]; text(objectField(e1, "source"), "port") != "right" || text(objectField(e1, "target"), "port") != "left-in" {
		t.Fatalf("horizontal forward edge ports drifted after relayout: %+v", e1)
	}

	// Vertical 3-node board with 3 outer horizontal back-edges (2 vertical forward vs 3 horizontal back).
	// Omitting direction on a later relayout must keep it vertical.
	vert := whiteboard{Version: 1, Nodes: []args{}, Edges: []args{}}
	if err := vert.change(
		[]args{
			{"id": "a", "text": "步骤一"},
			{"id": "b", "text": "步骤二"},
			{"id": "c", "text": "步骤三"},
		},
		[]args{
			{"id": "f1", "from": "a", "to": "b"},
			{"id": "f2", "from": "b", "to": "c"},
			{"id": "r1", "from": "b", "to": "a", "label": "返工一"},
			{"id": "r2", "from": "c", "to": "b", "label": "返工二"},
			{"id": "r3", "from": "c", "to": "a", "label": "重置"},
		},
		nil, nil, "down", false, nil, nil,
	); err != nil {
		t.Fatal(err)
	}
	if got := inferBoardDirection(vert.Edges); got != "down" {
		t.Fatalf("vertical multi-back-edge inferBoardDirection = %q, want down", got)
	}
	if err := vert.change(nil, nil, nil, nil, "", true, nil, nil); err != nil {
		t.Fatal(err)
	}
	vNodes := boardItems(vert.Nodes)
	if !(asNumber(vNodes["a"]["y"]) < asNumber(vNodes["b"]["y"]) && asNumber(vNodes["b"]["y"]) < asNumber(vNodes["c"]["y"])) {
		t.Fatalf("vertical board rotated after relayout without direction: a=%v b=%v c=%v", vNodes["a"], vNodes["b"], vNodes["c"])
	}
	if f1 := boardItems(vert.Edges)["f1"]; text(objectField(f1, "source"), "port") != "bottom" || text(objectField(f1, "target"), "port") != "top-in" {
		t.Fatalf("vertical forward edge ports drifted after relayout: %+v", f1)
	}

	// Single-ended port fallback when no opposite port pairs exist.
	if got := inferBoardDirection([]args{{"source": args{"port": "right"}}}); got != "right" {
		t.Fatalf("single-ended right fallback = %q, want right", got)
	}
	if got := inferBoardDirection([]args{{"target": args{"port": "top-in"}}}); got != "down" {
		t.Fatalf("single-ended top-in fallback = %q, want down", got)
	}
}

func TestBoardLayoutSingleSidedBlockedBidirectionalBackEdgeKeepsSymmetricStubs(t *testing.T) {
	t.Parallel()
	// Horizontal 2-rank graph where only one side of a middle-node bidirectional back-edge
	// has a wider sibling (b1) protruding toward the gap: rev must still wrap both ends so
	// the outer-lane waypoint stays centered at pts[1] and the label stays clear of b1.
	horiz := whiteboard{Version: 1, Nodes: []args{}, Edges: []args{}}
	if err := horiz.change(
		[]args{
			{"id": "t0", "text": "上入口", "width": 160.0, "height": 60.0},
			{"id": "m0", "text": "中入口", "width": 160.0, "height": 60.0},
			{"id": "b0", "text": "下入口", "width": 160.0, "height": 60.0},
			{"id": "t1", "text": "上处理", "width": 160.0, "height": 60.0},
			{"id": "m1", "text": "中处理", "width": 160.0, "height": 60.0},
			{"id": "b1", "text": "更宽的下侧兄弟节点", "width": 260.0, "height": 60.0},
		},
		[]args{
			{"id": "eTop", "from": "t0", "to": "t1"},
			{"id": "eMid", "from": "m0", "to": "m1", "label": "派发"},
			{"id": "eBot", "from": "b0", "to": "b1"},
			{"id": "rev", "from": "m1", "to": "m0", "label": "回退重新处理"},
		},
		nil, nil, "right", false, nil, nil,
	); err != nil {
		t.Fatal(err)
	}
	rev := boardItems(horiz.Edges)["rev"]
	if srcPort, dstPort := text(objectField(rev, "source"), "port"), text(objectField(rev, "target"), "port"); srcPort != "left" || dstPort != "right-in" {
		t.Fatalf("middle-node horizontal rev ports = %s -> %s, want left -> right-in", srcPort, dstPort)
	}
	pts, _ := rev["points"].([]args)
	if len(pts) != 3 {
		t.Fatalf("single-sided blocked horizontal rev expected 3 symmetric waypoints, got %d: %+v", len(pts), pts)
	}
	if probs := horiz.problems(); len(probs) > 0 {
		t.Fatalf("single-sided blocked horizontal rev expected zero problems, got %v", probs)
	}

	// Vertical mirror: a taller right sibling in rank 1 blocks only the source side of rev.
	vert := whiteboard{Version: 1, Nodes: []args{}, Edges: []args{}}
	if err := vert.change(
		[]args{
			{"id": "l0", "text": "左入口", "width": 140.0, "height": 60.0},
			{"id": "m0", "text": "中入口", "width": 140.0, "height": 60.0},
			{"id": "r0", "text": "右入口", "width": 140.0, "height": 60.0},
			{"id": "l1", "text": "左处理", "width": 140.0, "height": 60.0},
			{"id": "m1", "text": "中处理", "width": 140.0, "height": 60.0},
			{"id": "r1", "text": "更高的右侧兄弟节点", "width": 140.0, "height": 150.0},
		},
		[]args{
			{"id": "eLeft", "from": "l0", "to": "l1"},
			{"id": "eMid", "from": "m0", "to": "m1", "label": "派发"},
			{"id": "eRight", "from": "r0", "to": "r1"},
			{"id": "rev", "from": "m1", "to": "m0", "label": "回退重新处理"},
		},
		nil, nil, "down", false, nil, nil,
	); err != nil {
		t.Fatal(err)
	}
	vRev := boardItems(vert.Edges)["rev"]
	if srcPort, dstPort := text(objectField(vRev, "source"), "port"), text(objectField(vRev, "target"), "port"); srcPort != "top" || dstPort != "bottom-in" {
		t.Fatalf("middle-node vertical rev ports = %s -> %s, want top -> bottom-in", srcPort, dstPort)
	}
	vPts, _ := vRev["points"].([]args)
	if len(vPts) != 3 {
		t.Fatalf("single-sided blocked vertical rev expected 3 symmetric waypoints, got %d: %+v", len(vPts), vPts)
	}
	if probs := vert.problems(); len(probs) > 0 {
		t.Fatalf("single-sided blocked vertical rev expected zero problems, got %v", probs)
	}
}
