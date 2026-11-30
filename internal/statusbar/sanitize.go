package statusbar

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/daidr/Ariadne/sdk"
)

const (
	maxItemTextRunes     = 48
	maxItemTooltipRunes  = 200
	maxDetailTitleRunes  = 80
	maxDetailRows        = 12
	maxDetailLabelRunes  = 40
	maxDetailValueRunes  = 120
	maxActionValueRunes  = 512
	maxActionURLRunes    = 2048
	maxActionLabelRunes  = 40
	maxPluginRenderItems = 4
)

var allowedTones = map[string]bool{
	"neutral": true,
	"primary": true,
	"success": true,
	"warning": true,
	"danger":  true,
}

var allowedIcons = map[string]bool{
	"bolt":       true,
	"gauge":      true,
	"layers":     true,
	"coins":      true,
	"git-branch": true,
	"sparkles":   true,
	"activity":   true,
	"clock":      true,
	"plug":       true,
	"alert":      true,
	"check":      true,
	"globe":      true,
	"terminal":   true,
	"flame":      true,
	"shield":     true,
	"database":   true,
	"cpu":        true,
	"hash":       true,
	"refresh":    true,
}

func cleanSingleLine(raw string, maxRunes int) string {
	if raw == "" || maxRunes <= 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(raw), maxRunes*4))
	lastSpace := true
	for _, r := range raw {
		if r == '\r' || r == '\n' || r == '\t' {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		if unicode.IsSpace(r) {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		b.WriteRune(r)
		lastSpace = false
	}
	cleaned := strings.TrimSpace(b.String())
	if cleaned == "" {
		return ""
	}
	runes := []rune(cleaned)
	if len(runes) <= maxRunes {
		return cleaned
	}
	if maxRunes <= 1 {
		return string(runes[:maxRunes])
	}
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}

func sanitizeTone(raw string) string {
	if allowedTones[raw] {
		return raw
	}
	return "neutral"
}

func sanitizeAlign(raw, fallback string) string {
	switch raw {
	case "left", "right":
		return raw
	}
	if fallback == "right" {
		return "right"
	}
	return "left"
}

func sanitizeIcon(raw string) string {
	if allowedIcons[raw] {
		return raw
	}
	return ""
}

func sanitizeDetail(raw *sdk.StatusBarDetail) *DetailView {
	if raw == nil {
		return nil
	}
	title := cleanSingleLine(raw.Title, maxDetailTitleRunes)
	rows := make([]DetailRowView, 0, min(len(raw.Rows), maxDetailRows))
	for _, row := range raw.Rows {
		if len(rows) >= maxDetailRows {
			break
		}
		label := cleanSingleLine(row.Label, maxDetailLabelRunes)
		value := cleanSingleLine(row.Value, maxDetailValueRunes)
		if label == "" && value == "" {
			continue
		}
		item := DetailRowView{Label: label, Value: value}
		if row.Tone != "" && allowedTones[row.Tone] {
			item.Tone = row.Tone
		}
		rows = append(rows, item)
	}
	if title == "" && len(rows) == 0 {
		return nil
	}
	return &DetailView{Title: title, Rows: rows}
}

func sanitizeAction(raw *sdk.StatusBarAction) *ActionView {
	if raw == nil {
		return nil
	}
	label := cleanSingleLine(raw.Label, maxActionLabelRunes)
	switch raw.Kind {
	case "copy":
		value := cleanSingleLine(raw.Value, maxActionValueRunes)
		if value == "" {
			return nil
		}
		return &ActionView{Kind: "copy", Value: value, Label: label}
	case "refresh", "open_settings", "open_changes":
		return &ActionView{Kind: raw.Kind, Label: label}
	case "open_pr":
		rawURL := strings.TrimSpace(raw.Value)
		if rawURL == "" || len(rawURL) > maxActionURLRunes || strings.ContainsAny(rawURL, "\r\n\x00") {
			return nil
		}
		parsed, err := url.Parse(rawURL)
		if err != nil || parsed.Host == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return nil
		}
		return &ActionView{Kind: "open_pr", Value: rawURL, Label: label}
	default:
		return nil
	}
}

func sanitizePluginItemID(providerID, rawID string, index int, seen map[string]bool) string {
	base := cleanSingleLine(rawID, 64)
	if base == "" {
		base = strconv.Itoa(index)
	}
	candidate := providerID + ":" + base
	if !seen[candidate] {
		seen[candidate] = true
		return candidate
	}
	for suffix := 2; ; suffix++ {
		next := candidate + ":" + strconv.Itoa(suffix)
		if !seen[next] {
			seen[next] = true
			return next
		}
	}
}

// SanitizePluginItems validates, normalizes, and bounds items returned by an external provider.
func SanitizePluginItems(providerKind, defaultAlign string, raw []sdk.StatusBarItem) []ItemView {
	if len(raw) == 0 {
		return nil
	}
	providerID := "plugin:" + providerKind
	limit := min(len(raw), maxPluginRenderItems)
	out := make([]ItemView, 0, limit)
	seen := make(map[string]bool, limit)
	for index := 0; index < limit; index++ {
		item := raw[index]
		text := cleanSingleLine(item.Text, maxItemTextRunes)
		if text == "" {
			continue
		}
		out = append(out, ItemView{
			ID:         sanitizePluginItemID(providerID, item.ID, index, seen),
			ProviderID: providerID,
			Text:       text,
			Tone:       sanitizeTone(item.Tone),
			Dot:        item.Dot,
			Icon:       sanitizeIcon(item.Icon),
			Align:      sanitizeAlign(item.Align, defaultAlign),
			Tooltip:    cleanSingleLine(item.Tooltip, maxItemTooltipRunes),
			Detail:     sanitizeDetail(item.Detail),
			Action:     sanitizeAction(item.Action),
			Streaming:  item.Streaming,
		})
	}
	return out
}
