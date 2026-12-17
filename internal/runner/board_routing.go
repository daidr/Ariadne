package runner

import "math"

// A document edit normally leaves the saved coordinates intact. Unlike a full
// layout, we have no ranks here: check the actual path against the placed boxes
// and change only links that already needed new ports.
func (board whiteboard) routePlacedEdges(nodes map[string]args, changed map[string]bool) {
	if len(board.Nodes)+len(board.Edges) > maxBoardLayoutCheck {
		return
	}
	var obstacles []boardBox
	for _, n := range board.Nodes {
		if kind := boardKind(n); n["parent"] == nil && kind != "ink" && kind != "drawing" {
			obstacles = append(obstacles, bounds(n))
		}
	}
	direct := make(map[[2]string]bool)
	// Reserve saved links first, regardless of where a new link appears in the input.
	for _, routing := range []bool{false, true} {
		for _, edge := range board.Edges {
			if changed[text(edge, "id")] != routing {
				continue
			}
			from, to := boardEndpoint(edge, "source"), boardEndpoint(edge, "target")
			if from == to || nodes[from]["parent"] != nil || nodes[to]["parent"] != nil {
				continue
			}
			a, b := bounds(nodes[from]), bounds(nodes[to])
			src, dst := objectField(edge, "source"), objectField(edge, "target")
			out, in := text(src, "port"), text(dst, "port")
			route := text(objectField(edge, "data"), "route")
			label := text(edge, "label")
			points := boardEdgePoints(edge)
			run, at := boardEdgeSample(a.anchor(out), b.anchor(in), out, in, route, points)
			if routing {
				parallel := direct[[2]string{from, to}]
				if parallel || direct[[2]string{to, from}] || boardPathBlocked(run, at, label, obstacles) {
					if bypass, ok := placedBoardBypass(a, b, out, in, route, label, parallel, obstacles); ok {
						src["port"], dst["port"] = bypass.fromPort, bypass.toPort
						edge["points"] = bypass.points
						points = boardEdgePoints(edge)
						at = boardWaypointsMiddle(points)
					}
				}
			}
			if len(points) == 0 {
				direct[[2]string{from, to}] = true
			}
			if label != "" || len(points) >= 2 {
				// Reserve the center of an unlabeled bypass too, so another
				// link can't retrace the same run in the opposite direction.
				obstacles = append(obstacles, boardLabelBox(at, max(22, boardLabelWidth(label))))
			}
		}
	}
}

func boardPathBlocked(run []boardPoint, at boardPoint, label string, obstacles []boardBox) bool {
	box := boardLabelBox(at, boardLabelWidth(label))
	for _, obstacle := range obstacles {
		if label != "" && obstacle.overlaps(box) {
			return true
		}
		for i, p := range run[1:] {
			if obstacle.crosses(run[i], p) {
				return true
			}
		}
	}
	return false
}

// Try the closer flank first, keeping the lane local to this pair (a distant
// note should not push the line to the far side of the entire whiteboard).
func placedBoardBypass(a, b boardBox, out, in, route, label string, parallel bool, obstacles []boardBox) (boardEdgeRoute, bool) {
	horizontal := !boardSideVertical(out)
	a0, a1, l1, r1 := boardAxisRange(a, horizontal)
	b0, b1, l2, r2 := boardAxisRange(b, horizontal)
	start, end := (a0+a1)/2, (b0+b1)/2
	lo, hi := min(l1, l2), max(r1, r2)
	near, far := lo, hi
	clearance := max(36, boardLabelCrossHalf(label, horizontal)+18)
	for _, obstacle := range obstacles {
		m0, m1, c0, c1 := boardAxisRange(obstacle, horizontal)
		if m0 <= max(start, end) && m1 >= min(start, end) && c0 <= hi+clearance && c1 >= lo-clearance {
			near, far = min(near, c0), max(far, c1)
		}
	}
	lanes := []float64{far + clearance, near - clearance}
	center := (l1 + r1 + l2 + r2) / 4
	if center-near < far-center {
		lanes[0], lanes[1] = lanes[1], lanes[0]
	}
	// If siblings block both side ports, try exiting into the gap instead.
	// Parallel links keep the forward ports, as they do during full layout.
	for _, sidePorts := range []bool{true, false} {
		if sidePorts && parallel {
			continue
		}
		p, q := start, end
		if !sidePorts {
			if start < end {
				p, q = a1, b0
			} else {
				p, q = a0, b1
			}
		}
		if (q-p)*(end-start) <= 0 || math.Abs(q-p) < 12 {
			continue
		}
		turn := math.Copysign(min(40, math.Abs(q-p)/3), q-p)
		for _, lane := range lanes {
			from, to := out, in
			if sidePorts {
				from, to = boardOuterPorts(horizontal, lane < lo)
			}
			pts := []args{makeBoardWaypoint(p+turn, lane, horizontal), makeBoardWaypoint(q-turn, lane, horizontal)}
			run, at := boardEdgeSample(a.anchor(from), b.anchor(to), from, to, route, boardEdgePoints(args{"points": pts}))
			if !boardPathBlocked(run, at, label, obstacles) {
				return boardEdgeRoute{from, to, pts}, true
			}
		}
	}
	return boardEdgeRoute{}, false
}
