package runner

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

func artifactProblems(kind, content string) []string {
	switch kind {
	case "whiteboard":
		var board whiteboard
		if json.Unmarshal([]byte(content), &board) == nil {
			return board.problems()
		}
	case "document":
		if !strings.Contains(content, "dou-whiteboard") {
			return nil
		}
		var all []string
		number := 0
		for _, part := range markdownParts(content) {
			if board, ok := storedBoard(part); ok {
				number++
				for _, problem := range board.Board.problems() {
					all = append(all, fmt.Sprintf("whiteboard %d: %s", number, problem))
				}
			}
			if len(all) >= 20 {
				return all[:20]
			}
		}
		return all
	case "dashboard":
		return dashboardProblems(content)
	}
	return nil
}

func (a boardBox) overlaps(b boardBox) bool {
	return a.x < b.x+b.w && b.x < a.x+a.w && a.y < b.y+b.h && b.y < a.y+a.h
}

type boardPoint struct{ x, y float64 }

func (b boardBox) anchor(port string) boardPoint {
	x, y := b.x+b.w/2, b.y+b.h/2
	switch strings.TrimSuffix(port, "-in") {
	case "left":
		x = b.x
	case "right":
		x = b.x + b.w
	case "top":
		y = b.y
	default:
		y = b.y + b.h
	}
	return boardPoint{x, y}
}

func boardPortSide(port string) string {
	switch strings.TrimSuffix(port, "-in") {
	case "left":
		return "left"
	case "right":
		return "right"
	case "top":
		return "top"
	default:
		return "bottom"
	}
}

func boardPortOutward(port string) boardPoint {
	switch boardPortSide(port) {
	case "left":
		return boardPoint{-1, 0}
	case "right":
		return boardPoint{1, 0}
	case "top":
		return boardPoint{0, -1}
	default:
		return boardPoint{0, 1}
	}
}

func boardBezierSegment(a, b boardPoint, outSide, intoSide string, minHandle float64, steps int) []boardPoint {
	da, db := boardPortOutward(outSide), boardPortOutward(intoSide)
	span := func(dir boardPoint) float64 {
		if dir.x != 0 {
			return math.Abs(b.x - a.x)
		}
		return math.Abs(b.y - a.y)
	}
	lenA := max(minHandle, span(da)/2)
	lenB := max(minHandle, span(db)/2)
	c1 := boardPoint{a.x + da.x*lenA, a.y + da.y*lenA}
	c2 := boardPoint{b.x + db.x*lenB, b.y + db.y*lenB}
	pts := make([]boardPoint, 0, steps)
	for i := 1; i <= steps; i++ {
		t := float64(i) / float64(steps)
		u := 1 - t
		pts = append(pts, boardPoint{
			x: u*u*u*a.x + 3*u*u*t*c1.x + 3*u*t*t*c2.x + t*t*t*b.x,
			y: u*u*u*a.y + 3*u*u*t*c1.y + 3*u*t*t*c2.y + t*t*t*b.y,
		})
	}
	return pts
}

const boardEdgeStub = 20.0

func boardSideVertical(side string) bool {
	return side == "top" || side == "bottom"
}

func boardOppositeSide(side string) string {
	switch side {
	case "left":
		return "right"
	case "right":
		return "left"
	case "top":
		return "bottom"
	default:
		return "top"
	}
}

func boardAxisSides(a, b boardPoint, vertical bool) (out, into string) {
	if vertical {
		if b.y >= a.y {
			return "bottom", "top"
		}
		return "top", "bottom"
	}
	if b.x >= a.x {
		return "right", "left"
	}
	return "left", "right"
}

func boardStepVertical(a, b boardPoint, fallback bool) bool {
	dx, dy := math.Abs(b.x-a.x), math.Abs(b.y-a.y)
	if dx < 0.5 && dy < 0.5 {
		return fallback
	}
	return dy >= dx
}

func boardCleanWaypoints(points []boardPoint) []boardPoint {
	out := make([]boardPoint, 0, len(points))
	for _, p := range points {
		if len(out) > 0 {
			last := out[len(out)-1]
			if math.Abs(last.x-p.x) < 0.5 && math.Abs(last.y-p.y) < 0.5 {
				continue
			}
		}
		out = append(out, p)
	}
	if len(out) == 0 && len(points) > 0 {
		return points[:1]
	}
	return out
}

func boardSign(v float64) int {
	if v > 0 {
		return 1
	}
	if v < 0 {
		return -1
	}
	return 0
}

// boardWaypointsMiddle mirrors @dou-ui/flow's middle(points): the midpoint of
// the longest axis-aligned straight run when there is one, otherwise the middle
// waypoint or the midpoint between the two middle ones.
func boardWaypointsMiddle(points []boardPoint) boardPoint {
	bestLen := 0.0
	var bestMid boardPoint
	hasBest := false
	for i := 0; i < len(points)-1; {
		start, next := points[i], points[i+1]
		dx, dy := math.Abs(next.x-start.x), math.Abs(next.y-start.y)
		if (dx < 0.5 && dy < 0.5) || (dx >= 0.5 && dy >= 0.5) {
			i++
			continue
		}
		vert := dx < 0.5
		sign := boardSign(next.x - start.x)
		if vert {
			sign = boardSign(next.y - start.y)
		}
		end := i + 1
		for end < len(points)-1 {
			a, b := points[end], points[end+1]
			aligned := math.Abs(b.y-a.y) < 0.5
			step := b.x - a.x
			if vert {
				aligned = math.Abs(b.x-a.x) < 0.5
				step = b.y - a.y
			}
			if !aligned || (math.Abs(step) >= 0.5 && boardSign(step) != sign) {
				break
			}
			end++
		}
		finish := points[end]
		length := math.Hypot(finish.x-start.x, finish.y-start.y)
		if length > bestLen {
			bestLen = length
			bestMid = boardPoint{(start.x + finish.x) / 2, (start.y + finish.y) / 2}
			hasBest = true
		}
		i = end
	}
	if hasBest {
		return bestMid
	}
	a, b := points[(len(points)-1)/2], points[len(points)/2]
	return boardPoint{(a.x + b.x) / 2, (a.y + b.y) / 2}
}

type boardThroughSegment struct {
	from, to  boardPoint
	out, into string
	straight  bool
}

// boardThroughSegments mirrors @dou-ui/flow's throughSegments().
func boardThroughSegments(first, last boardPoint, srcSide, dstSide string, raw []boardPoint) []boardThroughSegment {
	points := boardCleanWaypoints(raw)
	fallback := boardSideVertical(srcSide)
	if len(points) == 1 {
		v := boardStepVertical(first, last, fallback)
		passOut, passInto := boardAxisSides(first, last, v)
		return []boardThroughSegment{
			{from: first, to: points[0], out: srcSide, into: passInto},
			{from: points[0], to: last, out: passOut, into: dstSide},
		}
	}
	all := make([]boardPoint, 0, len(points)+2)
	all = append(all, first)
	all = append(all, points...)
	all = append(all, last)
	segs := make([]boardThroughSegment, 0, len(all)-1)
	for i := 1; i < len(all); i++ {
		from, to := all[i-1], all[i]
		v := boardStepVertical(from, to, fallback)
		out, into := boardAxisSides(from, to, v)
		middleSeg := i > 1 && i < len(all)-1
		straight := middleSeg && ((v && math.Abs(from.x-to.x) < 0.5) || (!v && math.Abs(from.y-to.y) < 0.5))
		segs = append(segs, boardThroughSegment{from: from, to: to, out: out, into: into, straight: straight})
	}
	for i := 1; i < len(segs)-1; i++ {
		if segs[i].straight {
			continue
		}
		if i > 1 && segs[i-1].straight {
			segs[i].out = boardOppositeSide(segs[i-1].into)
		}
		if i < len(segs)-2 && segs[i+1].straight {
			segs[i].into = boardOppositeSide(segs[i+1].out)
		}
	}
	segs[0].out = srcSide
	segs[0].into = boardOppositeSide(segs[1].out)
	lastIdx := len(segs) - 1
	segs[lastIdx].out = boardOppositeSide(segs[lastIdx-1].into)
	segs[lastIdx].into = dstSide
	return segs
}

func savedBoardEdgeSample(a, b boardBox, edge args, points []boardPoint) ([]boardPoint, boardPoint) {
	out, in := text(objectField(edge, "source"), "port"), text(objectField(edge, "target"), "port")
	return boardEdgeSample(a.anchor(out), b.anchor(in), out, in, objectField(edge, "data"), points)
}

func boardEdgeSample(first, last boardPoint, fromPort, toPort string, data args, points []boardPoint) ([]boardPoint, boardPoint) {
	route := text(data, "route")
	srcSide, dstSide := boardPortSide(fromPort), boardPortSide(toPort)
	if len(points) > 0 {
		labelAt := boardWaypointsMiddle(points)
		switch route {
		case "curve":
			segs := boardThroughSegments(first, last, srcSide, dstSide, points)
			run := make([]boardPoint, 0, len(segs)*6+1)
			run = append(run, first)
			for _, seg := range segs {
				if seg.straight {
					run = append(run, seg.to)
					continue
				}
				minHandle := 0.0
				if seg.out == seg.into {
					minHandle = boardEdgeStub * 2
				}
				run = append(run, boardBezierSegment(seg.from, seg.to, seg.out, seg.into, minHandle, 6)...)
			}
			return run, labelAt
		case "elbow":
			segs := boardThroughSegments(first, last, srcSide, dstSide, points)
			out := make([]boardPoint, 0, len(segs)*4+1)
			out = append(out, first)
			for i, seg := range segs {
				if seg.straight {
					out = append(out, seg.to)
					continue
				}
				a, b := seg.from, seg.to
				aVert, bVert := boardSideVertical(seg.out), boardSideVertical(seg.into)
				if aVert == bVert {
					if seg.out == seg.into {
						if aVert {
							y := min(a.y, b.y) - boardEdgeStub
							if seg.out == "bottom" {
								y = max(a.y, b.y) + boardEdgeStub
							}
							out = append(out, boardPoint{a.x, y}, boardPoint{b.x, y}, b)
						} else {
							x := min(a.x, b.x) - boardEdgeStub
							if seg.out == "right" {
								x = max(a.x, b.x) + boardEdgeStub
							}
							out = append(out, boardPoint{x, a.y}, boardPoint{x, b.y}, b)
						}
					} else if aVert {
						y := (a.y + b.y) / 2
						out = append(out, boardPoint{a.x, y}, boardPoint{b.x, y}, b)
					} else {
						x := (a.x + b.x) / 2
						out = append(out, boardPoint{x, a.y}, boardPoint{x, b.y}, b)
					}
					continue
				}
				corner := boardPoint{b.x, a.y}
				if aVert {
					corner = boardPoint{a.x, b.y}
				}
				da, db := boardPortOutward(seg.out), boardPortOutward(seg.into)
				forwardA := (corner.x-a.x)*da.x + (corner.y-a.y)*da.y
				forwardB := (corner.x-b.x)*db.x + (corner.y-b.y)*db.y
				atStart, atEnd := i == 0, i == len(segs)-1
				needA := forwardA < -0.5
				if atStart {
					needA = forwardA < 0.5
				}
				needB := forwardB < -0.5
				if atEnd {
					needB = forwardB < 0.5
				}
				if !needA && !needB {
					out = append(out, corner, b)
					continue
				}
				stubA, stubB := atStart && needA, atEnd && needB
				a1, b1 := a, b
				if stubA {
					a1 = boardPoint{a.x + da.x*boardEdgeStub, a.y + da.y*boardEdgeStub}
					out = append(out, a1)
				}
				if stubB {
					b1 = boardPoint{b.x + db.x*boardEdgeStub, b.y + db.y*boardEdgeStub}
				}
				switch {
				case needA && !needB:
					if aVert {
						mx := (a1.x + b.x) / 2
						out = append(out, boardPoint{mx, a1.y}, boardPoint{mx, b.y})
					} else {
						my := (a1.y + b.y) / 2
						out = append(out, boardPoint{a1.x, my}, boardPoint{b.x, my})
					}
				case !needA && needB:
					if aVert {
						my := (a.y + b1.y) / 2
						out = append(out, boardPoint{a.x, my}, boardPoint{b1.x, my})
					} else {
						mx := (a.x + b1.x) / 2
						out = append(out, boardPoint{mx, a.y}, boardPoint{mx, b1.y})
					}
				default:
					if aVert {
						out = append(out, boardPoint{b1.x, a1.y})
					} else {
						out = append(out, boardPoint{a1.x, b1.y})
					}
				}
				if stubB {
					out = append(out, b1)
				}
				out = append(out, b)
			}
			return out, labelAt
		default:
			all := make([]boardPoint, 0, len(points)+2)
			all = append(all, first)
			all = append(all, points...)
			all = append(all, last)
			return all, labelAt
		}
	}
	switch route {
	case "curve":
		da, db := boardPortOutward(srcSide), boardPortOutward(dstSide)
		span := func(dir boardPoint) float64 {
			if dir.x != 0 {
				return math.Abs(last.x - first.x)
			}
			return math.Abs(last.y - first.y)
		}
		lenA := max(40.0, span(da)/2)
		lenB := max(40.0, span(db)/2)
		c1 := boardPoint{first.x + da.x*lenA, first.y + da.y*lenA}
		c2 := boardPoint{last.x + db.x*lenB, last.y + db.y*lenB}
		run := make([]boardPoint, 0, 9)
		run = append(run, first)
		run = append(run, boardBezierSegment(first, last, srcSide, dstSide, 40, 8)...)
		labelAt := boardPoint{
			x: (first.x + 3*c1.x + 3*c2.x + last.x) / 8,
			y: (first.y + 3*c1.y + 3*c2.y + last.y) / 8,
		}
		return run, labelAt
	case "elbow":
		turned := boardSideVertical(srcSide) && boardSideVertical(dstSide)
		flipPt := func(p boardPoint) boardPoint { return boardPoint{p.y, p.x} }
		flipSide := func(side string) string {
			switch side {
			case "left":
				return "top"
			case "right":
				return "bottom"
			case "top":
				return "left"
			default:
				return "right"
			}
		}
		s, t := first, last
		sSide, tSide := srcSide, dstSide
		if turned {
			s, t = flipPt(first), flipPt(last)
			sSide, tSide = flipSide(srcSide), flipSide(dstSide)
		}
		back := func(p boardPoint) boardPoint {
			if turned {
				return flipPt(p)
			}
			return p
		}
		ds, dt := boardPortOutward(sSide), boardPortOutward(tSide)
		s1 := boardPoint{s.x + ds.x*boardEdgeStub, s.y + ds.y*boardEdgeStub}
		t1 := boardPoint{t.x + dt.x*boardEdgeStub, t.y + dt.y*boardEdgeStub}
		var pts []boardPoint
		var label boardPoint
		switch {
		case ds.x != 0 && dt.x != 0 && ds.x == -dt.x && (t.x-s.x)*ds.x > 0:
			// DouUI's stepEdge only uses a dragged bend for facing ports
			// without waypoints. Zero is a saved value, not the default.
			bend := 0.5
			if data["bend"] != nil {
				bend = min(0.95, max(0.05, asNumber(data["bend"])))
			}
			mid := s.x + (t.x-s.x)*bend
			pts = []boardPoint{s, {mid, s.y}, {mid, t.y}, t}
			label = boardPoint{mid, (s.y + t.y) / 2}
		case ds.x != 0 && dt.x != 0:
			gap := math.Abs(s.y - t.y)
			my := max(s.y, t.y) + boardEdgeStub*2
			if gap >= boardEdgeStub*2 {
				my = (s.y + t.y) / 2
			}
			x1, x2 := s1.x, t1.x
			if ds.x == dt.x {
				if ds.x > 0 {
					x1 = max(s1.x, t1.x)
				} else {
					x1 = min(s1.x, t1.x)
				}
				x2 = x1
			}
			pts = []boardPoint{s, {x1, s.y}, {x1, my}, {x2, my}, {x2, t.y}, t}
			label = boardPoint{(x1 + x2) / 2, my}
		default:
			corner := boardPoint{s1.x, t1.y}
			if ds.x != 0 {
				corner = boardPoint{t1.x, s1.y}
			}
			pts = []boardPoint{s, s1, corner, t1, t}
			label = corner
		}
		out := make([]boardPoint, len(pts))
		for i, p := range pts {
			out[i] = back(p)
		}
		return out, back(label)
	}
	return []boardPoint{first, last}, boardPoint{(first.x + last.x) / 2, (first.y + last.y) / 2}
}

func (b boardBox) crosses(from, to boardPoint) bool {
	x0, x1, y0, y1 := b.x+4, b.x+b.w-4, b.y+4, b.y+b.h-4
	if x0 >= x1 || y0 >= y1 {
		return false
	}
	first, last := 0.0, 1.0
	for _, v := range [][4]float64{{from.x, to.x - from.x, x0, x1}, {from.y, to.y - from.y, y0, y1}} {
		position, distance, low, high := v[0], v[1], v[2], v[3]
		if math.Abs(distance) < 1e-9 {
			if position < low || position > high {
				return false
			}
			continue
		}
		one, two := (low-position)/distance, (high-position)/distance
		first, last = max(first, min(one, two)), min(last, max(one, two))
		if first > last {
			return false
		}
	}
	return true
}

const maxBoardLayoutCheck = 768

func (board whiteboard) problems() []string {
	if len(board.Nodes)+len(board.Edges) > maxBoardLayoutCheck {
		return []string{"the whiteboard has too many items to check its layout"}
	}
	nodes, boxes := boardItems(board.Nodes), map[string]boardBox{}
	var ids, problems []string
	for _, node := range board.Nodes {
		if kind := boardKind(node); kind == "drawing" || kind == "ink" {
			continue
		}
		id := text(node, "id")
		ids, boxes[id] = append(ids, id), bounds(node)
	}
	inside := func(id, ancestor string) bool {
		for depth := 0; depth < 64 && nodes[id] != nil; depth++ {
			id = text(nodes[id], "parent")
			if id == ancestor {
				return true
			}
		}
		return false
	}
	for i, id := range ids {
		box := boxes[id]
		node := nodes[id]
		for _, other := range ids[i+1:] {
			if !box.overlaps(boxes[other]) || inside(id, other) || inside(other, id) ||
				(boardKind(node) == "image" && text(node, "parent") != "") ||
				(boardKind(nodes[other]) == "image" && text(nodes[other], "parent") != "") {
				continue
			}
			problems = append(problems, fmt.Sprintf("items %q and %q overlap", id, other))
			if len(problems) >= 20 {
				return problems
			}
		}
		kind := boardKind(node)
		if _, supported := boardSizes[kind]; supported && kind != "text" {
			label := text(objectField(node, "data"), "text")
			_, height := boardTextSize(kind, label, box.w, 0, true)
			if label != "" && height > box.h+2 {
				problems = append(problems, fmt.Sprintf("the text of %q is cut off; shorten it", id))
			}
		}
		if len(problems) >= 20 {
			return problems
		}
	}
	type boardLabel struct {
		id string
		at boardBox
	}
	var labels []boardLabel
	for _, edge := range board.Edges {
		id, from, to := text(edge, "id"), boardEndpoint(edge, "source"), boardEndpoint(edge, "target")
		start, hasStart := boxes[from]
		end, hasEnd := boxes[to]
		if !hasStart || !hasEnd || from == to {
			continue
		}
		points := boardEdgePoints(edge)
		run, labelAt := savedBoardEdgeSample(start, end, edge, points)
		for _, item := range ids {
			// With saved waypoints a widened endpoint can engulf the path.
			// crosses uses an inset, so merely touching the port is allowed.
			if (len(points) == 0 && (item == from || item == to)) || inside(item, from) || inside(item, to) {
				continue
			}
			for i, p := range run[1:] {
				if boxes[item].crosses(run[i], p) {
					problems = append(problems, fmt.Sprintf("connector %q runs through item %q", id, item))
					break
				}
			}
			if len(problems) >= 20 {
				return problems
			}
		}
		label := text(edge, "label")
		if label == "" {
			continue
		}
		labelBox := boardLabelBox(labelAt, boardLabelWidth(label))
		for _, item := range ids {
			if labelBox.overlaps(boxes[item]) {
				problems = append(problems, fmt.Sprintf("the label of connector %q lies on item %q", id, item))
				if len(problems) >= 20 {
					return problems
				}
			}
		}
		for _, prior := range labels {
			if labelBox.overlaps(prior.at) {
				problems = append(problems, fmt.Sprintf("the labels of connectors %q and %q overlap", prior.id, id))
				if len(problems) >= 20 {
					return problems
				}
			}
		}
		labels = append(labels, boardLabel{id, labelBox})
	}
	return problems
}

func dashboardProblems(content string) []string {
	var snapshot struct {
		Data      args
		Dashboard struct{ Widgets []args }
	}
	if json.Unmarshal([]byte(content), &snapshot) != nil {
		return nil
	}
	var problems []string
	for _, widget := range snapshot.Dashboard.Widgets {
		id, kind := text(widget, "id"), text(widget, "type")
		props := objectField(widget, "props")
		if err := checkWidgetProps(kind, props); err != nil {
			problems = append(problems, fmt.Sprintf("widget %q: %s", id, err))
			continue
		}
		name, hasSource := props["source"].(string)
		if !hasSource {
			continue
		}
		data, exists := snapshot.Data[name]
		if !exists {
			problems = append(problems, fmt.Sprintf("widget %q reads data set %q, which is missing", id, name))
			continue
		}
		if kind == "stat" {
			for _, key := range []string{"field", "delta", "trend"} {
				if path, present := props[key].(string); present {
					value := widgetValueAt(data, path)
					_, number := value.(float64)
					_, array := value.([]any)
					if (key == "trend" && !array) || (key != "trend" && !number) {
						problems = append(problems, fmt.Sprintf("widget %q: props.%s %q has the wrong value type in data set %q", id, key, path, name))
					}
				}
			}
			continue
		}
		if kind == "pending" || kind == "text" {
			continue
		}
		path := text(props, "path")
		rows, ok := widgetValueAt(data, path).([]any)
		if !ok {
			problems = append(problems, fmt.Sprintf("widget %q: %q in data set %q is not a list of rows", id, path, name))
			continue
		}
		if len(rows) == 0 {
			continue
		}
		first, ok := rows[0].(args)
		if !ok {
			continue
		}
		var keys []string
		switch kind {
		case "chart":
			keys, _ = stringsOf(props["y"])
			keys = append([]string{text(props, "x")}, keys...)
		case "table":
			columns, _ := artifactObjects(props["columns"])
			for _, column := range columns {
				keys = append(keys, text(column, "key"))
			}
		}
		for _, key := range keys {
			root, _, _ := strings.Cut(key, ".")
			if _, exists := first[root]; !exists {
				problems = append(problems, fmt.Sprintf("widget %q: rows of data set %q have no %q", id, name, key))
			}
		}
	}
	return problems[:min(len(problems), 20)]
}

func widgetValueAt(value any, path string) any {
	if path != "" {
		for key := range strings.SplitSeq(path, ".") {
			fields, _ := value.(args)
			value = fields[key]
		}
	}
	return value
}
