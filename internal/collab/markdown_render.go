package collab

import (
	"encoding/json"
	"html"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

func documentNumber(value any) float64 {
	var n float64
	switch value := normalizeJSON(value).(type) {
	case float64:
		n = value
	case string:
		n, _ = strconv.ParseFloat(value, 64)
	}
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return 0
	}
	return n
}

var documentScheme = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
var documentColor = regexp.MustCompile(`^(gray|grey|brown|orange|yellow|green|blue|purple|pink|red|default)$`)
var escapedMarkdown = regexp.MustCompile(`[\\\x60*_\[\]<>~|]|&(?:#?\w+;)`)
var initialMarkdown = regexp.MustCompile(`^(\s*)(#{1,6}(?:\s|$)|(?:[-+]|[-=]+)(?:\s|$)|\d+[.)](?:\s|$))`)

func stripURLSpace(href string) string {
	return strings.Map(func(r rune) rune {
		if r <= ' ' {
			return -1
		}
		return r
	}, href)
}

func safeDocumentHref(href string) bool {
	stripped := stripURLSpace(href)
	scheme := strings.ToLower(documentScheme.FindString(stripped))
	return stripped != "" && (scheme == "" || scheme == "http:" || scheme == "https:" || scheme == "mailto:" || scheme == "tel:")
}

// Match DouEditor's isSafeImageSrc. The agent additionally checks project ownership.
func safeDocumentImage(src string) bool {
	value := stripURLSpace(src)
	switch strings.ToLower(documentScheme.FindString(value)) {
	case "", "http:", "https:", "blob:":
		return value != ""
	case "data:":
		const prefix = "data:image/"
		return len(value) >= len(prefix) && strings.EqualFold(value[:len(prefix)], prefix)
	}
	return false
}

func validDocumentColor(color string) bool { return documentColor.MatchString(color) }

func escapeDocumentText(words string) string {
	words = escapedMarkdown.ReplaceAllStringFunc(words, func(match string) string { return "\\" + match })
	lines := strings.Split(words, "\n")
	for i, line := range lines {
		parts := initialMarkdown.FindStringSubmatchIndex(line)
		if len(parts) == 0 {
			continue
		}
		at := parts[4]
		for at < len(line) && line[at] >= '0' && line[at] <= '9' {
			at++
		}
		lines[i] = line[:at] + "\\" + line[at:]
	}
	return strings.Join(lines, "\n")
}

func longRun(words string, mark byte) int {
	longest, current := 0, 0
	for i := 0; i < len(words); i++ {
		if words[i] != mark {
			current = 0
			continue
		}
		current++
		longest = max(longest, current)
	}
	return longest
}

func codeSpan(words string) string {
	fence := strings.Repeat("`", longRun(words, '`')+1)
	if strings.HasPrefix(words, "`") || strings.HasSuffix(words, "`") ||
		strings.HasPrefix(words, " ") && strings.HasSuffix(words, " ") && strings.TrimSpace(words) != "" {
		return fence + " " + words + " " + fence
	}
	return fence + words + fence
}

type inlineFormat struct{ name, value string }

func inlineFormats(run documentInline, asHTML bool) []inlineFormat {
	result := []inlineFormat{}
	if href, _ := toObject(run.marks["link"])["href"].(string); safeDocumentHref(href) {
		result = append(result, inlineFormat{"link", href})
	}
	for _, name := range []string{"textColor", "highlight"} {
		color, _ := toObject(run.marks[name])["value"].(string)
		if validDocumentColor(color) {
			result = append(result, inlineFormat{name, color})
		}
	}
	for _, name := range []string{"bold", "italic", "underline", "strike", "code"} {
		if run.marks[name] == true && (name != "code" || asHTML) {
			result = append(result, inlineFormat{name, ""})
		}
	}
	return result
}

func inlineTags(key inlineFormat, asHTML, delimiterOK bool) (string, string) {
	switch key.name {
	case "link":
		if asHTML {
			return `<a href="` + html.EscapeString(key.value) + `">`, "</a>"
		}
		href := key.value
		if strings.ContainsAny(href, " ()<>\t\n") {
			href = "<" + strings.NewReplacer("<", "%3C", ">", "%3E").Replace(href) + ">"
		}
		return "[", "](" + href + ")"
	case "textColor":
		return `<span data-color="` + key.value + `">`, "</span>"
	case "highlight":
		return `<mark data-color="` + key.value + `">`, "</mark>"
	}
	tag, delimiter := "code", "`"
	switch key.name {
	case "bold":
		tag, delimiter = "strong", "**"
	case "italic":
		tag, delimiter = "em", "*"
	case "strike":
		tag, delimiter = "s", "~~"
	case "underline":
		tag, delimiter = "u", ""
	}
	if !asHTML && delimiterOK && delimiter != "" {
		return delimiter, delimiter
	}
	return "<" + tag + ">", "</" + tag + ">"
}

// isCJKRune matches core CJK characters and CJK punctuation recognized by both
// goldmark-cjk-friendly and DouMarkdown so serialized emphasis delimiters
// round-trip cleanly across the editor and Markdown previews.
func isCJKRune(r rune) bool {
	if r < 0x1100 {
		return false
	}
	return (0x1100 <= r && r <= 0x11ff) ||
		(0x2e80 <= r && r <= 0x2e99) ||
		(0x2e9b <= r && r <= 0x2ef3) ||
		(0x2f00 <= r && r <= 0x2fd5) ||
		(0x2ff0 <= r && r <= 0x303e && r != 0x3000) ||
		(0x3041 <= r && r <= 0x3096) ||
		(0x3099 <= r && r <= 0x30ff) ||
		(0x3105 <= r && r <= 0x312f) ||
		(0x3131 <= r && r <= 0x318e) ||
		(0x3190 <= r && r <= 0x31e5) ||
		(0x31ef <= r && r <= 0x321e) ||
		(0x3220 <= r && r <= 0x3247) ||
		(0x3250 <= r && r <= 0x9fff) ||
		(0xac00 <= r && r <= 0xd7a3) ||
		(0xf900 <= r && r <= 0xfaff) ||
		(0xfe30 <= r && r <= 0xfe4f) ||
		(0xff01 <= r && r <= 0xffbe) ||
		(0xffe0 <= r && r <= 0xffe6) ||
		(0x20000 <= r && r <= 0x2ffff)
}

func flanks(inner, outer rune) bool {
	if inner == 0 || unicode.IsSpace(inner) {
		return false
	}
	if (!unicode.IsPunct(inner) && !unicode.IsSymbol(inner)) || isCJKRune(inner) {
		return true
	}
	return outer == 0 || unicode.IsSpace(outer) || unicode.IsPunct(outer) || unicode.IsSymbol(outer) || isCJKRune(outer)
}

func renderInlines(parts []documentInline, asHTML bool) string {
	type entry struct {
		key   inlineFormat
		close string
	}
	stack := []entry{}
	var out strings.Builder
	previous := rune(0)
	for i, part := range parts {
		keys := inlineFormats(part, asHTML)
		current := 0
		for current < len(stack) && slices.Contains(keys, stack[current].key) {
			current++
		}
		for len(stack) > current {
			out.WriteString(stack[len(stack)-1].close)
			stack = stack[:len(stack)-1]
		}
		if part.br {
			if asHTML {
				out.WriteString("<br>")
			} else {
				out.WriteString("\\\n")
			}
			previous = '\n'
			continue
		}
		words := part.text
		if len(keys) > current {
			trimmed := strings.TrimLeftFunc(words, unicode.IsSpace)
			out.WriteString(words[:len(words)-len(trimmed)])
			if len(trimmed) < len(words) {
				previous = ' '
			}
			words = trimmed
		}
		for _, key := range keys {
			if slices.ContainsFunc(stack, func(opened entry) bool { return opened.key == key }) {
				continue
			}
			before, after := rune(0), rune(0)
			if words != "" {
				before, _ = utf8.DecodeRuneInString(words)
			}
			tail := words
			for j := i + 1; j < len(parts); j++ {
				if !slices.Contains(inlineFormats(parts[j], asHTML), key) {
					if parts[j].br {
						after = '\n'
					} else if parts[j].text != "" {
						after, _ = utf8.DecodeRuneInString(parts[j].text)
					}
					break
				}
				if strings.TrimSpace(parts[j].text) != "" {
					tail = parts[j].text
				}
			}
			end, _ := utf8.DecodeLastRuneInString(strings.TrimSpace(tail))
			open, close := inlineTags(key, asHTML, flanks(before, previous) && flanks(end, after))
			out.WriteString(open)
			stack = append(stack, entry{key: key, close: close})
		}
		trail := ""
		var next []inlineFormat
		if i+1 < len(parts) {
			next = inlineFormats(parts[i+1], asHTML)
		}
		closeAt := len(stack)
		for at, opened := range stack {
			if !slices.Contains(next, opened.key) {
				closeAt = at
				break
			}
		}
		if !asHTML && closeAt < len(stack) {
			trimmed := strings.TrimRightFunc(words, unicode.IsSpace)
			trail, words = words[len(trimmed):], trimmed
		}
		switch {
		case asHTML:
			out.WriteString(html.EscapeString(words))
		case words != "" && part.marks["code"] == true:
			out.WriteString(codeSpan(words))
		case strings.HasSuffix(words, "!") && len(next) > 0 && next[0].name == "link" && !slices.Contains(keys, next[0]):
			// A literal bang before a new Markdown link must not turn it into an image.
			out.WriteString(escapeDocumentText(strings.TrimSuffix(words, "!")))
			out.WriteString(`\!`)
		default:
			out.WriteString(escapeDocumentText(words))
		}
		if trail != "" {
			for len(stack) > closeAt {
				out.WriteString(stack[len(stack)-1].close)
				stack = stack[:len(stack)-1]
			}
			out.WriteString(trail)
		}
		if part.text != "" {
			previous, _ = utf8.DecodeLastRuneInString(part.text)
		}
	}
	for i := len(stack) - 1; i >= 0; i-- {
		out.WriteString(stack[i].close)
	}
	return out.String()
}

func renderDocument(blocks []documentBlock) string {
	text := renderDocumentBlocks(blocks)
	if text != "" {
		return text + "\n"
	}
	return text
}

func renderDocumentBlocks(blocks []documentBlock) string {
	var output strings.Builder
	previous, lastWritten := "", ""
	index := 0
	for _, block := range blocks {
		if block.kind == previous {
			index++
		} else {
			index = 1
		}
		previous = block.kind
		next := renderDocumentBlock(block, index)
		if next == "" {
			continue
		}
		if output.Len() != 0 {
			group := listGroup(block.kind)
			if group != "" && group == listGroup(lastWritten) {
				output.WriteByte('\n')
			} else {
				output.WriteString("\n\n")
			}
		}
		output.WriteString(next)
		lastWritten = block.kind
	}
	return output.String()
}

func listGroup(kind string) string {
	switch kind {
	case "bulletItem":
		return "ul"
	case "checkItem":
		return "task-list"
	case "numberedItem":
		return "ol"
	default:
		return ""
	}
}

func combineMarkdown(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + "\n\n" + b
}

func indentDocument(value, first, rest string) string {
	lines := strings.Split(value, "\n")
	for i := range lines {
		prefix := rest
		if i == 0 {
			prefix = first
		}
		if i != 0 && lines[i] == "" {
			prefix = strings.TrimRight(prefix, " ")
		}
		lines[i] = prefix + lines[i]
	}
	return strings.Join(lines, "\n")
}

func renderDocumentBlock(block documentBlock, index int) string {
	inline := renderInlines(block.inline, false)
	children := renderDocumentBlocks(block.children)
	switch block.kind {
	case "heading":
		level := min(3, max(1, int(documentNumber(block.props["level"]))))
		return combineMarkdown(strings.TrimRight(strings.Repeat("#", level)+" "+inline, " "), children)
	case "quote":
		return indentDocument(combineMarkdown(inline, children), "> ", "> ")
	case "callout":
		label := "NOTE"
		switch block.props["tone"] {
		case "tip":
			label = "TIP"
		case "warning":
			label = "WARNING"
		case "danger":
			label = "CAUTION"
		}
		head := "[!" + label + "]"
		if inline != "" {
			head += "\n" + inline
		}
		return indentDocument(combineMarkdown(head, children), "> ", "> ")
	case "numberedItem", "bulletItem", "checkItem":
		prefix := "- "
		switch block.kind {
		case "numberedItem":
			prefix = strconv.Itoa(index) + ". "
		case "checkItem":
			prefix = "- [ ] "
			if block.props["checked"] == true {
				prefix = "- [x] "
			}
		}
		body := inline
		if children != "" {
			body += "\n" + children
		}
		return indentDocument(body, prefix, strings.Repeat(" ", len(prefix)))
	case "divider":
		return combineMarkdown("---", children)
	case "image":
		return combineMarkdown(renderDocumentImage(block.props), children)
	case "codeBlock":
		var text strings.Builder
		for _, segment := range block.inline {
			if segment.br {
				text.WriteByte('\n')
			} else {
				text.WriteString(segment.text)
			}
		}
		lang, _ := block.props["language"].(string)
		if value := strings.Fields(lang); len(value) > 0 && !strings.ContainsRune(value[0], '`') {
			lang = value[0]
		} else {
			lang = ""
		}
		fence := strings.Repeat("`", max(3, longRun(text.String(), '`')+1))
		return combineMarkdown(fence+lang+"\n"+text.String()+"\n"+fence, children)
	case "whiteboard":
		data, _ := json.Marshal(struct {
			Height int `json:"height"`
			Board  any `json:"board"`
		}{boardHeight(block.props["height"]), block.props["board"]})
		return combineMarkdown("```dou-whiteboard\n"+string(data)+"\n```", children)
	case "pending":
		return combineMarkdown("<pending>"+renderInlines(block.inline, true)+"</pending>", children)
	case "ask":
		return combineMarkdown(renderAskBlock(block.props), children)
	case "ref":
		return combineMarkdown(renderRefBlock(block.props), children)
	case "toggle":
		summary := "<details>\n<summary>" + renderInlines(block.inline, true) + "</summary>\n\n"
		if children != "" {
			summary += children + "\n\n"
		}
		return summary + "</details>"
	case "table":
		return combineMarkdown(writeMarkdownTable(block.table), children)
	case "columns", "column":
		return children
	default:
		return combineMarkdown(inline, children)
	}
}

func renderDocumentImage(props contentObject) string {
	src, _ := props["src"].(string)
	if !safeDocumentImage(src) {
		return ""
	}
	alt, _ := props["alt"].(string)
	caption, _ := props["caption"].(string)
	width := documentNumber(props["width"])
	// Markdown has no width. Use DouEditor's HTML form for resized images
	// and values that cannot be represented literally in a Markdown link.
	if width <= 0 && !strings.ContainsAny(src, " \t\r\n()<>\\&\"") && !strings.ContainsAny(alt+caption, "\r\n&\\\"<>[]*_`~") {
		title := ""
		if caption != "" {
			title = ` "` + caption + `"`
		}
		return "![" + alt + "](" + src + title + ")"
	}
	style := ""
	if width > 0 {
		style = ` style="width: ` + strconv.FormatFloat(min(100, max(20, width)), 'f', -1, 64) + `%"`
	}
	escape := func(value string) string {
		return strings.NewReplacer("\r", "&#13;", "\n", "&#10;").Replace(html.EscapeString(value))
	}
	return `<figure` + style + `><img src="` + escape(src) + `" alt="` + escape(alt) + `" title="` + escape(caption) + `"></figure>`
}
