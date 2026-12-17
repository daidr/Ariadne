package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/daidr/Ariadne/internal/jsonutil"
)

type whiteboard struct {
	Version int    `json:"version"`
	Nodes   []args `json:"nodes"`
	Edges   []args `json:"edges"`
}

func (turn *turn) createWhiteboard(ctx context.Context, input args) (string, error) {
	if input["items"] == nil && input["options"] == nil && input["groups"] == nil {
		return "", errors.New("give items, groups or options for the new whiteboard")
	}
	change, err := turn.whiteboardChange(ctx, input, "")
	if err != nil {
		return "", err
	}
	const empty = `{"version":1,"nodes":[],"edges":[]}`
	content, err := change(empty, empty)
	if err != nil {
		return "", err
	}
	return turn.createArtifact(ctx, "whiteboard", input, content)
}

func (turn *turn) updateWhiteboard(ctx context.Context, input args) (string, error) {
	artifact, err := turn.projectArtifact(ctx, text(input, "artifactId"))
	if err != nil {
		return "", err
	}
	if artifact.Kind != "whiteboard" {
		return "", errors.New("a whiteboard is required")
	}
	change, err := turn.whiteboardChange(ctx, input, artifact.Content)
	if err != nil {
		return "", err
	}
	return turn.editArtifact(ctx, "whiteboard", input, input["baseVersion"] != nil, change)
}

func isPrototypeHTMLPath(p string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(p)))
	return ext == ".html" || ext == ".htm"
}

func (turn *turn) whiteboardChange(ctx context.Context, input args, baseContent string) (func(base, current string) (string, error), error) {
	items, err := artifactObjects(input["items"])
	if err != nil {
		return nil, err
	}
	connectors, err := artifactObjects(input["connectors"])
	if err != nil {
		return nil, err
	}
	removeItems, err := stringsOf(input["removeItems"])
	if err != nil {
		return nil, err
	}
	removeEdges, err := stringsOf(input["removeConnectors"])
	if err != nil {
		return nil, err
	}
	direction, pick := text(input, "direction"), text(input, "pick")
	if direction != "" && direction != "down" && direction != "right" {
		return nil, errors.New("direction must be down or right")
	}
	if pick != "" && pick != "one" && pick != "many" {
		return nil, errors.New("pick must be one or many")
	}
	groups, err := boardGroups(input["groups"])
	if err != nil {
		return nil, err
	}
	options, err := turn.boardOptions(ctx, input["options"])
	if err != nil {
		return nil, err
	}
	existingNodes := map[string]args{}
	if baseContent != "" {
		var existing whiteboard
		if err := json.Unmarshal([]byte(baseContent), &existing); err == nil {
			existingNodes = boardItems(existing.Nodes)
		}
	}
	resolvedImages := map[string]boardPicture{}
	resolvedPrototypes := map[string]boardPrototype{}
	for _, item := range items {
		id := text(item, "id")
		kind := text(item, "kind")
		effectiveKind := kind
		if effectiveKind == "" {
			effectiveKind = boardKind(existingNodes[id])
		}
		hasHTML := text(item, "html") != ""
		hasFile := text(item, "file") != "" || text(item, "path") != ""
		if effectiveKind == "prototype" || hasHTML || (effectiveKind == "" && isPrototypeHTMLPath(text(item, "path"))) {
			if hasHTML || hasFile {
				proto, err := turn.resolvePrototype(ctx, item)
				if err != nil {
					return nil, fmt.Errorf("item %q: %w", id, err)
				}
				resolvedPrototypes[id] = proto
			}
			continue
		}
		if effectiveKind == "image" || hasFile {
			if hasFile {
				pic, err := turn.boardPicture(ctx, item)
				if err != nil {
					return nil, fmt.Errorf("item %q: %w", id, err)
				}
				resolvedImages[id] = pic
			}
		}
	}
	return func(base, current string) (string, error) {
		var board whiteboard
		if err := json.Unmarshal([]byte(base), &board); err != nil {
			return "", err
		}
		if err := board.change(items, connectors, removeItems, removeEdges, direction, input["relayout"] == true, resolvedImages, resolvedPrototypes); err != nil {
			return "", err
		}
		var live whiteboard
		if len(groups) > 0 && current != base {
			if err := json.Unmarshal([]byte(current), &live); err != nil {
				return "", err
			}
		}
		if err := board.placeGroupsAndOptions(groups, options, pick, live.Nodes); err != nil {
			return "", err
		}
		encoded, err := jsonutil.Encode(board)
		return string(encoded), err
	}, nil
}

var boardSizes = map[string][2]float64{
	"rect": {160, 90}, "ellipse": {160, 90}, "diamond": {160, 110}, "sticky": {160, 160}, "text": {200, 40}, "pending": {160, 90}, "image": {320, 240}, "prototype": {480, 336},
}

var (
	whiteboardPaletteColors = []string{"gray", "red", "orange", "yellow", "green", "blue", "purple", "pink"}
	whiteboardTones         = []string{"neutral", "primary", "success", "warning", "danger"}

	cssColorHex        = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	cssColorLegacyRGB  = regexp.MustCompile(`(?i)^rgba?\(\s*[\d.+%-]+\s*,\s*[\d.+%-]+\s*,\s*[\d.+%-]+(?:\s*,\s*[\d.+%-]+)?\s*\)$`)
	cssColorModernRGB  = regexp.MustCompile(`(?i)^rgba?\(\s*(?:[\d.+%-]+|none)\s+(?:[\d.+%-]+|none)\s+(?:[\d.+%-]+|none)(?:\s*/\s*(?:[\d.+%-]+|none))?\s*\)$`)
	cssColorWide       = regexp.MustCompile(`(?i)^(?:inherit|initial|unset|revert|revert-layer)$`)
	cssColorSafeChars  = regexp.MustCompile(`^[a-zA-Z0-9#(),.%/+\-\s]+$`)
	cssColorUnsafeFunc = regexp.MustCompile(`(?i)\b(?:url|expression)\s*\(`)
	cssColorFunc       = regexp.MustCompile(`(?i)^(?:hsla?|hwb|lab|lch|oklab|oklch|color|color-mix|light-dark)\((.*)\)$`)
	cssColorVarFunc    = regexp.MustCompile(`(?i)^var\(\s*--[a-zA-Z0-9_-]+(?:\s*,.*)?\)$`)
	cssColorNamed      = regexp.MustCompile(`^[a-zA-Z]+$`)
)

func hasBalancedParens(value string) bool {
	depth := 0
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth < 0 {
				return false
			}
			if depth == 0 && i != len(value)-1 {
				return false
			}
		}
	}
	return depth == 0
}

func isSafeCSSColor(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || strings.EqualFold(trimmed, "none") || cssColorWide.MatchString(trimmed) {
		return false
	}
	if !cssColorSafeChars.MatchString(trimmed) || cssColorUnsafeFunc.MatchString(trimmed) || !hasBalancedParens(trimmed) {
		return false
	}
	if strings.HasPrefix(trimmed, "#") {
		return cssColorHex.MatchString(trimmed)
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "rgb(") || strings.HasPrefix(lower, "rgba(") {
		return cssColorLegacyRGB.MatchString(trimmed) || cssColorModernRGB.MatchString(trimmed)
	}
	if cssColorVarFunc.MatchString(trimmed) || cssColorFunc.MatchString(trimmed) {
		return true
	}
	return cssColorNamed.MatchString(trimmed)
}

func normalizeBoardColor(raw string, allowNone bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	lower := strings.ToLower(trimmed)
	if lower == "none" || lower == "transparent" {
		if allowNone {
			return "none", nil
		}
		return "", fmt.Errorf("color %q is not allowed here (use \"\" to reset to default)", raw)
	}
	if slices.Contains(whiteboardPaletteColors, lower) || slices.Contains(whiteboardTones, lower) {
		return lower, nil
	}
	if isSafeCSSColor(trimmed) {
		return trimmed, nil
	}
	return "", fmt.Errorf("invalid color %q", raw)
}

func optionalBoardColor(input args, key string, allowNone bool) (string, bool, error) {
	raw, exists := input[key]
	if !exists || raw == nil {
		return "", false, nil
	}
	str, ok := raw.(string)
	if !ok {
		return "", false, fmt.Errorf("%s must be a string", key)
	}
	value, err := normalizeBoardColor(str, allowNone)
	if err != nil {
		return "", false, fmt.Errorf("%s: %w", key, err)
	}
	return value, true, nil
}

func optionalBoardTone(input args) (string, bool, error) {
	raw, exists := input["tone"]
	if !exists || raw == nil {
		return "", false, nil
	}
	str, ok := raw.(string)
	if !ok {
		return "", false, errors.New("tone must be a string")
	}
	trimmed := strings.TrimSpace(str)
	if trimmed == "" {
		return "", true, nil
	}
	lower := strings.ToLower(trimmed)
	if !slices.Contains(whiteboardTones, lower) {
		return "", false, fmt.Errorf("unknown item tone %q", str)
	}
	return lower, true, nil
}

func boardItems(values []args) map[string]args {
	result := make(map[string]args, len(values))
	for _, value := range values {
		result[text(value, "id")] = value
	}
	return result
}

func objectField(value args, key string) args {
	object, _ := value[key].(args)
	if object == nil {
		object = args{}
	}
	return object
}

func boardKind(node args) string {
	kind := text(node, "type")
	if kind == "shape" {
		kind = text(objectField(node, "data"), "shape")
		if kind == "" {
			kind = "rect"
		}
	}
	return kind
}

func applyBoardItem(node, input args, resolvedImages map[string]boardPicture, resolvedPrototypes map[string]boardPrototype) error {
	before, kind := boardKind(node), text(input, "kind")
	if kind == "" {
		kind = before
		if kind == "" {
			if text(input, "html") != "" || isPrototypeHTMLPath(text(input, "path")) {
				kind = "prototype"
			} else if text(input, "file") != "" || text(input, "path") != "" {
				kind = "image"
			} else {
				kind = "rect"
			}
		}
	}
	size, supported := boardSizes[kind]
	if _, editable := boardSizes[before]; before != "" && !editable {
		if before == "ink" {
			invalidKind := false
			if rawKind, hasKind := input["kind"]; hasKind && rawKind != nil {
				ks, ok := rawKind.(string)
				invalidKind = !ok || (ks != "" && ks != "ink" && ks != "drawing")
			}
			if invalidKind || input["text"] != nil || input["fill"] != nil || input["stroke"] != nil || input["textColor"] != nil {
				return errors.New("a user-drawn item can be moved, recolored or removed")
			}
		} else if input["kind"] != nil || input["text"] != nil || input["tone"] != nil || input["fill"] != nil || input["stroke"] != nil || input["textColor"] != nil || input["color"] != nil {
			return errors.New("a user-drawn item can be moved or removed")
		}
	} else if !supported {
		return fmt.Errorf("unknown item kind %q", kind)
	}
	for _, key := range []string{"x", "y", "width", "height"} {
		if value, ok := input[key].(float64); ok && (key == "x" || key == "y" || value > 0) {
			node[key] = value
		}
	}
	if !supported {
		if before == "ink" {
			color, hasColor, err := optionalBoardColor(input, "color", false)
			if err != nil {
				return err
			}
			tone, hasTone, err := optionalBoardTone(input)
			if err != nil {
				return err
			}
			if hasColor || hasTone {
				data := objectField(node, "data")
				if hasTone {
					if tone == "" {
						delete(data, "tone")
					} else {
						data["tone"] = tone
						if !hasColor {
							delete(data, "color")
						}
					}
				}
				if hasColor {
					if color == "" {
						delete(data, "color")
					} else {
						data["color"] = color
					}
					if !hasTone || tone == "" || color != "" {
						delete(data, "tone")
					}
				}
				node["data"] = data
			}
		}
		return nil
	}
	data := objectField(node, "data")
	node["data"], node["type"] = data, kind
	if kind == "prototype" {
		id := text(node, "id")
		if proto, hasProto := resolvedPrototypes[id]; hasProto {
			data = prototypeNodeData(proto, node)
			node["data"] = data
			_, hasW := input["width"].(float64)
			_, hasH := input["height"].(float64)
			if !hasW && !hasH {
				w, h := prototypeCardSize(proto.viewportWidth, proto.viewportHeight, 0)
				node["width"], node["height"] = w, h
			} else if hasW && !hasH {
				_, h := prototypeCardSize(proto.viewportWidth, proto.viewportHeight, asNumber(node["width"]))
				node["height"] = h
			}
		} else if text(data, "html") == "" && text(data, "src") == "" {
			return errors.New("prototype item requires html, file, or path")
		} else {
			if title, ok := input["title"].(string); ok {
				data["title"] = title
			}
			if note, ok := input["note"].(string); ok {
				if note == "" {
					delete(data, "note")
				} else {
					data["note"] = note
				}
			}
			if input["tweaks"] != nil {
				tweaks, err := normalizePrototypeTweaks(input["tweaks"])
				if err != nil {
					return fmt.Errorf("tweaks: %w", err)
				}
				data["tweaks"] = tweaks
			}
		}
		if text(data, "title") == "" {
			if label, ok := input["text"].(string); ok && label != "" {
				data["title"] = label
			}
		}
		if asNumber(node["width"]) <= 0 {
			node["width"] = size[0]
		}
		if asNumber(node["height"]) <= 0 {
			node["height"] = size[1]
		}
		return nil
	}
	if kind == "image" {
		delete(data, "shape")
		delete(data, "tone")
		delete(data, "fill")
		delete(data, "stroke")
		delete(data, "textColor")
		delete(data, "color")
		id := text(node, "id")
		if pic, hasPic := resolvedImages[id]; hasPic {
			data["src"] = pic.src
			if pic.alt != "" {
				data["alt"] = pic.alt
			}
			_, hasW := input["width"].(float64)
			_, hasH := input["height"].(float64)
			if pic.width > 0 && pic.height > 0 {
				switch {
				case !hasW && !hasH:
					const maxSide = 320.0
					scale := min(1.0, maxSide/float64(max(pic.width, pic.height)))
					node["width"] = max(80.0, math.Round(float64(pic.width)*scale))
					node["height"] = max(60.0, math.Round(float64(pic.height)*scale))
				case hasW && !hasH:
					w := asNumber(node["width"])
					node["height"] = max(40.0, math.Round(w*float64(pic.height)/float64(pic.width)))
				case !hasW && hasH:
					h := asNumber(node["height"])
					node["width"] = max(40.0, math.Round(h*float64(pic.width)/float64(pic.height)))
				}
			}
		} else if text(data, "src") == "" {
			return errors.New("image item requires file or path")
		}
		if alt, ok := input["alt"].(string); ok {
			if alt == "" {
				delete(data, "alt")
			} else {
				data["alt"] = alt
			}
		} else if altText, ok := input["text"].(string); ok && altText != "" && text(data, "alt") == "" {
			data["alt"] = altText
		}
		if asNumber(node["width"]) <= 0 {
			node["width"] = size[0]
		}
		if asNumber(node["height"]) <= 0 {
			node["height"] = size[1]
		}
		return nil
	}
	if kind == "rect" || kind == "ellipse" || kind == "diamond" {
		node["type"], data["shape"] = "shape", kind
	} else {
		delete(data, "shape")
	}
	if label, ok := input["text"].(string); ok {
		data["text"] = label
	}
	tone, hasTone, err := optionalBoardTone(input)
	if err != nil {
		return err
	}
	fill, hasFill, err := optionalBoardColor(input, "fill", true)
	if err != nil {
		return err
	}
	stroke, hasStroke, err := optionalBoardColor(input, "stroke", true)
	if err != nil {
		return err
	}
	textColor, hasTextColor, err := optionalBoardColor(input, "textColor", false)
	if err != nil {
		return err
	}
	color, hasColor, err := optionalBoardColor(input, "color", false)
	if err != nil {
		return err
	}
	switch kind {
	case "rect", "ellipse", "diamond":
		oldTone := text(data, "tone")
		if hasTone {
			if tone == "" {
				delete(data, "tone")
			} else {
				data["tone"] = tone
			}
		} else if (hasFill || hasStroke) && oldTone != "" {
			if oldTone != "neutral" {
				if hasFill && !hasStroke && text(data, "stroke") == "" {
					data["stroke"] = oldTone
				}
				if hasStroke && !hasFill && text(data, "fill") == "" {
					data["fill"] = oldTone
				}
			}
			delete(data, "tone")
		}
		if hasFill {
			if fill == "" {
				delete(data, "fill")
			} else {
				data["fill"] = fill
			}
		}
		if hasStroke {
			if stroke == "" {
				delete(data, "stroke")
			} else {
				data["stroke"] = stroke
			}
		}
		if !hasTextColor && hasColor && before == "text" {
			textColor, hasTextColor = color, true
		}
		if hasTextColor {
			if textColor == "" {
				delete(data, "textColor")
			} else {
				data["textColor"] = textColor
			}
		} else if before == "text" && text(data, "textColor") == "" && text(data, "color") != "" {
			data["textColor"] = text(data, "color")
		}
		delete(data, "color")
	case "sticky":
		if hasTone {
			if tone == "" {
				delete(data, "tone")
			} else {
				data["tone"] = tone
			}
		} else if hasFill {
			delete(data, "tone")
		}
		if hasFill {
			if fill == "" {
				delete(data, "fill")
			} else {
				data["fill"] = fill
			}
		}
		if !hasTextColor && hasColor && before == "text" {
			textColor, hasTextColor = color, true
		}
		if hasTextColor {
			if textColor == "" {
				delete(data, "textColor")
			} else {
				data["textColor"] = textColor
			}
		} else if before == "text" && text(data, "textColor") == "" && text(data, "color") != "" {
			data["textColor"] = text(data, "color")
		}
		delete(data, "stroke")
		delete(data, "color")
	case "text":
		if !hasColor && hasTextColor {
			color, hasColor = textColor, true
		}
		if hasColor {
			if color == "" {
				delete(data, "color")
			} else {
				data["color"] = color
			}
		} else if before != "" && before != "text" && text(data, "color") == "" && text(data, "textColor") != "" {
			data["color"] = text(data, "textColor")
		}
		delete(data, "tone")
		delete(data, "fill")
		delete(data, "stroke")
		delete(data, "textColor")
	default:
		delete(data, "tone")
		delete(data, "fill")
		delete(data, "stroke")
		delete(data, "textColor")
		delete(data, "color")
	}
	width := asNumber(node["width"])
	_, widthSpecified := input["width"].(float64)
	if width <= 0 {
		width = size[0]
	}
	if kind == "text" {
		w, _ := boardTextSize(kind, text(data, "text"), width, max(asNumber(node["height"]), size[1]), widthSpecified)
		node["width"] = w
		if _, heightSpecified := input["height"].(float64); !heightSpecified {
			delete(node, "height")
		}
		return nil
	}
	node["width"], node["height"] = boardTextSize(kind, text(data, "text"), width, max(asNumber(node["height"]), size[1]), widthSpecified)
	return nil
}

func boardEndpoint(edge args, end string) string {
	return text(objectField(edge, end), "node")
}

func (board *whiteboard) change(items, connectors []args, removeItems, removeEdges []string, direction string, relayout bool, resolvedImages map[string]boardPicture, resolvedPrototypes map[string]boardPrototype) error {
	if direction == "" {
		direction = inferBoardDirection(board.Edges)
	}
	removed := map[string]bool{}
	for _, id := range removeItems {
		removed[id] = true
	}
	// Removing a frame also removes its descendants.
	for changed := true; changed; {
		changed = false
		for _, node := range board.Nodes {
			id := text(node, "id")
			if removed[text(node, "parent")] && !removed[id] {
				removed[id], changed = true, true
			}
		}
	}
	board.Nodes = slices.DeleteFunc(board.Nodes, func(node args) bool { return removed[text(node, "id")] })
	nodes := boardItems(board.Nodes)
	seen, moved := map[string]bool{}, map[string]bool{}
	resized := map[string]bool{}
	wrapWidth := map[string]float64{}
	for _, item := range items {
		id := text(item, "id")
		if id == "" || seen[id] {
			return errors.New("each item needs a unique id")
		}
		seen[id] = true
		node := nodes[id]
		isNew := node == nil
		var hadPos bool
		var beforeBox boardBox
		if isNew {
			node = args{"id": id}
			nodes[id] = node
			board.Nodes = append(board.Nodes, node)
		} else {
			hadPos = node["x"] != nil && node["y"] != nil
			beforeBox = bounds(node)
		}
		if err := applyBoardItem(node, item, resolvedImages, resolvedPrototypes); err != nil {
			return fmt.Errorf("item %q: %w", id, err)
		}
		afterBox := bounds(node)
		if isNew || !hadPos || afterBox.x != beforeBox.x || afterBox.y != beforeBox.y {
			moved[id] = true
		} else if afterBox.w != beforeBox.w || afterBox.h != beforeBox.h {
			resized[id] = true
			if !relayout && item["width"] == nil && node["type"] == "shape" && afterBox.w > beforeBox.w && afterBox.h == beforeBox.h {
				_, h := boardTextSize(boardKind(node), text(objectField(node, "data"), "text"), beforeBox.w, 0, true)
				if h <= beforeBox.h {
					wrapWidth[id] = beforeBox.w
				}
			}
		}
	}
	board.Edges = slices.DeleteFunc(board.Edges, func(edge args) bool {
		return slices.Contains(removeEdges, text(edge, "id")) || nodes[boardEndpoint(edge, "source")] == nil || nodes[boardEndpoint(edge, "target")] == nil
	})
	edges, reroute := boardItems(board.Edges), map[string]bool{}
	for _, input := range connectors {
		id, from, to := text(input, "id"), text(input, "from"), text(input, "to")
		edge := edges[id]
		if id == "" {
			for _, candidate := range board.Edges {
				if boardEndpoint(candidate, "source") == from && boardEndpoint(candidate, "target") == to {
					id, edge = text(candidate, "id"), candidate
					break
				}
			}
		}
		if from == "" {
			from = boardEndpoint(edge, "source")
		}
		if to == "" {
			to = boardEndpoint(edge, "target")
		}
		if nodes[from] == nil || nodes[to] == nil {
			return fmt.Errorf("connector requires existing items at both ends (%q, %q)", from, to)
		}
		isNewEdge := edge == nil
		prevFrom, prevTo := "", ""
		if isNewEdge {
			if id == "" {
				id = availableBoardID(edges, from+"-"+to)
			}
			edge = args{"id": id, "data": args{"route": "curve"}}
			board.Edges = append(board.Edges, edge)
			edges[id] = edge
		} else {
			prevFrom, prevTo = boardEndpoint(edge, "source"), boardEndpoint(edge, "target")
		}
		if isNewEdge || prevFrom != from || prevTo != to {
			edge["source"], edge["target"] = args{"node": from}, args{"node": to}
			reroute[id] = true
		} else {
			src, dst := objectField(edge, "source"), objectField(edge, "target")
			src["node"], dst["node"] = from, to
			edge["source"], edge["target"] = src, dst
			if text(src, "port") == "" || text(dst, "port") == "" {
				reroute[id] = true
			}
		}
		if label, ok := input["label"].(string); ok {
			if label == "" {
				delete(edge, "label")
			} else {
				edge["label"] = label
			}
		}
		data := objectField(edge, "data")
		for key, allowed := range map[string][]string{"route": {"straight", "elbow", "curve"}, "dash": {"solid", "dashed", "dotted", "dash-dot"}, "arrow": {"none", "end", "both"}} {
			if value := text(input, key); value != "" {
				if !slices.Contains(allowed, value) {
					return fmt.Errorf("connector %q has invalid %s", id, key)
				}
				data[key] = value
			}
		}
		color, hasColor, err := optionalBoardColor(input, "color", false)
		if err != nil {
			return fmt.Errorf("connector %q: %w", id, err)
		}
		if hasColor {
			if color == "" {
				delete(data, "color")
			} else {
				data["color"] = color
			}
			delete(data, "tone")
		}
		edge["data"] = data
	}
	// Avoid consuming an existing horizontal connector's label space when
	// the new text already fits wrapped in its old box. Explicit sizes win.
	if len(wrapWidth) > 0 {
		for _, edge := range board.Edges {
			from, to := boardEndpoint(edge, "source"), boardEndpoint(edge, "target")
			if wrapWidth[from] == 0 || edge["points"] != nil || text(objectField(edge, "source"), "port") != "right" || text(objectField(edge, "target"), "port") != "left-in" {
				continue
			}
			gap := asNumber(nodes[to]["x"]) - asNumber(nodes[from]["x"]) - asNumber(nodes[from]["width"])
			if gap < boardLabelWidth(text(edge, "label"))+12 {
				nodes[from]["width"] = wrapWidth[from]
				delete(resized, from)
			}
		}
	}
	routes, resolvedDirection, relaid, err := board.layout(nodes, direction, relayout)
	if err != nil {
		return err
	}
	for _, edge := range board.Edges {
		id := text(edge, "id")
		from, to := boardEndpoint(edge, "source"), boardEndpoint(edge, "target")
		if !relaid {
			if moved[from] || moved[to] {
				reroute[id] = true
			}
			continue
		}
		route, ok := routes[id]
		if !ok {
			route.fromPort, route.toPort = boardPorts(bounds(nodes[from]), bounds(nodes[to]), resolvedDirection)
		}
		setBoardRoute(edge, route)
	}
	if !relaid && (len(reroute) > 0 || len(resized) > 0) {
		board.routePlacedEdges(nodes, reroute, resized, resolvedDirection)
	}
	return nil
}

func availableBoardID(index map[string]args, preferred string) string {
	if index[preferred] == nil {
		return preferred
	}
	for i := 2; ; i++ {
		id := fmt.Sprintf("%s-%d", preferred, i)
		if index[id] == nil {
			return id
		}
	}
}

type boardBox struct{ x, y, w, h float64 }

func bounds(node args) boardBox {
	w, h := asNumber(node["width"]), asNumber(node["height"])
	if w <= 0 {
		w = 160
	}
	if h <= 0 {
		if boardKind(node) == "text" {
			h = boardTextNodeHeight(text(objectField(node, "data"), "text"), w)
		} else {
			h = 90
		}
	}
	return boardBox{asNumber(node["x"]), asNumber(node["y"]), w, h}
}

func (a boardBox) touches(b boardBox) bool {
	return a.x < b.x+b.w+20 && b.x < a.x+a.w+20 && a.y < b.y+b.h+20 && b.y < a.y+a.h+20
}

func boardPorts(a, b boardBox, direction string) (string, string) {
	dx, dy := b.x+b.w/2-a.x-a.w/2, b.y+b.h/2-a.y-a.h/2
	switch direction {
	case "down":
		if b.y >= a.y+a.h {
			return "bottom", "top-in"
		}
		if a.y >= b.y+b.h {
			return "top", "bottom-in"
		}
	case "right":
		if b.x >= a.x+a.w {
			return "right", "left-in"
		}
		if a.x >= b.x+b.w {
			return "left", "right-in"
		}
	}
	switch {
	case math.Abs(dx) >= math.Abs(dy) && dx >= 0:
		return "right", "left-in"
	case math.Abs(dx) >= math.Abs(dy):
		return "left", "right-in"
	case dy >= 0:
		return "bottom", "top-in"
	default:
		return "top", "bottom-in"
	}
}

func inferBoardDirection(edges []args) string {
	oppRight, oppDown := 0, 0
	fallbackRight, fallbackDown := 0, 0
	for _, edge := range edges {
		src := text(objectField(edge, "source"), "port")
		dst := strings.TrimSuffix(text(objectField(edge, "target"), "port"), "-in")
		switch {
		case (src == "right" && dst == "left") || (src == "left" && dst == "right"):
			oppRight++
		case (src == "bottom" && dst == "top") || (src == "top" && dst == "bottom"):
			oppDown++
		case src != "" && src == dst:
			// With only bypasses, the lane runs along the flow, while the
			// ports face out of it. Opposite-port links still take priority.
			if pts := boardEdgePoints(edge); len(pts) >= 2 {
				if boardStepVertical(pts[0], pts[len(pts)-1], boardSideVertical(src)) {
					fallbackDown++
				} else {
					fallbackRight++
				}
				continue
			}
		}
		side := src
		if side == "" {
			side = dst
		}
		switch side {
		case "right", "left":
			fallbackRight++
		case "bottom", "top":
			fallbackDown++
		}
	}
	if oppRight > 0 || oppDown > 0 {
		if oppRight > oppDown {
			return "right"
		}
		return "down"
	}
	if fallbackRight > fallbackDown {
		return "right"
	}
	if fallbackDown > 0 {
		return "down"
	}
	return ""
}

func (board *whiteboard) layout(nodes map[string]args, direction string, relayout bool) (map[string]boardEdgeRoute, string, bool, error) {
	if direction == "" {
		direction = inferBoardDirection(board.Edges)
	}
	var boxes []boardBox
	var pending []string
	placed := map[string]bool{}
	bottom := 0.0
	for _, node := range board.Nodes {
		id := text(node, "id")
		_, editable := boardSizes[boardKind(node)]
		if node["x"] == nil || node["y"] == nil || relayout && editable && node["parent"] == nil {
			pending = append(pending, id)
		} else if node["parent"] == nil {
			at := bounds(node)
			boxes = append(boxes, at)
			bottom = max(bottom, at.y+at.h+64)
			placed[id] = true
		}
	}
	if len(pending) > 0 && (relayout || len(pending) == len(board.Nodes)) {
		layoutDir := direction
		if layoutDir == "" {
			layoutDir = "down"
		}
		return board.layOutRanks(pending, nodes, boxes, layoutDir), layoutDir, true, nil
	}
	if len(pending) > 0 && direction == "" {
		direction = "down"
	}
	incoming := map[string][]args{}
	for _, edge := range board.Edges {
		to := boardEndpoint(edge, "target")
		incoming[to] = append(incoming[to], edge)
	}
	for len(pending) > 0 {
		best := 0
		var predecessor args
		for index, id := range pending {
			for _, edge := range incoming[id] {
				if placed[boardEndpoint(edge, "source")] {
					best, predecessor = index, edge
					break
				}
			}
			if predecessor != nil {
				break
			}
		}
		id := pending[best]
		pending = slices.Delete(pending, best, best+1)
		at := bounds(nodes[id])
		at.x, at.y = 0, bottom
		if predecessor != nil {
			from := bounds(nodes[boardEndpoint(predecessor, "source")])
			gap := boardRankGap(text(predecessor, "label"), direction)
			at.x, at.y = from.x, from.y+from.h+gap
			if direction == "right" {
				at.x, at.y = from.x+from.w+gap, from.y
			}
		}
		for attempt := 0; ; attempt++ {
			if attempt > len(boxes) {
				return nil, direction, false, errors.New("could not find space to place a board item")
			}
			hit := false
			for _, box := range boxes {
				if at.touches(box) {
					hit = true
					if direction == "down" {
						at.x = box.x + box.w + 40
					} else {
						at.y = box.y + box.h + 40
					}
				}
			}
			if !hit {
				break
			}
		}
		nodes[id]["x"], nodes[id]["y"] = at.x, at.y
		boxes = append(boxes, at)
		placed[id] = true
	}
	return nil, direction, false, nil
}
