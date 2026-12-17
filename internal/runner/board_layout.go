package runner

import (
	"math"
	"slices"
	"strings"
)

const (
	boardTextFontSize   = 16.0
	boardTextLineHeight = 24.0 // 16px * 1.5 in @dou-ui/flow `.is-text > .dou-whiteboard-node__text`
	boardTextPadX       = 16.0 // 8px left + 8px right
	boardTextPadY       = 8.0  // 4px top + 4px bottom
	boardTextSafetyPad  = 14.0 // cushion for cross-platform font metrics and descenders

	optionBodyFontSize   = 14.0 // --dou-font-size-md in OptionNode.vue `.option-body-text`
	optionBodyLineHeight = 23.0 // 14px * 1.6 = 22.4px rounded up for safety
	optionBodyPadX       = 28.0 // 2px outer border + 24px horizontal padding + 2px cushion
	optionBodyPadY       = 26.0 // 1px divider + 10px top + 14px bottom + 1px cushion
	optionBodySafetyPad  = 12.0 // cushion for cross-platform font metrics and descenders
)

func isWideBoardRune(r rune) bool {
	return (r >= 0x1100 && r <= 0x115f) ||
		(r >= 0x2e80 && r <= 0xa4cf) ||
		(r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe30 && r <= 0xfe4f) ||
		(r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x2013 && r <= 0x2015) ||
		(r >= 0x2018 && r <= 0x201d) ||
		r == 0x2026
}

func boardRuneEm(r rune) float64 {
	switch {
	case r >= 0x1f300:
		return 1.25
	case isWideBoardRune(r):
		return 1.0
	case r == ' ' || r == '\t':
		return 0.35
	case r >= 'A' && r <= 'Z':
		return 0.72
	default:
		return 0.6
	}
}

func boardTextWidth(value string, font float64) float64 {
	var em float64
	for _, r := range value {
		em += boardRuneEm(r)
	}
	return em * font
}

func boardTextNodeHeight(content string, width float64) float64 {
	inner := max(boardTextFontSize, width-boardTextPadX)
	lines := boardLineCount(content, boardTextFontSize, inner)
	return math.Round(lines*boardTextLineHeight + boardTextPadY + boardTextSafetyPad)
}

func optionBodyTextHeight(content string, frameWidth float64) float64 {
	inner := max(optionBodyFontSize, frameWidth-optionBodyPadX)
	lines := boardLineCount(content, optionBodyFontSize, inner)
	return math.Round(lines*optionBodyLineHeight + optionBodyPadY + optionBodySafetyPad)
}

func boardTextSize(kind, content string, w, h float64, fixedWidth bool) (float64, float64) {
	padX, padY, roomy := 16.0, 12.0, 1.0
	switch kind {
	case "sticky":
		padY = 16
	case "ellipse":
		roomy = 1.3
	case "diamond":
		roomy = 1.6
	}
	font := 14.0
	if kind == "text" {
		font = boardTextFontSize
	}
	var longest float64
	for line := range strings.SplitSeq(content, "\n") {
		longest = max(longest, boardTextWidth(line, font))
	}
	if kind == "text" {
		if !fixedWidth {
			w = min(480, max(w, longest+20))
		}
		return math.Round(w), math.Round(max(h, boardTextNodeHeight(content, w)))
	}
	if !fixedWidth {
		w = max(w, min(280, (longest+2*padX)*roomy+2))
	}
	inner := max(font, w/roomy-2*padX)
	lines := boardLineCount(content, font, inner)
	return math.Round(w), math.Round(max(h, (lines*21+2*padY)*roomy+2))
}

// boardLineCount estimates wrapped visual lines for CSS `white-space: pre-wrap; overflow-wrap: anywhere;`.
// It simulates greedy word-boundary wrapping (breaking between wide/CJK runes and whitespace, keeping
// narrow word runs intact unless wider than the line) with a conservative metric factor across fonts.
func boardLineCount(content string, font, width float64) float64 {
	if width <= 0 {
		width = max(font, 16)
	}
	limit := max(font, width/1.10)
	var total float64
	for para := range strings.SplitSeq(content, "\n") {
		if para == "" {
			total++
			continue
		}
		lines := 1.0
		cur := 0.0
		runes := []rune(para)
		for i := 0; i < len(runes); {
			r := runes[i]
			var tokenW float64
			isSpace := false
			switch {
			case r == ' ' || r == '\t':
				isSpace = true
				tokenW = boardRuneEm(r) * font
				i++
			case r >= 0x1f300 || isWideBoardRune(r):
				tokenW = boardRuneEm(r) * font
				i++
			default:
				j := i
				for j < len(runes) {
					rj := runes[j]
					if rj == ' ' || rj == '\t' || rj >= 0x1f300 || isWideBoardRune(rj) {
						break
					}
					tokenW += boardRuneEm(rj) * font
					j++
				}
				i = j
			}
			if cur == 0 {
				if tokenW <= limit {
					cur = tokenW
				} else {
					extra := math.Floor((tokenW - 1e-9) / limit)
					lines += extra
					cur = tokenW - extra*limit
				}
				continue
			}
			if cur+tokenW <= limit {
				cur += tokenW
				continue
			}
			lines++
			if isSpace {
				cur = 0
			} else if tokenW <= limit {
				cur = tokenW
			} else {
				extra := math.Floor((tokenW - 1e-9) / limit)
				lines += extra
				cur = tokenW - extra*limit
			}
		}
		total += lines
	}
	return total
}

type boardEdgeRoute struct {
	fromPort string
	toPort   string
	points   []args
}

type boardOuterLane struct {
	loMajor   float64
	hiMajor   float64
	crossPos  float64
	crossHalf float64
}

func boardOuterPorts(horizontal, near bool) (string, string) {
	if horizontal {
		if near {
			return "top", "top-in"
		}
		return "bottom", "bottom-in"
	}
	if near {
		return "left", "left-in"
	}
	return "right", "right-in"
}

const boardMaxLabelWidth = 200.0

func boardLabelWidth(label string) float64 {
	if label == "" {
		return 0
	}
	// @dou-ui/flow: 13px text, 6px padding and a 1px border on each side.
	return min(boardMaxLabelWidth, boardTextWidth(label, 13)+14)
}

func boardLabelBox(at boardPoint, width float64) boardBox {
	return boardBox{at.x - width/2, at.y - 11, width, 22}
}

// For two branches sharing a port, the distance between label centers is
// half the distance between the other two endpoints. Widen only the gap
// between those siblings, not the whole layer or every gap in the board.
func (board *whiteboard) siblingGaps(rows [][]string, ranks map[string]int, nodes map[string]args, horizontal bool) map[string]float64 {
	labels := make(map[string]map[string]float64)
	for _, edge := range board.Edges {
		from, to := boardEndpoint(edge, "source"), boardEndpoint(edge, "target")
		a, okA := ranks[from]
		b, okB := ranks[to]
		if !okA || !okB || b-a != 1 || text(edge, "label") == "" {
			continue
		}
		width := 2 * boardLabelCrossHalf(text(edge, "label"), horizontal)
		for _, pair := range [][2]string{{from, to}, {to, from}} {
			id, other := pair[0], pair[1]
			if labels[id] == nil {
				labels[id] = make(map[string]float64)
			}
			labels[id][other] = max(labels[id][other], width)
		}
	}
	const minGap = 48.0
	gaps := make(map[string]float64)
	for _, row := range rows {
		// Track the last labeled branch at each port, even when other
		// siblings intervene. Measure in node coordinates (2x label space).
		lastEnd := make(map[string]float64)
		lastLabeled := 0
		cursor := 0.0
		for i, id := range row {
			_, size := boardAxes(bounds(nodes[id]), horizontal)
			center := cursor + size/2
			gap := 0.0
			if i > 0 {
				gap = minGap
			}
			for shared, w := range labels[id] {
				if end, ok := lastEnd[shared]; ok {
					gap = max(gap, math.Ceil(end+24+w-center)) // 12px label gap
				}
			}
			for shared, w := range labels[id] {
				lastEnd[shared] = center + gap + w
			}
			gaps[id] = gap
			if len(labels[id]) > 0 {
				// Share the extra space with intervening unlabeled branches
				// so their lines don't disappear behind the preceding label.
				if gap > minGap && i-lastLabeled > 1 {
					for _, sibling := range row[lastLabeled+1 : i+1] {
						gaps[sibling] = minGap + (gap-minGap)/float64(i-lastLabeled)
					}
				}
				lastLabeled = i
			}
			cursor += size + gap
		}
	}
	return gaps
}

func boardRankGap(label, direction string) float64 {
	if label == "" {
		return 80
	}
	if direction == "down" {
		return 104
	}
	return max(80, boardLabelWidth(label)+48)
}

func boardLabelCrossHalf(label string, horizontal bool) float64 {
	if label == "" {
		return 0
	}
	if horizontal {
		return 14
	}
	return boardLabelWidth(label) / 2
}

func boardAxisRange(box boardBox, horizontal bool) (majorLo, majorHi, crossLo, crossHi float64) {
	if horizontal {
		return box.x, box.x + box.w, box.y, box.y + box.h
	}
	return box.y, box.y + box.h, box.x, box.x + box.w
}

func boardEdgePoints(edge args) []boardPoint {
	switch raw := edge["points"].(type) {
	case []args:
		n := min(len(raw), 256)
		pts := make([]boardPoint, 0, n)
		for _, at := range raw[:n] {
			pts = append(pts, boardPoint{asNumber(at["x"]), asNumber(at["y"])})
		}
		return pts
	case []any:
		n := min(len(raw), 256)
		pts := make([]boardPoint, 0, n)
		for _, entry := range raw[:n] {
			if at, ok := entry.(args); ok {
				pts = append(pts, boardPoint{asNumber(at["x"]), asNumber(at["y"])})
			}
		}
		return pts
	}
	return nil
}

func (board *whiteboard) layOutRanks(movable []string, nodes map[string]args, fixed []boardBox, direction string) map[string]boardEdgeRoute {
	routes := map[string]boardEdgeRoute{}
	if len(movable) == 0 {
		return routes
	}
	included := map[string]bool{}
	inDegree := map[string]int{}
	adj := map[string][]string{}
	var origin boardPoint
	hasOrigin := false
	for _, id := range movable {
		included[id] = true
		node := nodes[id]
		x, xOK := node["x"].(float64)
		y, yOK := node["y"].(float64)
		if xOK && yOK {
			if hasOrigin {
				origin.x, origin.y = min(origin.x, x), min(origin.y, y)
			} else {
				origin, hasOrigin = boardPoint{x, y}, true
			}
		}
	}
	unique := map[[2]string]bool{}
	for _, edge := range board.Edges {
		from, to := boardEndpoint(edge, "source"), boardEndpoint(edge, "target")
		pair := [2]string{from, to}
		if from != to && included[from] && included[to] && !unique[pair] {
			unique[pair] = true
			inDegree[to]++
			adj[from] = append(adj[from], to)
		}
	}

	// Break cycles via DFS starting from natural zero-indegree sources so back-edges
	// (retries, loops, rework) are identified accurately regardless of JSON item order.
	state := map[string]int{}
	order := make([]string, 0, len(movable))
	backEdges := map[[2]string]bool{}
	var visit func(string)
	visit = func(id string) {
		state[id] = 1
		for _, next := range adj[id] {
			switch state[next] {
			case 1:
				backEdges[[2]string{id, next}] = true
			case 0:
				visit(next)
			}
		}
		state[id] = 2
		order = append(order, id)
	}
	for _, id := range movable {
		if inDegree[id] == 0 && state[id] == 0 {
			visit(id)
		}
	}
	for _, id := range movable {
		if state[id] == 0 {
			visit(id)
		}
	}
	slices.Reverse(order)

	dagPreds := map[string][]string{}
	dagSuccs := map[string][]string{}
	for _, id := range order {
		for _, next := range adj[id] {
			if backEdges[[2]string{id, next}] {
				continue
			}
			dagSuccs[id] = append(dagSuccs[id], next)
			dagPreds[next] = append(dagPreds[next], id)
		}
	}
	ranks := map[string]int{}
	for _, id := range order {
		r := 0
		for _, pred := range dagPreds[id] {
			r = max(r, ranks[pred]+1)
		}
		ranks[id] = r
	}
	// Pull pure source nodes closer to their earliest successor to avoid unnecessary long skip edges.
	for i := len(order) - 1; i >= 0; i-- {
		id := order[i]
		succs := dagSuccs[id]
		if len(dagPreds[id]) != 0 || len(succs) == 0 {
			continue
		}
		earliest := ranks[succs[0]]
		for _, s := range succs[1:] {
			earliest = min(earliest, ranks[s])
		}
		if earliest > 0 {
			ranks[id] = earliest - 1
		}
	}

	maxRank := 0
	for _, id := range movable {
		maxRank = max(maxRank, ranks[id])
	}
	rawRows := make([][]string, maxRank+1)
	for _, id := range movable {
		rawRows[ranks[id]] = append(rawRows[ranks[id]], id)
	}
	var rows [][]string
	for _, ids := range rawRows {
		if len(ids) == 0 {
			continue
		}
		newRank := len(rows)
		for _, id := range ids {
			ranks[id] = newRank
		}
		rows = append(rows, ids)
	}

	horizontal := direction == "right"
	if len(unique) == 0 {
		// Pack disconnected items into rows of a usable width.
		var total, maxBreadth float64
		for _, id := range movable {
			major, cross := boardAxes(bounds(nodes[id]), horizontal)
			total += (major + 40) * (cross + 40)
			maxBreadth = max(maxBreadth, cross)
		}
		rowWidth := max(maxBreadth, math.Sqrt(total*16/9))
		rows = nil
		var used float64
		for _, id := range movable {
			_, cross := boardAxes(bounds(nodes[id]), horizontal)
			if len(rows) == 0 || (used > 0 && used+cross > rowWidth) {
				rows = append(rows, nil)
				used = 0
			}
			row := len(rows) - 1
			rows[row] = append(rows[row], id)
			ranks[id] = row
			used += cross + 40
		}
	} else {
		rows = minimizeBoardCrossings(rows, ranks, unique, movable)
	}

	crossGaps := board.siblingGaps(rows, ranks, nodes, horizontal)
	rankGaps := make([]float64, len(rows))
	for i := range rankGaps {
		rankGaps[i] = 80
	}
	for _, edge := range board.Edges {
		from, to := boardEndpoint(edge, "source"), boardEndpoint(edge, "target")
		if from == to || !included[from] || !included[to] {
			continue
		}
		diff := ranks[to] - ranks[from]
		if diff == 1 || diff == -1 {
			g := min(ranks[from], ranks[to])
			rankGaps[g] = max(rankGaps[g], boardRankGap(text(edge, "label"), direction))
		}
	}

	widths := make([]float64, len(rows))
	var widest float64
	for rank, ids := range rows {
		for _, id := range ids {
			_, cross := boardAxes(bounds(nodes[id]), horizontal)
			widths[rank] += crossGaps[id] + cross
		}
		widest = max(widest, widths[rank])
	}
	offsets := make([]float64, len(rows))
	thicknesses := make([]float64, len(rows))
	gapMids := make([]float64, len(rows))
	rankMinCross := make([]float64, len(rows))
	rankMaxCross := make([]float64, len(rows))
	major := 0.0
	for rank, ids := range rows {
		offsets[rank] = major
		thickness := 0.0
		for _, id := range ids {
			size, _ := boardAxes(bounds(nodes[id]), horizontal)
			thickness = max(thickness, size)
		}
		thicknesses[rank] = thickness
		startCross := (widest - widths[rank]) / 2
		rankMinCross[rank] = startCross
		cross := startCross
		for _, id := range ids {
			node := nodes[id]
			size, breadth := boardAxes(bounds(node), horizontal)
			nodeMajor := major + (thickness-size)/2
			cross += crossGaps[id]
			writeBoardPosition(node, nodeMajor, cross, horizontal)
			cross += breadth
		}
		rankMaxCross[rank] = startCross + widths[rank]
		gapMids[rank] = major + thickness + rankGaps[rank]/2
		major += thickness + rankGaps[rank]
	}

	fwdFrom, fwdTo := "bottom", "top-in"
	revFrom, revTo := "top", "bottom-in"
	if horizontal {
		fwdFrom, fwdTo = "right", "left-in"
		revFrom, revTo = "left", "right-in"
	}

	isOuterBoundary := func(rank int, nodeID, side string) bool {
		layer := rows[rank]
		if len(layer) == 0 {
			return false
		}
		if side == "near" {
			return layer[0] == nodeID
		}
		return layer[len(layer)-1] == nodeID
	}

	var nearLanes, farLanes []boardOuterLane
	chooseOuterSide := func(loMajor, hiMajor, midCross float64) string {
		overlaps := func(lanes []boardOuterLane) int {
			count := 0
			for _, l := range lanes {
				if l.loMajor <= hiMajor+16 && loMajor-16 <= l.hiMajor {
					count++
				}
			}
			return count
		}
		center := widest / 2
		if midCross < center-1 {
			return "near"
		}
		if midCross > center+1 {
			return "far"
		}
		if overlaps(farLanes) > 0 && overlaps(nearLanes) < overlaps(farLanes) {
			return "near"
		}
		return "far"
	}

	allocateOuterLaneOn := func(side string, loRank, hiRank int, includeLo, includeHi bool, loMajor, hiMajor, midCross, crossHalf float64) float64 {
		spanLo, spanHi := loRank+1, hiRank-1
		if spanLo > spanHi {
			spanLo, spanHi = loRank, hiRank
		} else {
			if includeLo {
				spanLo = loRank
			}
			if includeHi {
				spanHi = hiRank
			}
		}
		spanMin, spanMax := rankMinCross[spanLo], rankMaxCross[spanLo]
		for r := spanLo + 1; r <= spanHi; r++ {
			spanMin = min(spanMin, rankMinCross[r])
			spanMax = max(spanMax, rankMaxCross[r])
		}
		clearance := max(36.0, crossHalf+18.0)
		if side == "near" {
			pos := min(midCross, spanMin-clearance)
			for changed := true; changed; {
				changed = false
				for _, l := range nearLanes {
					if l.loMajor <= hiMajor+16 && loMajor-16 <= l.hiMajor {
						need := l.crossPos - l.crossHalf - crossHalf - 24
						if pos > need {
							pos = need
							changed = true
						}
					}
				}
			}
			nearLanes = append(nearLanes, boardOuterLane{loMajor, hiMajor, pos, crossHalf})
			return pos
		}
		pos := max(midCross, spanMax+clearance)
		for changed := true; changed; {
			changed = false
			for _, l := range farLanes {
				if l.loMajor <= hiMajor+16 && loMajor-16 <= l.hiMajor {
					need := l.crossPos + l.crossHalf + crossHalf + 24
					if pos < need {
						pos = need
						changed = true
					}
				}
			}
		}
		farLanes = append(farLanes, boardOuterLane{loMajor, hiMajor, pos, crossHalf})
		return pos
	}

	allocateOuterLane := func(loRank, hiRank int, loMajor, hiMajor, midCross, crossHalf float64) float64 {
		side := chooseOuterSide(loMajor, hiMajor, midCross)
		return allocateOuterLaneOn(side, loRank, hiRank, false, false, loMajor, hiMajor, midCross, crossHalf)
	}

	hasBlockingSibling := func(rank int, nodeID string, targetCross float64, towardEnd bool) bool {
		if len(rows[rank]) <= 1 {
			return false
		}
		mLo, mHi, cLo, cHi := boardAxisRange(bounds(nodes[nodeID]), horizontal)
		portMajor := mLo
		if towardEnd {
			portMajor = mHi
		}
		nodeCrossMid := (cLo + cHi) / 2
		loC, hiC := min(nodeCrossMid, targetCross), max(nodeCrossMid, targetCross)
		for _, sibID := range rows[rank] {
			if sibID == nodeID {
				continue
			}
			sMLo, sMHi, sCLo, sCHi := boardAxisRange(bounds(nodes[sibID]), horizontal)
			if sCLo < hiC+4 && sCHi > loC-4 {
				if towardEnd && sMHi > portMajor+1 {
					return true
				}
				if !towardEnd && sMLo < portMajor-1 {
					return true
				}
			}
		}
		return false
	}

	directCrossesSibling := func(fromID, toID, fromPort, toPort string, data args, rFrom, rTo int) bool {
		if len(rows[rFrom]) <= 1 && len(rows[rTo]) <= 1 {
			return false
		}
		first := bounds(nodes[fromID]).anchor(fromPort)
		last := bounds(nodes[toID]).anchor(toPort)
		run, _ := boardEdgeSample(first, last, fromPort, toPort, data, nil)
		for _, rank := range []int{rFrom, rTo} {
			for _, sibID := range rows[rank] {
				if sibID == fromID || sibID == toID {
					continue
				}
				box := bounds(nodes[sibID])
				for i, p := range run[1:] {
					if box.crosses(run[i], p) {
						return true
					}
				}
			}
		}
		return false
	}

	const stubMargin = 12.0
	addRankStubs := func(pts []args, addStart bool, exitMajor, fromCenter float64, addEnd bool, enterMajor, toCenter float64) []args {
		out := make([]args, 0, len(pts)+2)
		if addStart {
			out = append(out, makeBoardWaypoint(exitMajor, fromCenter, horizontal))
		}
		out = append(out, pts...)
		if addEnd {
			out = append(out, makeBoardWaypoint(enterMajor, toCenter, horizontal))
		}
		return out
	}
	wrapWithRankStubs := func(pts []args, exitMajor, fromCenter, enterMajor, toCenter float64) []args {
		return addRankStubs(pts, true, exitMajor, fromCenter, true, enterMajor, toCenter)
	}

	pairCount := map[[2]string]int{}
	for _, edge := range board.Edges {
		id := text(edge, "id")
		from, to := boardEndpoint(edge, "source"), boardEndpoint(edge, "target")
		if from == to || !included[from] || !included[to] {
			continue
		}
		rFrom, rTo := ranks[from], ranks[to]
		diff := rTo - rFrom
		seen := pairCount[[2]string{from, to}]
		pairCount[[2]string{from, to}] = seen + 1
		crossHalf := boardLabelCrossHalf(text(edge, "label"), horizontal)
		fromCenter := boardCrossCenter(bounds(nodes[from]), horizontal)
		toCenter := boardCrossCenter(bounds(nodes[to]), horizontal)
		midCross := (fromCenter + toCenter) / 2
		edgeData := objectField(edge, "data")

		switch {
		case diff == 1 && seen == 0:
			var pts []args
			if (hasBlockingSibling(rFrom, from, toCenter, true) || hasBlockingSibling(rTo, to, fromCenter, false)) &&
				directCrossesSibling(from, to, fwdFrom, fwdTo, edgeData, rFrom, rTo) {
				pts = wrapWithRankStubs(nil, offsets[rFrom]+thicknesses[rFrom]+stubMargin, fromCenter, offsets[rTo]-stubMargin, toCenter)
			}
			routes[id] = boardEdgeRoute{fromPort: fwdFrom, toPort: fwdTo, points: pts}
		case diff >= 2:
			p0Major, p1Major := gapMids[rFrom], gapMids[rTo-1]
			lane := allocateOuterLane(rFrom, rTo, p0Major, p1Major, midCross, crossHalf)
			pts := []args{
				makeBoardWaypoint(p0Major, lane, horizontal),
				makeBoardWaypoint(p1Major, lane, horizontal),
			}
			if hasBlockingSibling(rFrom, from, lane, true) || hasBlockingSibling(rTo, to, lane, false) {
				pts = wrapWithRankStubs(pts, offsets[rFrom]+thicknesses[rFrom]+stubMargin, fromCenter, offsets[rTo]-stubMargin, toCenter)
			}
			routes[id] = boardEdgeRoute{
				fromPort: fwdFrom,
				toPort:   fwdTo,
				points:   pts,
			}
		case diff <= -2:
			p0Major, p1Major := gapMids[rFrom-1], gapMids[rTo]
			side := chooseOuterSide(p1Major, p0Major, midCross)
			fromOuter := isOuterBoundary(rFrom, from, side)
			toOuter := isOuterBoundary(rTo, to, side)
			laneLo, laneHi := p1Major, p0Major
			if toOuter {
				laneLo = offsets[rTo] + thicknesses[rTo]/2
			}
			if fromOuter {
				laneHi = offsets[rFrom] + thicknesses[rFrom]/2
			}
			lane := allocateOuterLaneOn(side, rTo, rFrom, toOuter, fromOuter, laneLo, laneHi, midCross, crossHalf)
			fromPort, toPort := revFrom, revTo
			outerFrom, outerTo := boardOuterPorts(horizontal, side == "near")
			if fromOuter {
				fromPort = outerFrom
			}
			if toOuter {
				toPort = outerTo
			}
			pts := []args{
				makeBoardWaypoint(p0Major, lane, horizontal),
				makeBoardWaypoint(p1Major, lane, horizontal),
			}
			blockFrom := !fromOuter && hasBlockingSibling(rFrom, from, lane, false)
			blockTo := !toOuter && hasBlockingSibling(rTo, to, lane, true)
			if blockFrom || blockTo {
				pts = addRankStubs(pts, blockFrom, offsets[rFrom]-stubMargin, fromCenter, blockTo, offsets[rTo]+thicknesses[rTo]+stubMargin, toCenter)
			}
			routes[id] = boardEdgeRoute{
				fromPort: fromPort,
				toPort:   toPort,
				points:   pts,
			}
		case diff == -1:
			if unique[[2]string{to, from}] || seen > 0 {
				gapMajor := gapMids[rTo]
				side := chooseOuterSide(gapMajor, gapMajor, midCross)
				fromOuter := isOuterBoundary(rFrom, from, side)
				toOuter := isOuterBoundary(rTo, to, side)
				laneLo, laneHi := gapMajor, gapMajor
				if toOuter {
					laneLo = offsets[rTo] + thicknesses[rTo]/2
				}
				if fromOuter {
					laneHi = offsets[rFrom] + thicknesses[rFrom]/2
				}
				lane := allocateOuterLaneOn(side, rTo, rFrom, toOuter, fromOuter, laneLo, laneHi, midCross, crossHalf)
				fromPort, toPort := revFrom, revTo
				outerFrom, outerTo := boardOuterPorts(horizontal, side == "near")
				if fromOuter {
					fromPort = outerFrom
				}
				if toOuter {
					toPort = outerTo
				}
				var pts []args
				switch {
				case fromOuter && toOuter:
					pts = []args{
						makeBoardWaypoint(offsets[rFrom], lane, horizontal),
						makeBoardWaypoint(offsets[rTo]+thicknesses[rTo], lane, horizontal),
					}
				case fromOuter:
					pts = []args{
						makeBoardWaypoint(offsets[rFrom], lane, horizontal),
						makeBoardWaypoint(gapMajor, lane, horizontal),
					}
				case toOuter:
					pts = []args{
						makeBoardWaypoint(gapMajor, lane, horizontal),
						makeBoardWaypoint(offsets[rTo]+thicknesses[rTo], lane, horizontal),
					}
				default:
					pts = []args{makeBoardWaypoint(gapMajor, lane, horizontal)}
				}
				blockFrom := !fromOuter && hasBlockingSibling(rFrom, from, lane, false)
				blockTo := !toOuter && hasBlockingSibling(rTo, to, lane, true)
				if blockFrom || blockTo {
					if !fromOuter && !toOuter {
						pts = wrapWithRankStubs(pts, offsets[rFrom]-stubMargin, fromCenter, offsets[rTo]+thicknesses[rTo]+stubMargin, toCenter)
					} else {
						pts = addRankStubs(pts, blockFrom, offsets[rFrom]-stubMargin, fromCenter, blockTo, offsets[rTo]+thicknesses[rTo]+stubMargin, toCenter)
					}
				}
				routes[id] = boardEdgeRoute{
					fromPort: fromPort,
					toPort:   toPort,
					points:   pts,
				}
			} else {
				var pts []args
				if (hasBlockingSibling(rFrom, from, toCenter, false) || hasBlockingSibling(rTo, to, fromCenter, true)) &&
					directCrossesSibling(from, to, revFrom, revTo, edgeData, rFrom, rTo) {
					pts = wrapWithRankStubs(nil, offsets[rFrom]-stubMargin, fromCenter, offsets[rTo]+thicknesses[rTo]+stubMargin, toCenter)
				}
				routes[id] = boardEdgeRoute{fromPort: revFrom, toPort: revTo, points: pts}
			}
		case diff == 1 && seen > 0:
			gapMajor := gapMids[rFrom]
			lane := allocateOuterLane(rFrom, rTo, gapMajor, gapMajor, midCross, crossHalf)
			pts := []args{makeBoardWaypoint(gapMajor, lane, horizontal)}
			if hasBlockingSibling(rFrom, from, lane, true) || hasBlockingSibling(rTo, to, lane, false) {
				pts = wrapWithRankStubs(pts, offsets[rFrom]+thicknesses[rFrom]+stubMargin, fromCenter, offsets[rTo]-stubMargin, toCenter)
			}
			routes[id] = boardEdgeRoute{
				fromPort: fwdFrom,
				toPort:   fwdTo,
				points:   pts,
			}
		default:
			fromPort, toPort := boardPorts(bounds(nodes[from]), bounds(nodes[to]), direction)
			routes[id] = boardEdgeRoute{fromPort: fromPort, toPort: toPort}
		}
	}

	firstBox := bounds(nodes[movable[0]])
	minX, minY := firstBox.x, firstBox.y
	maxX, maxY := firstBox.x+firstBox.w, firstBox.y+firstBox.h
	for _, id := range movable[1:] {
		box := bounds(nodes[id])
		minX, minY = min(minX, box.x), min(minY, box.y)
		maxX, maxY = max(maxX, box.x+box.w), max(maxY, box.y+box.h)
	}
	for _, route := range routes {
		for _, pt := range route.points {
			px, py := asNumber(pt["x"]), asNumber(pt["y"])
			minX, minY = min(minX, px), min(minY, py)
			maxX, maxY = max(maxX, px), max(maxY, py)
		}
	}

	// Keep user media and drawings where they were. Put the graph below any
	// fixed content that would overlap it.
	shiftX, shiftY := -min(0.0, minX), -min(0.0, minY)
	if hasOrigin || len(fixed) > 0 {
		shiftX, shiftY = origin.x-min(0.0, minX), origin.y-min(0.0, minY)
		area := boardBox{x: minX + shiftX, y: minY + shiftY, w: maxX - minX, h: maxY - minY}
		if slices.ContainsFunc(fixed, area.overlaps) {
			targetY := area.y
			for _, box := range fixed {
				targetY = max(targetY, box.y+box.h+80)
			}
			shiftY = targetY - minY
		}
	}
	for _, id := range movable {
		node := nodes[id]
		node["x"], node["y"] = math.Round(asNumber(node["x"])+shiftX), math.Round(asNumber(node["y"])+shiftY)
	}
	for id, route := range routes {
		for _, pt := range route.points {
			pt["x"], pt["y"] = math.Round(asNumber(pt["x"])+shiftX), math.Round(asNumber(pt["y"])+shiftY)
		}
		routes[id] = route
	}
	return routes
}

type boardNeighbor struct {
	id     string
	rank   int
	weight float64
}

func minimizeBoardCrossings(rows [][]string, ranks map[string]int, unique map[[2]string]bool, movable []string) [][]string {
	if len(rows) <= 1 {
		return rows
	}
	origIdx := make(map[string]int, len(movable))
	for i, id := range movable {
		origIdx[id] = i
	}
	adjSuccs := map[string][]string{}
	adjPreds := map[string][]string{}
	incident := map[string][]boardNeighbor{}
	for pair := range unique {
		u, v := pair[0], pair[1]
		ru, rv := ranks[u], ranks[v]
		w := 0.35
		if rv-ru == 1 {
			adjSuccs[u] = append(adjSuccs[u], v)
			adjPreds[v] = append(adjPreds[v], u)
			w = 1.0
		} else if ru-rv == 1 {
			w = 0.5
		}
		incident[u] = append(incident[u], boardNeighbor{id: v, rank: rv, weight: w})
		incident[v] = append(incident[v], boardNeighbor{id: u, rank: ru, weight: w})
	}

	cloneRows := func(src [][]string) [][]string {
		dst := make([][]string, len(src))
		for i, layer := range src {
			dst[i] = slices.Clone(layer)
		}
		return dst
	}
	computeRel := func(cur [][]string) (map[string]int, map[string]float64) {
		idx := make(map[string]int, len(movable))
		rel := make(map[string]float64, len(movable))
		for _, layer := range cur {
			n := float64(len(layer))
			for i, id := range layer {
				idx[id] = i
				rel[id] = (float64(i) + 0.5) / n
			}
		}
		return idx, rel
	}
	pairCross := func(u, v []string, pos map[string]int) int {
		count := 0
		for _, a := range u {
			ia, okA := pos[a]
			if !okA {
				continue
			}
			for _, b := range v {
				if ib, okB := pos[b]; okB && ia > ib {
					count++
				}
			}
		}
		return count
	}
	evaluate := func(cur [][]string) (int, float64) {
		pos, rel := computeRel(cur)
		crossings := 0
		for r := 0; r < len(cur)-1; r++ {
			layer := cur[r]
			for i := 0; i < len(layer); i++ {
				for j := i + 1; j < len(layer); j++ {
					crossings += pairCross(adjSuccs[layer[i]], adjSuccs[layer[j]], pos)
				}
			}
		}
		disp := 0.0
		for pair := range unique {
			disp += math.Abs(rel[pair[0]] - rel[pair[1]])
		}
		return crossings, disp
	}
	transpose := func(cur [][]string) {
		pos, rel := computeRel(cur)
		for pass := 0; pass < 6; pass++ {
			improved := false
			for _, layer := range cur {
				n := float64(len(layer))
				for i := 0; i < len(layer)-1; i++ {
					u, v := layer[i], layer[i+1]
					beforeCross := pairCross(adjPreds[u], adjPreds[v], pos) + pairCross(adjSuccs[u], adjSuccs[v], pos)
					afterCross := pairCross(adjPreds[v], adjPreds[u], pos) + pairCross(adjSuccs[v], adjSuccs[u], pos)
					if afterCross > beforeCross {
						continue
					}
					swap := afterCross < beforeCross
					if !swap {
						ru, rv := rel[u], rel[v]
						beforeDisp, afterDisp := 0.0, 0.0
						for _, nb := range incident[u] {
							if nb.id == v {
								continue
							}
							beforeDisp += nb.weight * math.Abs(ru-rel[nb.id])
							afterDisp += nb.weight * math.Abs(rv-rel[nb.id])
						}
						for _, nb := range incident[v] {
							if nb.id == u {
								continue
							}
							beforeDisp += nb.weight * math.Abs(rv-rel[nb.id])
							afterDisp += nb.weight * math.Abs(ru-rel[nb.id])
						}
						if afterDisp < beforeDisp-1e-6 {
							swap = true
						}
					}
					if !swap {
						continue
					}
					layer[i], layer[i+1] = v, u
					pos[v], pos[u] = i, i+1
					rel[v], rel[u] = (float64(i)+0.5)/n, (float64(i+1)+0.5)/n
					improved = true
				}
			}
			if !improved {
				break
			}
		}
	}

	cur := cloneRows(rows)
	best := cloneRows(cur)
	bestCross, bestDisp := evaluate(cur)
	for sweep := 0; sweep < 6; sweep++ {
		_, rel := computeRel(cur)
		downward := sweep%2 == 0
		start, end, step := 1, len(cur), 1
		if !downward {
			start, end, step = len(cur)-2, -1, -1
		}
		for r := start; r != end; r += step {
			layer := cur[r]
			if len(layer) <= 1 {
				continue
			}
			scores := make(map[string]float64, len(layer))
			for _, id := range layer {
				sum, wsum := 0.0, 0.0
				for _, nb := range incident[id] {
					if downward && nb.rank < r || !downward && nb.rank > r {
						sum += rel[nb.id] * nb.weight
						wsum += nb.weight
					}
				}
				if wsum == 0 {
					for _, nb := range incident[id] {
						if nb.rank != r {
							sum += rel[nb.id] * nb.weight
							wsum += nb.weight
						}
					}
				}
				if wsum > 0 {
					scores[id] = sum / wsum
				} else {
					scores[id] = rel[id]
				}
			}
			slices.SortFunc(layer, func(a, b string) int {
				if math.Abs(scores[a]-scores[b]) > 1e-6 {
					if scores[a] < scores[b] {
						return -1
					}
					return 1
				}
				if origIdx[a] < origIdx[b] {
					return -1
				}
				if origIdx[a] > origIdx[b] {
					return 1
				}
				return 0
			})
			n := float64(len(layer))
			for i, id := range layer {
				rel[id] = (float64(i) + 0.5) / n
			}
		}
		transpose(cur)
		c, d := evaluate(cur)
		if c < bestCross || (c == bestCross && d < bestDisp-1e-6) {
			bestCross, bestDisp = c, d
			best = cloneRows(cur)
		}
	}
	return best
}

func boardAxes(box boardBox, horizontal bool) (major, cross float64) {
	if horizontal {
		return box.w, box.h
	}
	return box.h, box.w
}

func boardCrossCenter(box boardBox, horizontal bool) float64 {
	if horizontal {
		return box.y + box.h/2
	}
	return box.x + box.w/2
}

func makeBoardWaypoint(major, cross float64, horizontal bool) args {
	point := args{}
	writeBoardPosition(point, major, cross, horizontal)
	return point
}

func writeBoardPosition(node args, major, cross float64, horizontal bool) {
	node["x"], node["y"] = math.Round(cross), math.Round(major)
	if horizontal {
		node["x"], node["y"] = node["y"], node["x"]
	}
}
