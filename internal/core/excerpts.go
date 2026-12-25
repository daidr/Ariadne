package core

import (
	"bytes"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/daidr/Ariadne/internal/domainerr"
	"github.com/daidr/Ariadne/internal/textutil"
	"github.com/daidr/Ariadne/sdk"
	cjkfriendly "github.com/tats-u/goldmark-cjk-friendly/v2"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"golang.org/x/net/html"
)

// Offset is a hint in the browser's rendered text, never an index into Markdown.
type ExcerptInput struct {
	WebURL      string                    `json:"webUrl,omitempty"`
	MessageID   string                    `json:"messageId"`
	CiteID      string                    `json:"citeId"`
	Text        string                    `json:"text"`
	Note        string                    `json:"note"`
	Offset      int32                     `json:"offset"`
	EditedAt    int64                     `json:"editedAt"`
	LinkLabels  map[string]string         `json:"linkLabels,omitempty"`
	LinkMatches map[string]*sdk.LinkMatch `json:"-"` // server-resolved, never supplied by a client
}

// Match tracked-pull-requests.ts: fragments, query strings and trailing slashes
// don't change the tracked PR, and GitHub paths are case insensitive.
func excerptPRKey(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host == "" {
		return ""
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	if strings.EqualFold(u.Hostname(), "github.com") {
		path = strings.ToLower(path)
	}
	return strings.TrimSuffix(strings.ToLower(u.Host), ":443") + path
}

// Tracked PRs display their project-local reference even without a link provider.
func excerptPRLabels(w *projectionWriter, projectID string) map[string]string {
	tracked := make(map[string]string)
	for _, pr := range w.all(`SELECT json_extract(pull_request,'$.url') AS url,
	 json_extract(pull_request,'$.number') AS number, json_extract(pull_request,'$.reference') AS reference
	 FROM threads WHERE project_id = ? AND pull_request IS NOT NULL`, projectID) {
		if key := excerptPRKey(pr.text("url")); key != "" {
			ref := pr.text("reference")
			if ref == "" {
				ref = "#" + strconv.FormatInt(pr.integer("number"), 10)
			}
			tracked[key] = ref
		}
	}
	return tracked
}

func messageExcerpts(w *projectionWriter, projectID, conversationID string, thread bool, inputs []ExcerptInput) ([]object, error) {
	if len(inputs) > 10 {
		return nil, domainerr.New("error.tooManyExcerpts", map[string]any{"max": 10})
	}
	var result []object
	var tracked map[string]string
	for _, input := range inputs {
		text, note := textutil.Trim(input.Text), textutil.Trim(input.Note)
		if text == "" || input.Offset < 0 || input.EditedAt < 0 || utf16Length(text) > 16000 || utf16Length(note) > 4000 {
			return nil, badInput("excerpts")
		}
		if input.WebURL != "" {
			// A web selection is user-supplied context. It cannot claim a message's
			// identity, author or revision, or bypass the source checks below.
			u, err := url.Parse(input.WebURL)
			if !thread || input.MessageID != "" || input.CiteID != "" || input.Offset != 0 ||
				input.EditedAt != 0 || len(input.LinkLabels) != 0 || len(input.WebURL) > 8192 ||
				err != nil || u.Hostname() == "" || u.User != nil ||
				(u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "chrome") {
				return nil, badInput("excerpts")
			}
			result = append(result, object{"conversationId": conversationID, "author": "web",
				"webUrl": input.WebURL, "text": text, "note": note})
			continue
		}
		row := w.one(`SELECT author, kind, cites, content, original_content, edited_at FROM messages
		 WHERE id = ? AND conversation_id = ? AND project_id = ?`, input.MessageID, conversationID, projectID)
		if w.err != nil {
			return nil, w.err
		}
		if row == nil {
			return nil, badInput("excerpts")
		}
		author, source := row.text("author"), row.text("content")
		if row.text("kind") == "relay" {
			// One relay may render as several user bubbles. Verify the selected one
			// against that relay's immutable copy, not an arbitrary other chat.
			if input.EditedAt != 0 {
				return nil, badInput("excerpts")
			}
			cites, _ := w.parsed(row, "cites", nil).([]any)
			found := false
			for _, raw := range cites {
				cite := asObject(raw)
				if cite.str("conversationId") == conversationID {
					continue
				}
				if input.CiteID == "" {
					return nil, badInput("excerpts") // the coordinator's text is hidden
				}
				if cite.str("messageId") == input.CiteID {
					found = true
					author, source = "user", cite.str("content")
					break
				}
			}
			if input.CiteID != "" && !found {
				return nil, badInput("excerpts")
			}
		} else if input.CiteID != "" {
			return nil, badInput("excerpts")
		} else if input.EditedAt != row.integer("edited_at") {
			// An edit while the user was composing must not rewrite the selection.
			if input.EditedAt == 0 {
				source = row.text("original_content")
			} else {
				source = w.one(`SELECT json_extract(data, '$.content') AS content FROM events
				 WHERE project_id = ? AND type = 'message.edited' AND at = ? AND json_extract(data, '$.messageId') = ?
				 ORDER BY seq DESC LIMIT 1`, projectID, input.EditedAt, input.MessageID).text("content")
			}
		}
		if w.err != nil {
			return nil, w.err
		}
		for address, label := range input.LinkLabels {
			if label == "" || author == "user" {
				return nil, badInput("excerpts")
			}
			if match := input.LinkMatches[address]; match != nil && (label == match.Label || label == match.Reference) {
				continue
			}
			if tracked == nil {
				tracked = excerptPRLabels(w, projectID)
				if w.err != nil {
					return nil, w.err
				}
			}
			if tracked[excerptPRKey(address)] != label {
				return nil, domainerr.New("error.invalidExcerpt", nil)
			}
		}
		if !containsExcerpt(source, text, author != "user", input.LinkLabels) {
			return nil, domainerr.New("error.invalidExcerpt", nil)
		}
		result = append(result, object{"conversationId": conversationID, "messageId": input.MessageID, "citeId": input.CiteID,
			"author": author, "text": text, "note": note, "editedAt": input.EditedAt, "offset": input.Offset})
	}
	return result, nil
}

var excerptMarkdown = goldmark.New(goldmark.WithExtensions(
	extension.Table, extension.TaskList, cjkfriendly.CJKFriendlyEmphasisAndStrikethrough,
))

// Match DouMarkdown's isCjk, including full-width punctuation.
func excerptCJK(r rune) bool {
	return (0x1100 <= r && r <= 0x11ff) || (0x2e80 <= r && r <= 0x2fdf) ||
		(0x3000 <= r && r <= 0x9fff) || (0xa960 <= r && r <= 0xa97f) ||
		(0xac00 <= r && r <= 0xd7ff) || (0xf900 <= r && r <= 0xfaff) ||
		(0xfe30 <= r && r <= 0xfe4f) || (0xff00 <= r && r <= 0xffef) ||
		(0x20000 <= r && r <= 0x2ffff)
}

// Drop a soft break only between two CJK characters in the same text token.
// Goldmark's EastAsianLineBreaks also drops the space before <strong>, <code>, etc.
func excerptSoftBreaks(text string) string {
	var out strings.Builder
	start := 0
	for i, r := range text {
		if r != '\n' {
			continue
		}
		before, _ := utf8.DecodeLastRuneInString(text[:i])
		after, _ := utf8.DecodeRuneInString(text[i+1:])
		if excerptCJK(before) && excerptCJK(after) {
			out.WriteString(text[start:i])
			start = i + 1
		}
	}
	if start == 0 {
		return text
	}
	out.WriteString(text[start:])
	return out.String()
}

// DouMarkdown recognises bare URLs next to CJK text. Match whole addresses,
// never a client-supplied prefix (e.g. /pull/47 inside /pull/472).
var excerptURL = regexp.MustCompile(`(?i)https://[^\s<\x{3000}-\x{30ff}\x{3400}-\x{9fff}\x{ac00}-\x{d7ff}\x{f900}-\x{faff}\x{fe30}-\x{fe4f}\x{ff00}-\x{ffef}]+`)

func containsExcerpt(source, selection string, markdown bool, labels map[string]string) bool {
	// Browsers insert line breaks between paragraphs and tabs between table cells.
	compact := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	if strings.Contains(source, selection) {
		return true
	}
	needle := compact(selection)
	if needle == "" {
		return false
	}
	if strings.Contains(compact(source), needle) {
		return true
	}
	if !markdown {
		return false
	}
	// Only parse when the selection crosses markup (emphasis, links, etc.).
	var rendered bytes.Buffer
	if err := excerptMarkdown.Convert([]byte(textutil.ChatMarkdown(source)), &rendered); err != nil {
		return false
	}
	z := html.NewTokenizer(&rendered)
	var plain strings.Builder
	inCode := false
	for {
		switch z.Next() {
		case html.TextToken:
			text := string(z.Text())
			if inCode {
				plain.WriteString(text)
				continue
			}
			if strings.Contains(text, "\n") {
				text = excerptSoftBreaks(text)
			}
			if len(labels) != 0 {
				text = excerptURL.ReplaceAllStringFunc(text, func(raw string) string {
					address := strings.TrimRight(raw, `?!.,:*_~'")`)
					if label := labels[address]; label != "" {
						return label + raw[len(address):]
					}
					return raw
				})
			}
			plain.WriteString(text)
		case html.StartTagToken, html.SelfClosingTagToken:
			switch name, _ := z.TagName(); string(name) {
			case "br":
				plain.WriteByte(' ')
			case "code":
				inCode = true
			}
		case html.EndTagToken:
			if name, _ := z.TagName(); string(name) == "code" {
				inCode = false
			}
		case html.ErrorToken:
			return strings.Contains(compact(plain.String()), needle)
		}
	}
}
