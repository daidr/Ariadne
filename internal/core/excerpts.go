package core

import (
	"bytes"
	"strings"

	"github.com/daidr/Ariadne/internal/domainerr"
	"github.com/daidr/Ariadne/internal/textutil"
	cjkfriendly "github.com/tats-u/goldmark-cjk-friendly/v2"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"golang.org/x/net/html"
)

// Offset is a hint in the browser's rendered text, never an index into Markdown.
type ExcerptInput struct {
	MessageID string `json:"messageId"`
	CiteID    string `json:"citeId"`
	Text      string `json:"text"`
	Note      string `json:"note"`
	Offset    int32  `json:"offset"`
	EditedAt  int64  `json:"editedAt"`
}

func messageExcerpts(w *projectionWriter, projectID, conversationID string, inputs []ExcerptInput) ([]object, error) {
	if len(inputs) > 10 {
		return nil, domainerr.New("error.tooManyExcerpts", map[string]any{"max": 10})
	}
	var result []object
	for _, input := range inputs {
		text, note := textutil.Trim(input.Text), textutil.Trim(input.Note)
		if text == "" || input.Offset < 0 || input.EditedAt < 0 || utf16Length(text) > 16000 || utf16Length(note) > 4000 {
			return nil, badInput("excerpts")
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
		if !containsExcerpt(source, text, author != "user") {
			return nil, domainerr.New("error.invalidExcerpt", nil)
		}
		result = append(result, object{"conversationId": conversationID, "messageId": input.MessageID, "citeId": input.CiteID,
			"author": author, "text": text, "note": note, "editedAt": input.EditedAt, "offset": input.Offset})
	}
	return result, nil
}

var excerptMarkdown = goldmark.New(goldmark.WithExtensions(extension.Table, extension.TaskList, cjkfriendly.CJKFriendlyEmphasisAndStrikethrough))

func containsExcerpt(source, selection string, markdown bool) bool {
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
	for {
		switch z.Next() {
		case html.TextToken:
			plain.Write(z.Text())
		case html.StartTagToken, html.SelfClosingTagToken:
			if name, _ := z.TagName(); string(name) == "br" {
				plain.WriteByte(' ')
			}
		case html.ErrorToken:
			return strings.Contains(compact(plain.String()), needle)
		}
	}
}
