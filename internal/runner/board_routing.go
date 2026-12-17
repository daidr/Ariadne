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

// Only nodes and visible labels can invalidate an existing route. Markers
// keep newly routed links off unlabeled lanes; they aren't visible obstacles.
type boardRoutingSpace struct {
	obstacles []boardBox
	markers   []boardBox
	direct    map[[2]string]bool
	lanes     map[[2]string]boardBox
}

func boardLanePair(from, to string) [2]string {
	return [2]string{min(from, to), max(from, to)}
}

func (s *boardRoutingSpace) reserve(edge args, nPoints int, at boardPoint) {
	from, to := boardEndpoint(edge, "source"), boardEndpoint(edge, "target")
	if nPoints == 0 {
		s.direct[[2]string{from, to}] = true
	}
	width := boardLabelWidth(text(edge, "label"))
	if width > 0 {
		s.obstacles = append(s.obstacles, boardLabelBox(at, width))
	}
	if nPoints < 2 {
		return
	}
	box := boardLabelBox(at, max(22, width))
	if width == 0 {
		s.markers = append(s.markers, box)
	}
	// Start the next parallel or reverse bypass beyond the occupied lanes
	// instead of rediscovering each inner lane via collision retries.
	pair := boardLanePair(from, to)
	if prev, ok := s.lanes[pair]; ok {
		x, y := min(prev.x, box.x), min(prev.y, box.y)
		box = boardBox{x, y, max(prev.x+prev.w, box.x+box.w) - x, max(prev.y+prev.h, box.y+box.h) - y}
	}
	s.lanes[pair] = box
}

func (s *boardRoutingSpace) blocker(run []boardPoint, at boardPoint, width float64) (boardBox, bool) {
	if box, hit := boardPathBlocker(run, at, width, s.obstacles); hit {
		return box, true
	}
	return boardPathBlocker(run, at, width, s.markers)
}

// A document edit normally leaves the saved coordinates intact. Unlike a full
// layout, we have no ranks here: check the actual path against the placed boxes.
func (board whiteboard) routePlacedEdges(nodes map[string]args, changed, resized map[string]bool, direction string) {
	// Text height can require a full wrapping pass. Measure each node once,
	// even if many saved links share it as an endpoint.
	boxes := make(map[string]boardBox, len(nodes))
	space := boardRoutingSpace{direct: make(map[[2]string]bool), lanes: make(map[[2]string]boardBox)}
	for _, n := range board.Nodes {
		box := bounds(n)
		boxes[text(n, "id")] = box
		if kind := boardKind(n); n["parent"] == nil && kind != "ink" && kind != "drawing" {
			space.obstacles = append(space.obstacles, box)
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
	for _, edge := range append(saved, recheck...) {
		from, to := boardEndpoint(edge, "source"), boardEndpoint(edge, "target")
		points := boardEdgePoints(edge)
		check := resized[from] || resized[to]
		if !check && len(points) == 0 && text(edge, "label") == "" {
			space.direct[[2]string{from, to}] = true
			continue
		}
		run, at := savedBoardEdgeSample(boxes[from], boxes[to], edge, points)
		if check {
			if _, blocked := boardPathBlocker(run, at, boardLabelWidth(text(edge, "label")), space.obstacles); blocked {
				pending = append(pending, edge)
				continue
			}
		}
		space.reserve(edge, len(points), at)
	}
	for _, edge := range pending {
		from, to := boardEndpoint(edge, "source"), boardEndpoint(edge, "target")
		a, b := boxes[from], boxes[to]
		out, in := boardPorts(a, b, direction)
		data, label := objectField(edge, "data"), text(edge, "label")
		route := boardEdgeRoute{fromPort: out, toPort: in}
		run, at := boardEdgeSample(a.anchor(out), b.anchor(in), out, in, data, nil)
		parallel := space.direct[[2]string{from, to}]
		blocked := parallel || space.direct[[2]string{to, from}]
		if !blocked {
			_, blocked = space.blocker(run, at, boardLabelWidth(label))
		}
		if blocked {
			if bypass, center, ok := space.bypass(a, b, route, edge, parallel); ok {
				route, at = bypass, center
			} else if !changed[text(edge, "id")] {
				// A failed repair after resize should not erase a saved route.
				points := boardEdgePoints(edge)
				_, at = savedBoardEdgeSample(a, b, edge, points)
				space.reserve(edge, len(points), at)
				continue
			}
		}
		setBoardRoute(edge, route)
		space.reserve(edge, len(route.points), at)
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
func (s *boardRoutingSpace) bypass(a, b boardBox, direct boardEdgeRoute, edge args, parallel bool) (boardEdgeRoute, boardPoint, bool) {
	data, label := objectField(edge, "data"), text(edge, "label")
	horizontal := !boardSideVertical(direct.fromPort)
	a0, a1, l1, r1 := boardAxisRange(a, horizontal)
	b0, b1, l2, r2 := boardAxisRange(b, horizontal)
	start, end := (a0+a1)/2, (b0+b1)/2
	lo, hi := min(l1, l2), max(r1, r2)
	near, far := lo, hi
	pair := boardLanePair(boardEndpoint(edge, "source"), boardEndpoint(edge, "target"))
	if occupied, ok := s.lanes[pair]; ok {
		_, _, left, right := boardAxisRange(occupied, horizontal)
		near, far = min(near, left), max(far, right)
	}
	width := boardLabelWidth(label)
	clearance := max(36, boardLabelCrossHalf(label, horizontal)+18)
	for _, obstacle := range s.obstacles {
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
			from, to := direct.fromPort, direct.toPort
			if sidePorts {
				from, to = boardOuterPorts(horizontal, lane < lo)
			}
			// A label can hit a sibling just beyond the first lane. Advance
			// strictly outward to a new blocker boundary on every retry.
			for {
				pts := []args{makeBoardWaypoint(p+turn, lane, horizontal), makeBoardWaypoint(q-turn, lane, horizontal)}
				run, at := boardEdgeSample(a.anchor(from), b.anchor(to), from, to, data, boardEdgePoints(args{"points": pts}))
				block, hit := s.blocker(run, at, width)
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
