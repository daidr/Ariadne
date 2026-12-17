package runner

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// Adding a link to a saved document must not require relayout (which would
// discard user positioning). Exercise the actual read -> edit -> save path.
func TestEmbeddedBoardConnectPlacedItems(t *testing.T) {
	t.Parallel()
	for _, direction := range []string{"down", "right"} {
		base, err := documentFromView(boardFence("whiteboard", `{
			"direction":"`+direction+`", "items":[{"id":"a"},{"id":"b"},{"id":"c"},{"id":"d"}],
			"connectors":[{"from":"a","to":"b"},{"from":"b","to":"c","label":"通过"},{"from":"c","to":"d"}]
		}`), "", false)
		if err != nil {
			t.Fatal(err)
		}
		before, ok := storedBoard(markdownParts(base)[0])
		if !ok || len(before.Board.Edges) != 3 {
			t.Fatal("expected a saved four-step flow")
		}
		for _, tc := range []struct{ from, to, route string }{
			{"a", "d", "curve"}, {"d", "a", "elbow"}, {"d", "a", "straight"}, {"c", "b", "curve"},
		} {
			t.Run(direction+"/"+tc.from+tc.to+"/"+tc.route, func(t *testing.T) {
				spec, err := readBoardSpec(markdownParts(documentView(base))[0].body)
				if err != nil {
					t.Fatal(err)
				}
				link := args{"id": "extra", "from": tc.from, "to": tc.to, "label": "退回", "route": tc.route, "dash": "dashed"}
				spec.Connectors = append([]args{link}, spec.Connectors...)
				raw, err := json.Marshal(spec)
				if err != nil {
					t.Fatal(err)
				}
				updated, err := documentFromView(boardFence("whiteboard", string(raw)), base, false)
				if err != nil {
					t.Fatal(err)
				}
				after, ok := storedBoard(markdownParts(updated)[0])
				if !ok || len(after.Board.Edges) != 4 {
					t.Fatal("missing board or link")
				}
				if !reflect.DeepEqual(before.Board.Nodes, after.Board.Nodes) || !reflect.DeepEqual(before.Board.Edges, after.Board.Edges[:3]) {
					t.Fatal("adding a link moved an item or changed an existing connector")
				}
				e := boardItems(after.Board.Edges)["extra"]
				if len(boardEdgePoints(e)) == 0 || text(objectField(e, "data"), "route") != tc.route || text(objectField(e, "data"), "dash") != "dashed" {
					t.Fatalf("missing detour or style: %v", e)
				}
				if problems := after.Board.problems(); len(problems) != 0 {
					t.Fatal(problems)
				}
			})
		}
	}
}

func TestBoardAddedLinkAvoidsExistingLabel(t *testing.T) {
	t.Parallel()
	// The vertical link would cross only the horizontal label, not a node.
	var b whiteboard
	err := b.change([]args{
		{"id": "top", "x": 0.0, "y": 0.0}, {"id": "bottom", "x": 0.0, "y": 360.0},
		{"id": "left", "x": -230.0, "y": 180.0}, {"id": "right", "x": 230.0, "y": 180.0},
	}, []args{{"from": "left", "to": "right", "label": "原有说明"}}, nil, nil, "right", false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.change(nil, []args{{"from": "top", "to": "bottom"}}, nil, nil, "down", false, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(boardEdgePoints(b.Edges[0])) != 0 || len(boardEdgePoints(b.Edges[1])) == 0 {
		t.Fatalf("only the new link should detour: %v", b.Edges)
	}
}

func TestBoardRoutePlacedItems(t *testing.T) {
	t.Parallel()
	// The right side is occupied. No new layout should be needed to pass the blocker on the left.
	var b whiteboard
	err := b.change([]args{
		{"id": "start", "x": 0.0, "y": 0.0}, {"id": "mid", "x": 0.0, "y": 180.0}, {"id": "end", "x": 0.0, "y": 360.0},
		{"id": "note", "x": 180.0, "y": 0.0},
	}, []args{
		{"id": "shortcut", "from": "start", "to": "end", "label": "可跳过"},
		{"id": "direct", "from": "start", "to": "mid"},
	}, nil, nil, "down", false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	edges := boardItems(b.Edges)
	if pts := boardEdgePoints(edges["shortcut"]); len(pts) == 0 || pts[0].x >= 0 {
		t.Fatalf("route did not clear the blocker on the free side: %v", pts)
	}
	if len(boardEdgePoints(edges["direct"])) != 0 {
		t.Fatal("unobstructed direct link took a detour")
	}
	if problems := b.problems(); len(problems) != 0 {
		t.Fatal(problems)
	}
}

func TestBoardAddedBypassDoesNotRetraceSavedRoute(t *testing.T) {
	t.Parallel()
	var b whiteboard
	err := b.change([]args{
		{"id": "a", "x": 0.0, "y": 0.0}, {"id": "b", "x": 0.0, "y": 180.0}, {"id": "c", "x": 0.0, "y": 360.0},
	}, []args{{"from": "a", "to": "c"}}, nil, nil, "down", false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.change(nil, []args{{"from": "c", "to": "a"}}, nil, nil, "", false, nil, nil); err != nil {
		t.Fatal(err)
	}
	fwd, rev := boardEdgePoints(b.Edges[0]), boardEdgePoints(b.Edges[1])
	if len(fwd) < 2 || len(rev) < 2 || fwd[0].x == rev[0].x {
		t.Fatalf("expected distinct outer paths around b: %v and %v", fwd, rev)
	}
	if got := inferBoardDirection(b.Edges); got != "down" {
		t.Fatalf("side ports rotated the saved board: %q", got)
	}
}

func TestBoardAddedStepLeavesSpaceForLabel(t *testing.T) {
	t.Parallel()
	var b whiteboard
	if err := b.change([]args{{"id": "a"}}, nil, nil, nil, "right", false, nil, nil); err != nil {
		t.Fatal(err)
	}
	link := args{"from": "a", "to": "b", "label": "生成摘要后发送到指定地址"}
	if err := b.change([]args{{"id": "b"}}, []args{link}, nil, nil, "right", false, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(boardEdgePoints(b.Edges[0])) != 0 {
		t.Fatal("an unconstrained new step should have room for a direct labeled link")
	}
	if problems := b.problems(); len(problems) != 0 {
		t.Fatal(problems)
	}
}

func TestEmbeddedBoardRelayoutGrowsShortPreview(t *testing.T) {
	t.Parallel()
	const flow = `"items":[{"id":"a"},{"id":"b"},{"id":"c"}],"connectors":[{"from":"a","to":"b"},{"from":"b","to":"c"}]}`
	save := func(view, base string) (string, int) {
		t.Helper()
		out, err := documentFromView(boardFence("whiteboard", view), base, false)
		if err != nil {
			t.Fatal(err)
		}
		entry, ok := storedBoard(markdownParts(out)[0])
		if !ok {
			t.Fatal("missing board")
		}
		return out, entry.Height
	}
	short, _ := save(`{"height":160,"direction":"right",`+flow, "")
	_, auto := save(`{"direction":"down",`+flow, "")
	if _, got := save(`{"relayout":true,"direction":"down",`+flow, short); got != auto || got <= 160 {
		t.Fatalf("relaid preview height %d, want %d", got, auto)
	}
	if _, got := save(`{"relayout":true,"direction":"down","height":230,`+flow, short); got != 230 {
		t.Fatalf("explicit height ignored: %d", got)
	}
	if _, got := save(`{"direction":"right",`+flow, short); got != 160 {
		t.Fatalf("ordinary edit resized the saved board: %d", got)
	}
	tall, _ := save(`{"height":720,`+flow, "")
	if _, got := save(`{"relayout":true,`+flow, tall); got != 720 {
		t.Fatalf("relayout shrank a tall preview: %d", got)
	}
}

func TestBoardLongBranchLabels(t *testing.T) {
	t.Parallel()
	for _, route := range []string{"curve", "elbow", "straight"} {
		t.Run(route, func(t *testing.T) {
			var b whiteboard
			err := b.change([]args{{"id": "from"}, {"id": "a"}, {"id": "b"}, {"id": "c"}, {"id": "to"}}, []args{
				{"from": "from", "to": "a", "route": route, "label": "设备在线时推送至浏览器"},
				{"from": "from", "to": "b", "route": route, "label": "调用预设的通知地址"},
				{"from": "from", "to": "c", "route": route, "label": "自定义消息分发"},
				{"from": "a", "to": "to", "route": route, "label": "报告投递状态"},
				{"from": "b", "to": "to", "route": route, "label": "报告 HTTP 响应状态"},
				{"from": "c", "to": "to", "route": route, "label": "返回自定义投递结果"},
			}, nil, nil, "down", false, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if problems := b.problems(); len(problems) != 0 {
				t.Fatal(problems)
			}
		})
	}
}

func TestEmbeddedBoardReturnAroundBranches(t *testing.T) {
	t.Parallel()
	base, err := documentFromView(boardFence("whiteboard", `{
		"direction":"down", "items":[{"id":"a"},{"id":"b"},{"id":"c"},{"id":"d"},{"id":"e"}],
		"connectors":[{"from":"a","to":"b"},{"from":"a","to":"c"},{"from":"a","to":"d"},
			{"from":"b","to":"e"},{"from":"c","to":"e"},{"from":"d","to":"e"}]
	}`), "", false)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := storedBoard(markdownParts(base)[0])
	spec, err := readBoardSpec(markdownParts(documentView(base))[0].body)
	if err != nil {
		t.Fatal(err)
	}
	spec.Connectors = append(spec.Connectors, args{"from": "e", "to": "a", "label": "退回"})
	view, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	out, err := documentFromView(boardFence("whiteboard", string(view)), base, false)
	if err != nil {
		t.Fatal(err)
	}
	after, ok := storedBoard(markdownParts(out)[0])
	if !ok || len(after.Board.Edges) != 7 || !reflect.DeepEqual(before.Board.Nodes, after.Board.Nodes) || !reflect.DeepEqual(before.Board.Edges, after.Board.Edges[:6]) {
		t.Fatal("adding a return link changed the saved layout")
	}
	if problems := after.Board.problems(); len(problems) != 0 {
		t.Fatal(problems)
	}
}

func TestBoardResizeRechecksOnlyBlockedRoutes(t *testing.T) {
	t.Parallel()
	var b whiteboard
	if err := b.change([]args{{"id": "a"}, {"id": "b"}}, []args{{"from": "a", "to": "b"}}, nil, nil, "down", false, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.change(nil, []args{{"from": "b", "to": "a", "route": "straight"}}, nil, nil, "", false, nil, nil); err != nil {
		t.Fatal(err)
	}
	back := b.Edges[1]
	original := boardEdgePoints(back)
	if len(original) != 2 {
		t.Fatalf("missing initial bypass: %v", back)
	}
	if err := b.change([]args{{"id": "a", "width": 168.0}}, nil, nil, nil, "", false, nil, nil); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(original, boardEdgePoints(back)) {
		t.Fatal("a valid route was discarded on resize")
	}
	b.Nodes[0]["width"] = 244.0
	if problems := b.problems(); len(problems) == 0 {
		t.Fatal("saved waypoint engulfed by the endpoint was not reported")
	}
	b.Nodes[0]["width"] = 168.0
	if err := b.change([]args{{"id": "a", "text": strings.Repeat("宽", 15)}}, nil, nil, nil, "", false, nil, nil); err != nil {
		t.Fatal(err)
	}
	box := bounds(b.Nodes[0])
	pts := boardEdgePoints(back)
	if box.w != 244 || len(pts) != 2 || (pts[1].x > box.x && pts[1].x < box.x+box.w) {
		t.Fatalf("return enters resized endpoint: box=%v points=%v", box, pts)
	}
	if problems := b.problems(); len(problems) > 0 {
		t.Fatal(problems)
	}
}

func TestBoardElbowBendLimits(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		bend any
		mid  float64
	}{{nil, 360}, {0.0, 180}, {0.25, 260}, {1.0, 540}} {
		data := args{"route": "elbow", "bend": tc.bend}
		run, at := boardEdgeSample(boardPoint{160, 45}, boardPoint{560, 245}, "right", "left-in", data, nil)
		if at != (boardPoint{tc.mid, 145}) || run[1].x != tc.mid || run[2].x != tc.mid {
			t.Errorf("horizontal bend %v: %v at %v", tc.bend, run, at)
		}
		run, at = boardEdgeSample(boardPoint{45, 160}, boardPoint{245, 560}, "bottom", "top-in", data, nil)
		if at != (boardPoint{145, tc.mid}) || run[1].y != tc.mid || run[2].y != tc.mid {
			t.Errorf("vertical bend %v: %v at %v", tc.bend, run, at)
		}
	}
}

func TestBoardDraggedElbowLabel(t *testing.T) {
	t.Parallel()
	var b whiteboard
	if err := b.change([]args{
		{"id": "left", "x": 0.0, "y": 0.0}, {"id": "right", "x": 560.0, "y": 200.0},
		{"id": "top", "x": 180.0, "y": -90.0}, {"id": "bottom", "x": 180.0, "y": 290.0},
	}, []args{{"from": "left", "to": "right", "label": "手动", "route": "elbow"}}, nil, nil, "right", false, nil, nil); err != nil {
		t.Fatal(err)
	}
	link := []args{{"id": "new", "from": "top", "to": "bottom", "label": "新增"}}
	if err := b.change(nil, link, nil, nil, "down", false, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(boardEdgePoints(b.Edges[1])) > 0 {
		t.Fatal("default bend should leave room for the direct link")
	}
	// Drag the horizontal edge's bend from x=360 to x=260, onto the second label.
	data := objectField(b.Edges[0], "data")
	data["bend"] = 0.25
	if problems := b.problems(); len(problems) != 1 || !strings.Contains(problems[0], "labels") {
		t.Errorf("dragged elbow overlap not detected: %v", problems)
	}
	if err := b.change(nil, link, nil, []string{"new"}, "down", false, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(boardEdgePoints(b.Edges[1])) == 0 || data["bend"] != 0.25 {
		t.Fatalf("new label did not clear the saved bend: %v", b.Edges)
	}
	if problems := b.problems(); len(problems) > 0 {
		t.Fatal(problems)
	}
}

func TestBoardLabelsSeparatedByUnlabeledBranch(t *testing.T) {
	t.Parallel()
	var b whiteboard
	long := strings.Repeat("长", 15)
	if err := b.change([]args{{"id": "a"}, {"id": "b", "width": 100.0}, {"id": "c", "width": 100.0}, {"id": "d", "width": 100.0}}, []args{
		{"from": "a", "to": "b", "label": long}, {"from": "a", "to": "c"}, {"from": "a", "to": "d", "label": long},
	}, nil, nil, "down", false, nil, nil); err != nil {
		t.Fatal(err)
	}
	if problems := b.problems(); len(problems) > 0 {
		t.Fatal(problems)
	}
	// With midpoint labels, the two outside centers need a span of 2*(200+12).
	if span := bounds(b.Nodes[3]).x - bounds(b.Nodes[1]).x; span != 424 {
		t.Fatalf("unexpected branch span: %v", span)
	}
	if bounds(b.Nodes[2]).x-bounds(b.Nodes[1]).x != 212 {
		t.Fatal("the unlabeled branch should run between the two labels")
	}
}

func TestBoardResizeIgnoresUnlabeledLaneMarkers(t *testing.T) {
	t.Parallel()
	var b whiteboard
	if err := b.change([]args{
		{"id": "x", "x": 6.0, "y": -600.0}, {"id": "y", "x": 6.0, "y": 400.0},
		{"id": "a", "x": 0.0, "y": 0.0}, {"id": "m", "x": 0.0, "y": 120.0}, {"id": "b", "x": 0.0, "y": 240.0},
	}, []args{
		{"from": "x", "to": "y", "route": "straight"}, {"from": "a", "to": "b", "route": "straight"},
	}, nil, nil, "down", false, nil, nil); err != nil {
		t.Fatal(err)
	}
	outer, inner := boardEdgePoints(b.Edges[0]), boardEdgePoints(b.Edges[1])
	if len(outer) != 2 || len(inner) != 2 || outer[0].x != 202 || inner[0].x != 196 {
		t.Fatalf("expected close, separate right lanes: %v and %v", outer, inner)
	}
	before, err := json.Marshal(b.Edges)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.change([]args{{"id": "x", "height": 98.0}}, nil, nil, nil, "", false, nil, nil); err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(b.Edges)
	if err != nil || string(after) != string(before) {
		t.Fatalf("resize changed valid ports or waypoints: %s -> %s (%v)", before, after, err)
	}
	// An actual label in the same position, unlike a lane marker, does
	// obstruct the outer line and must still trigger a repair on resize.
	label := []args{{"from": "a", "to": "b", "label": "跳过"}}
	if err := b.change([]args{{"id": "x", "height": 106.0}}, label, nil, nil, "", false, nil, nil); err != nil {
		t.Fatal(err)
	}
	if pts := boardEdgePoints(b.Edges[0]); len(pts) != 2 || pts[0].x >= 0 {
		t.Fatalf("outer line did not avoid the visible label: %v", pts)
	}
}

func parallelBoardInputs(count int) ([]args, []args) {
	nodes := []args{{"id": "a", "x": 0.0, "y": 0.0}, {"id": "b", "x": 0.0, "y": 400.0}}
	edges := make([]args, count)
	for i := range edges {
		edges[i] = args{"id": strconv.Itoa(i), "from": "a", "to": "b", "route": "elbow"}
	}
	return nodes, edges
}

func TestBoardParallelElbowsKeepDistinctLanesAcrossEdits(t *testing.T) {
	t.Parallel()
	nodes, edges := parallelBoardInputs(16)
	var b whiteboard
	if err := b.change(nodes, edges[:8], nil, nil, "down", false, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.change(nil, edges[8:], nil, nil, "", false, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(b.Edges) != len(edges) || len(boardEdgePoints(b.Edges[0])) != 0 {
		t.Fatal("expected the original direct link followed by all parallel links")
	}
	seen := make(map[float64]bool)
	left, right := 0, 0
	for _, edge := range b.Edges[1:] {
		pts := boardEdgePoints(edge)
		if len(pts) != 2 || pts[0].x != pts[1].x || seen[pts[0].x] {
			t.Fatalf("missing or repeated parallel lane: %v", pts)
		}
		seen[pts[0].x] = true
		if pts[0].x < 0 {
			left++
		} else {
			right++
		}
	}
	if left > right+1 || right > left+1 {
		t.Fatalf("did not choose the closer free side: left=%d, right=%d", left, right)
	}
}

func BenchmarkBoardParallelElbows(b *testing.B) {
	for _, count := range []int{50, 150, 298} {
		b.Run(strconv.Itoa(count), func(b *testing.B) {
			nodes, edges := parallelBoardInputs(count)
			b.ReportAllocs()
			for b.Loop() {
				var board whiteboard
				if err := board.change(nodes, edges, nil, nil, "down", false, nil, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkBoardEditSharedText(b *testing.B) {
	board := whiteboard{Nodes: []args{
		{"id": "text", "type": "text", "x": 0.0, "y": 0.0, "data": args{"text": strings.Repeat("a", 1<<20)}},
		{"id": "a", "x": 400.0, "y": 0.0}, {"id": "b", "x": 400.0, "y": 200.0},
	}}
	for i := range 100 {
		id := "target" + strconv.Itoa(i)
		board.Nodes = append(board.Nodes, args{"id": id, "x": 800.0, "y": float64(i * 140)})
		board.Edges = append(board.Edges, args{"id": id, "source": args{"node": "text", "port": "right"}, "target": args{"node": id, "port": "left-in"}})
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := board.change(nil, []args{{"id": "extra", "from": "a", "to": "b"}}, nil, []string{"extra"}, "down", false, nil, nil); err != nil {
			b.Fatal(err)
		}
	}
}
