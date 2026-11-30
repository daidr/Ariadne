// Package requestvars expands safe built-in {{var}} placeholders in HTTP
// model provider headers and extra JSON request bodies.
package requestvars

import (
	"regexp"
	"strings"
)

// Context carries the safe runtime metadata exposed to request templates.
// Empty fields indicate the corresponding context is absent (for example,
// during provider health checks or model catalog listing).
type Context struct {
	SessionID      string
	ConversationID string
	ProjectID      string
	TurnID         string
	Role           string
	Model          string
}

var placeholderPattern = regexp.MustCompile(`\{\{([a-z][a-z0-9_]*)\}\}`)

// ResearchSessionID builds an isolated, gateway-safe session identifier for a
// sub-research tool loop so its steps share prompt cache without thrashing the
// parent conversation cache.
func ResearchSessionID(conversationID, callID string) string {
	if conversationID == "" {
		return ""
	}
	return conversationID + "-research-" + sanitizeIDSegment(callID, "call")
}

// SummarySessionID builds an isolated session identifier for cold or fallback
// history compaction requests that do not reuse the primary conversation's
// warm prompt prefix cache.
func SummarySessionID(conversationID, turnID string) string {
	if conversationID == "" {
		return ""
	}
	if turnID == "" {
		return conversationID + "-summary"
	}
	return conversationID + "-summary-" + sanitizeIDSegment(turnID, "turn")
}

// SearchSessionID builds an isolated session identifier for model-backed web
// search calls made inside a turn.
func SearchSessionID(conversationID, turnID string) string {
	if conversationID == "" {
		return ""
	}
	if turnID == "" {
		return conversationID + "-search"
	}
	return conversationID + "-search-" + sanitizeIDSegment(turnID, "turn")
}

func sanitizeIDSegment(raw, fallback string) string {
	var b strings.Builder
	lastDash := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
			b.WriteByte(c)
			lastDash = c == '-'
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
		if b.Len() >= 64 {
			break
		}
	}
	clean := strings.Trim(b.String(), "-")
	if clean == "" {
		return fallback
	}
	return clean
}

func lookup(name string, ctx Context) (string, bool) {
	switch name {
	case "session_id":
		return ctx.SessionID, true
	case "conversation_id":
		return ctx.ConversationID, true
	case "project_id":
		return ctx.ProjectID, true
	case "turn_id":
		return ctx.TurnID, true
	case "role":
		return ctx.Role, true
	case "model":
		return ctx.Model, true
	default:
		return "", false
	}
}

// expandString replaces recognized {{var}} placeholders.
// Unknown placeholders are left verbatim. If any recognized placeholder maps
// to an empty value in ctx, omit is returned as true so callers can drop the
// header or JSON field instead of sending empty or broken prefixes.
func expandString(input string, ctx Context) (expanded string, usedKnown bool, omit bool) {
	matches := placeholderPattern.FindAllStringSubmatchIndex(input, -1)
	if len(matches) == 0 {
		return input, false, false
	}
	var b strings.Builder
	b.Grow(len(input))
	cursor := 0
	for _, m := range matches {
		b.WriteString(input[cursor:m[0]])
		name := input[m[2]:m[3]]
		value, known := lookup(name, ctx)
		if !known {
			b.WriteString(input[m[0]:m[1]])
		} else {
			usedKnown = true
			if value == "" {
				return "", true, true
			}
			b.WriteString(value)
		}
		cursor = m[1]
	}
	b.WriteString(input[cursor:])
	return b.String(), usedKnown, false
}

// sanitizeHeaderValue strips CR, LF, and other ASCII control characters (except
// horizontal tab) to prevent header injection.
func sanitizeHeaderValue(value string) string {
	return strings.Map(func(r rune) rune {
		if (r < 0x20 && r != '\t') || r == 0x7f {
			return -1
		}
		return r
	}, value)
}

// ExpandHeaders expands built-in placeholders in header values without
// modifying the input map. Headers whose referenced built-in variables are
// absent in ctx are omitted.
func ExpandHeaders(headers map[string]string, ctx Context) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(headers))
	for key, raw := range headers {
		expanded, usedKnown, omit := expandString(raw, ctx)
		if omit {
			continue
		}
		clean := sanitizeHeaderValue(expanded)
		if usedKnown && strings.TrimSpace(clean) == "" {
			continue
		}
		out[key] = clean
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ExpandHeadersMap extracts string header values from a generic map (such as
// ResolvedModel.Request["headers"]) and expands built-in placeholders.
func ExpandHeadersMap(raw any, ctx Context) map[string]string {
	switch m := raw.(type) {
	case map[string]string:
		return ExpandHeaders(m, ctx)
	case map[string]any:
		if len(m) == 0 {
			return nil
		}
		headers := make(map[string]string, len(m))
		for key, item := range m {
			if value, ok := item.(string); ok {
				headers[key] = value
			}
		}
		return ExpandHeaders(headers, ctx)
	default:
		return nil
	}
}

// ExpandExtraBody recursively clones extra and expands built-in placeholders
// in all string values (including nested objects and arrays). Fields whose
// referenced built-in variables are absent in ctx are omitted, and non-empty
// parent objects or arrays that become empty as a result are omitted too.
func ExpandExtraBody(extra map[string]any, ctx Context) map[string]any {
	if len(extra) == 0 {
		return nil
	}
	out := make(map[string]any, len(extra))
	for key, raw := range extra {
		if expanded, keep := expandValue(raw, ctx); keep {
			out[key] = expanded
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func expandValue(raw any, ctx Context) (any, bool) {
	switch value := raw.(type) {
	case string:
		expanded, _, omit := expandString(value, ctx)
		if omit {
			return nil, false
		}
		return expanded, true
	case map[string]any:
		if len(value) == 0 {
			return map[string]any{}, true
		}
		out := make(map[string]any, len(value))
		for key, item := range value {
			if expanded, keep := expandValue(item, ctx); keep {
				out[key] = expanded
			}
		}
		if len(out) == 0 {
			return nil, false
		}
		return out, true
	case []any:
		if len(value) == 0 {
			return []any{}, true
		}
		out := make([]any, 0, len(value))
		for _, item := range value {
			if expanded, keep := expandValue(item, ctx); keep {
				out = append(out, expanded)
			}
		}
		if len(out) == 0 {
			return nil, false
		}
		return out, true
	default:
		return raw, true
	}
}
