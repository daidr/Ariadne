package runner

import "math"

func setBoardRoute(edge args, route boardEdgeRoute) {
	objectField(edge, "source")["port"] = route.fromPort
	objectField(edge, "target")["port"] = route.toPort
	if len(route.points) > 0 {
		edge["points"] = route.points
	} else {
		delete(edge, "points")
	}
}

// A document edit normally leaves the saved coordinates intact. Unlike a full
// layout, we have no ranks here: check the actual path against the placed boxes.
func (board whiteboard) routePlacedEdges(nodes map[string]args, changed, resized map[string]bool, direction string) {
	// Text height can require a full wrapping pass. Measure each node once,
	// even if many saved links share it as an endpoint.
	boxes := make(map[string]boardBox, len(nodes))
	var obstacles []boardBox
	for _, n := range board.Nodes {
		box := bounds(n)
		boxes[text(n, "id")] = box
		if kind := boardKind(n); n["parent"] == nil && kind != "ink" && kind != "drawing" {
			obstacles = append(obstacles, box)
		}
	}

	// Reserve unchanged links before testing the old routes of resized nodes.
	// Only reroute an existing link if its path or label is now blocked.
	var saved, recheck, pending []args
	for _, edge := range board.Edges {
		from, to := boardEndpoint(edge, "source"), boardEndpoint(edge, "target")
		reroute := changed[text(edge, "id")]
		if len(board.Nodes)+len(board.Edges) > maxBoardLayoutCheck || from == to || nodes[from]["parent"] != nil || nodes[to]["parent"] != nil {
			if reroute {
				out, in := boardPorts(boxes[from], boxes[to], direction)
				setBoardRoute(edge, boardEdgeRoute{fromPort: out, toPort: in})
			}
			continue
		}
		switch {
		case reroute:
			pending = append(pending, edge)
		case resized[from] || resized[to]:
			recheck = append(recheck, edge)
		default:
			saved = append(saved, edge)
		}
	}
	direct := make(map[[2]string]bool)
	reserve := func(edge args, nPoints int, at boardPoint) {
		if nPoints == 0 {
			direct[[2]string{boardEndpoint(edge, "source"), boardEndpoint(edge, "target")}] = true
		}
		// Reserve the center of an unlabeled bypass too, so another link
		// can't retrace the same run in the opposite direction.
		if label := text(edge, "label"); label != "" || nPoints >= 2 {
			obstacles = append(obstacles, boardLabelBox(at, max(22, boardLabelWidth(label))))
		}
	}
	for _, edge := range append(saved, recheck...) {
		from, to := boardEndpoint(edge, "source"), boardEndpoint(edge, "target")
		points := boardEdgePoints(edge)
		check := resized[from] || resized[to]
		if !check && len(points) == 0 && text(edge, "label") == "" {
			direct[[2]string{from, to}] = true
			continue
		}
		run, at := savedBoardEdgeSample(boxes[from], boxes[to], edge, points)
		if check {
			if _, blocked := boardPathBlocker(run, at, boardLabelWidth(text(edge, "label")), obstacles); blocked {
				pending = append(pending, edge)
				continue
			}
		}
		reserve(edge, len(points), at)
	}
	for _, edge := range pending {
		from, to := boardEndpoint(edge, "source"), boardEndpoint(edge, "target")
		a, b := boxes[from], boxes[to]
		out, in := boardPorts(a, b, direction)
		data, label := objectField(edge, "data"), text(edge, "label")
		route := boardEdgeRoute{fromPort: out, toPort: in}
		run, at := boardEdgeSample(a.anchor(out), b.anchor(in), out, in, data, nil)
		parallel := direct[[2]string{from, to}]
		_, blocked := boardPathBlocker(run, at, boardLabelWidth(label), obstacles)
		if blocked || parallel || direct[[2]string{to, from}] {
			if bypass, center, ok := placedBoardBypass(a, b, out, in, data, label, parallel, obstacles); ok {
				route, at = bypass, center
			} else if !changed[text(edge, "id")] {
				// A failed repair after resize should not erase a saved route.
				points := boardEdgePoints(edge)
				_, at = savedBoardEdgeSample(a, b, edge, points)
				reserve(edge, len(points), at)
				continue
			}
		}
		setBoardRoute(edge, route)
		reserve(edge, len(route.points), at)
	}
}

func boardPathBlocker(run []boardPoint, at boardPoint, labelWidth float64, obstacles []boardBox) (boardBox, bool) {
	box := boardLabelBox(at, labelWidth)
	for _, obstacle := range obstacles {
		if labelWidth > 0 && obstacle.overlaps(box) {
			return obstacle, true
		}
		for i, p := range run[1:] {
			if obstacle.crosses(run[i], p) {
				return obstacle, true
			}
		}
	}
	return boardBox{}, false
}

// Try the closer flank first, keeping the lane local to this pair (a distant
// note should not push the line to the far side of the entire whiteboard).
func placedBoardBypass(a, b boardBox, out, in string, data args, label string, parallel bool, obstacles []boardBox) (boardEdgeRoute, boardPoint, bool) {
	horizontal := !boardSideVertical(out)
	a0, a1, l1, r1 := boardAxisRange(a, horizontal)
	b0, b1, l2, r2 := boardAxisRange(b, horizontal)
	start, end := (a0+a1)/2, (b0+b1)/2
	lo, hi := min(l1, l2), max(r1, r2)
	near, far := lo, hi
	width := boardLabelWidth(label)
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
			// A label can hit a sibling just beyond the first lane. Advance
			// strictly outward to a new blocker boundary on every retry.
			for {
				pts := []args{makeBoardWaypoint(p+turn, lane, horizontal), makeBoardWaypoint(q-turn, lane, horizontal)}
				run, at := boardEdgeSample(a.anchor(from), b.anchor(to), from, to, data, boardEdgePoints(args{"points": pts}))
				block, hit := boardPathBlocker(run, at, width, obstacles)
				if !hit {
					return boardEdgeRoute{from, to, pts}, at, true
				}
				_, _, left, right := boardAxisRange(block, horizontal)
				if lane < lo && left-clearance < lane {
					lane = left - clearance
				} else if lane > hi && right+clearance > lane {
					lane = right + clearance
				} else {
					break
				}
			}
		}
	}
	return boardEdgeRoute{}, boardPoint{}, false
}
