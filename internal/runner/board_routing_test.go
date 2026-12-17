package runner

import (
	"encoding/json"
	"reflect"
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
