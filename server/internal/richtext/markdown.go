package richtext

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"still/internal/api"
)

// The Markdown dialect is the usual one plus a few forms for content that
// Markdown has no word for. They are stable: tools and saved drafts use them.
//
//	{{mention:UUID}} {{issue:UUID}} {{image:UUID}} {{file:UUID}}   inline references
//	{{children:UUID}}      on its own line: live list of an issue's children
//	<u>text</u>            underline (<b>, <i> and <s> also work)
//	<br>                   line break; alone on a line, an empty paragraph
//	&#32;                  a space that Markdown would trim
//	<!-- -->               on its own line: keeps two adjacent lists apart
//	```still-json          one block stored exactly as Still saves it
const jsonFence = "still-json"

type node = map[string]any

// ToMarkdown never drops content. It reads its own output back, and stores any
// block that Markdown cannot reproduce as an exact still-json block. Defaults
// that the editor adds itself (such as link targets) and bold, italic or strike
// on the whitespace at the edge of a phrase are not considered content.
func ToMarkdown(body api.RichText) (string, error) {
	doc, err := canonical(body)
	if err != nil {
		return "", err
	}
	blocks := contentOf(doc)
	if body["type"] != "doc" || len(blocks) == 0 {
		return "", errBody
	}
	if len(blocks) == 1 && blocks[0]["type"] == "paragraph" && blocks[0]["content"] == nil {
		return "", nil
	}
	exact := make([]string, len(blocks))
	readable := make([]string, len(blocks))
	for i, b := range blocks {
		exact[i] = exactBlock(b)
		readable[i] = renderBlock(b)
		if !reproduces(readable[i], b) {
			readable[i] = exact[i]
		}
	}
	for _, parts := range [][]string{readable, exact} {
		if out := joinBlocks(blocks, parts); reproduces(out, blocks...) {
			return out, nil
		}
	}
	return "", errors.New("document cannot be converted to Markdown without losing content")
}

func reproduces(markdown string, want ...node) bool {
	parser := markdownParser{page: true}
	got, err := parser.blocks(splitLines(markdown), 0)
	if err != nil {
		return false
	}
	doc, err := canonical(node{"type": "doc", "content": got})
	return err == nil && reflect.DeepEqual(contentOf(doc), want)
}

// canonical returns a deep copy in one comparable form.
func canonical(n map[string]any) (node, error) {
	data, err := json.Marshal(n)
	if err != nil {
		return nil, errBody
	}
	var out node
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, errBody
	}
	tidy(out)
	return out, nil
}

const editorRel = "noopener noreferrer nofollow"

func tidy(n node) {
	if attrs, ok := n["attrs"].(map[string]any); ok {
		maps.DeleteFunc(attrs, func(key string, value any) bool {
			switch key {
			case "start", "colspan", "rowspan":
				return value == nil || value == 1.0
			case "language":
				return value == nil || value == ""
			case "target":
				return value == nil || value == "_blank"
			case "rel":
				return value == nil || value == editorRel
			}
			return value == nil
		})
		if len(attrs) == 0 {
			delete(n, "attrs")
		}
	}
	if marks, ok := n["marks"].([]any); ok {
		for _, raw := range marks {
			if mark, ok := raw.(map[string]any); ok {
				tidy(mark)
			}
		}
		setMarks(n, marks)
	}
	raw, ok := n["content"].([]any)
	if !ok {
		return
	}
	children := make([]node, 0, len(raw))
	for _, value := range raw {
		child, ok := value.(map[string]any)
		if !ok {
			return // Invalid. Leave it for the comparison to reject.
		}
		tidy(child)
		children = append(children, child)
	}
	if n["type"] == "paragraph" || n["type"] == "heading" {
		for _, kind := range []string{"bold", "italic", "strike"} {
			children = trimMark(children, kind)
		}
	}
	setContent(n, mergeText(children))
}

func setMarks(n node, marks []any) {
	if len(marks) == 0 {
		delete(n, "marks")
		return
	}
	slices.SortStableFunc(marks, func(a, b any) int { return strings.Compare(kindOf(a), kindOf(b)) })
	n["marks"] = marks
}

func setContent(n node, children []node) {
	if len(children) == 0 {
		delete(n, "content")
		return
	}
	content := make([]any, len(children))
	for i, child := range children {
		content[i] = child
	}
	n["content"] = content
}

func contentOf(n node) []node {
	raw, _ := n["content"].([]any)
	out := make([]node, 0, len(raw))
	for _, value := range raw {
		child, _ := value.(map[string]any)
		out = append(out, child)
	}
	return out
}

func kindOf(value any) string {
	n, _ := value.(map[string]any)
	kind, _ := n["type"].(string)
	return kind
}

func marksOf(n node) []any {
	marks, _ := n["marks"].([]any)
	return marks
}

func attrOf(n node, name string) string {
	attrs, _ := n["attrs"].(map[string]any)
	value, _ := attrs[name].(string)
	return value
}

func hasMark(n node, kind string) bool {
	return slices.ContainsFunc(marksOf(n), func(mark any) bool { return kindOf(mark) == kind })
}

func withoutMark(n node, kind string) node {
	out := maps.Clone(n)
	setMarks(out, slices.DeleteFunc(slices.Clone(marksOf(n)), func(mark any) bool { return kindOf(mark) == kind }))
	return out
}

// mergeText joins neighbouring text with the same marks, which is not a change.
func mergeText(nodes []node) []node {
	var out []node
	for i := 0; i < len(nodes); {
		first := nodes[i]
		end := i + 1
		for end < len(nodes) && first["type"] == "text" && nodes[end]["type"] == "text" && reflect.DeepEqual(marksOf(first), marksOf(nodes[end])) {
			end++
		}
		if end > i+1 {
			var joined strings.Builder
			for _, n := range nodes[i:end] {
				text, _ := n["text"].(string)
				joined.WriteString(text)
			}
			first["text"] = joined.String()
		}
		out, i = append(out, first), end
	}
	return out
}

// trimMark removes a mark from whitespace at both edges of each marked phrase.
// "bold " in an editor is common, and Markdown has no equivalent.
func trimMark(nodes []node, kind string) []node {
	var out []node
	for i := 0; i < len(nodes); {
		end := i
		for end < len(nodes) && hasMark(nodes[end], kind) {
			end++
		}
		if end == i {
			out = append(out, nodes[i])
			i++
			continue
		}
		run := nodes[i:end]
		i = end
		var tail []node
		for len(run) > 0 {
			text, _ := run[0]["text"].(string)
			rest := strings.TrimLeft(text, " ")
			if run[0]["type"] == "text" && rest == text {
				break
			}
			plain := withoutMark(run[0], kind)
			if rest != "" {
				plain["text"] = text[:len(text)-len(rest)]
				first := maps.Clone(run[0])
				first["text"] = rest
				run = append([]node{first}, run[1:]...)
				out = append(out, plain)
				break
			}
			out, run = append(out, plain), run[1:]
		}
		for len(run) > 0 {
			last := run[len(run)-1]
			text, _ := last["text"].(string)
			rest := strings.TrimRight(text, " ")
			if last["type"] == "text" && rest == text {
				break
			}
			plain := withoutMark(last, kind)
			if rest != "" {
				plain["text"] = text[len(rest):]
				kept := maps.Clone(last)
				kept["text"] = rest
				run = append(slices.Clone(run[:len(run)-1]), kept)
				tail = append([]node{plain}, tail...)
				break
			}
			tail, run = append([]node{plain}, tail...), run[:len(run)-1]
		}
		out = append(append(out, run...), tail...)
	}
	return out
}

func exactBlock(n node) string {
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(n) // Already decoded from JSON.
	return fenced(jsonFence, strings.TrimSpace(data.String()))
}

func fenced(info, text string) string {
	fence := strings.Repeat("`", max(3, longestRun(text, '`')+1))
	if text != "" {
		text += "\n"
	}
	return fence + info + "\n" + text + fence
}

func longestRun(s string, c rune) int {
	longest, run := 0, 0
	for _, r := range s {
		if r == c {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return longest
}

func isList(n node) bool {
	kind := kindOf(n)
	return kind == "bulletList" || kind == "orderedList" || kind == "taskList"
}

func joinBlocks(blocks []node, parts []string) string {
	var out strings.Builder
	for i, part := range parts {
		if i > 0 {
			out.WriteString("\n\n")
			if isList(blocks[i-1]) && isList(blocks[i]) {
				out.WriteString("<!-- -->\n\n")
			}
		}
		out.WriteString(part)
	}
	return out.String()
}

func renderBlocks(blocks []node) string {
	parts := make([]string, len(blocks))
	for i, b := range blocks {
		parts[i] = renderBlock(b)
	}
	// Keep an ordinary nested list tight against its paragraph.
	if len(blocks) == 2 && kindOf(blocks[0]) == "paragraph" && kindOf(blocks[1]) == "bulletList" {
		return parts[0] + "\n" + parts[1]
	}
	return joinBlocks(blocks, parts)
}

func renderBlock(n node) string {
	children := contentOf(n)
	var choices []string
	switch kind := kindOf(n); kind {
	case "horizontalRule":
		return "---"
	case "issueChildren":
		return "{{children:" + attrOf(n, "id") + "}}"
	case "blockquote":
		return prefixLines(renderBlocks(children), "> ", "> ")
	case "bulletList", "orderedList", "taskList":
		return renderList(kind, n, children)
	case "paragraph":
		if len(children) == 0 {
			return "<br>"
		}
		// Asterisks next to punctuation can be ambiguous. Tags never are.
		for _, tags := range []bool{false, true} {
			choices = append(choices, renderInline(children, inlineStyle{tags: tags}))
		}
	case "heading":
		attrs, _ := n["attrs"].(map[string]any)
		level, _ := attrs["level"].(float64)
		for _, tags := range []bool{false, true} {
			text := renderInline(children, inlineStyle{tags: tags, single: true})
			choices = append(choices, strings.TrimRight(strings.Repeat("#", int(level))+" "+text, " "))
		}
	case "codeBlock":
		var text strings.Builder
		for _, child := range children {
			s, _ := child["text"].(string)
			text.WriteString(s)
		}
		choices = append(choices, fenced(attrOf(n, "language"), text.String()))
	case "table":
		for _, tags := range []bool{false, true} {
			if table, ok := renderTable(children, tags); ok {
				choices = append(choices, table)
			}
		}
	}
	for _, choice := range choices {
		if reproduces(choice, n) {
			return choice
		}
	}
	return exactBlock(n)
}

func prefixLines(text, first, rest string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		prefix := rest
		if i == 0 {
			prefix = first
		}
		if line == "" {
			prefix = strings.TrimRight(prefix, " ")
		}
		lines[i] = prefix + line
	}
	return strings.Join(lines, "\n")
}

func renderList(kind string, n node, items []node) string {
	number := 1
	if attrs, _ := n["attrs"].(map[string]any); attrs["start"] != nil {
		start, _ := attrs["start"].(float64)
		number = int(start)
	}
	out := make([]string, len(items))
	for i, item := range items {
		marker := "- "
		if kind == "orderedList" {
			marker = fmt.Sprintf("%d. ", number+i)
		}
		indent := strings.Repeat(" ", len(marker))
		if kind == "taskList" {
			attrs, _ := item["attrs"].(map[string]any)
			if attrs["checked"] == true {
				marker += "[x] "
			} else {
				marker += "[ ] "
			}
		}
		out[i] = prefixLines(renderBlocks(contentOf(item)), marker, indent)
	}
	return strings.Join(out, "\n")
}

func renderTable(rows []node, tags bool) (string, bool) {
	var out []string
	var aligns []string
	for i, row := range rows {
		var line strings.Builder
		line.WriteByte('|')
		for j, cell := range contentOf(row) {
			header := cell["type"] == "tableHeader"
			content := contentOf(cell)
			if header != (i == 0) || len(content) != 1 || content[0]["type"] != "paragraph" {
				return "", false
			}
			align := attrOf(cell, "align")
			if i == 0 {
				aligns = append(aligns, align)
			} else if j >= len(aligns) || aligns[j] != align {
				return "", false
			}
			text := renderInline(contentOf(content[0]), inlineStyle{tags: tags, single: true})
			line.WriteString(" " + strings.ReplaceAll(text, "|", `\|`) + " |")
		}
		out = append(out, line.String())
		if i == 0 {
			var rule strings.Builder
			rule.WriteByte('|')
			for _, align := range aligns {
				rule.WriteString(map[string]string{"": " --- |", "left": " :--- |", "right": " ---: |", "center": " :---: |"}[align])
			}
			out = append(out, rule.String())
		}
	}
	return strings.Join(out, "\n"), true
}

type inlineStyle struct{ tags, single bool }

// References are written alike in both directions.
var referenceNames = map[string]string{"mention": "mention", "issueChip": "issue", "privateImage": "image", "privateFile": "file"}

func (style inlineStyle) delimiters(mark node) (string, string) {
	kind := kindOf(mark)
	if kind == "link" {
		href := attrOf(mark, "href")
		if strings.ContainsAny(href, "()") {
			href = "<" + href + ">"
		}
		if title := attrOf(mark, "title"); title != "" {
			href += ` "` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(title) + `"`
		}
		return "[", "](" + href + ")"
	}
	if !style.tags {
		if s := map[string]string{"bold": "**", "italic": "*", "strike": "~~"}[kind]; s != "" {
			return s, s
		}
	}
	name := map[string]string{"bold": "b", "italic": "i", "strike": "s", "underline": "u"}[kind]
	return "<" + name + ">", "</" + name + ">"
}

func renderInline(nodes []node, style inlineStyle) string {
	var out strings.Builder
	var open []node
	closeTo := func(depth int) {
		for len(open) > depth {
			_, end := style.delimiters(open[len(open)-1])
			out.WriteString(end)
			open = open[:len(open)-1]
		}
	}
	lineStart := true
	for i, n := range nodes {
		var want []node
		for _, kind := range []string{"link", "underline", "strike", "bold", "italic"} {
			for _, mark := range marksOf(n) {
				if kindOf(mark) == kind {
					want = append(want, mark.(map[string]any))
				}
			}
		}
		keep := 0
		for keep < len(open) && slices.ContainsFunc(want, func(m node) bool { return reflect.DeepEqual(m, open[keep]) }) {
			keep++
		}
		closeTo(keep)
		for _, mark := range want {
			if !slices.ContainsFunc(open, func(m node) bool { return reflect.DeepEqual(m, mark) }) {
				start, _ := style.delimiters(mark)
				out.WriteString(start)
				open = append(open, mark)
				lineStart = false
			}
		}
		text, _ := n["text"].(string)
		switch kind := kindOf(n); {
		case kind == "hardBreak":
			if style.single || i+1 == len(nodes) || nodes[i+1]["type"] == "hardBreak" {
				out.WriteString("<br>")
			} else {
				out.WriteString("\\\n")
				lineStart = true
				continue
			}
		case referenceNames[kind] != "":
			out.WriteString("{{" + referenceNames[kind] + ":" + attrOf(n, "id") + "}}")
		case hasMark(n, "code"):
			fence := strings.Repeat("`", longestRun(text, '`')+1)
			if strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") ||
				strings.HasPrefix(text, " ") && strings.HasSuffix(text, " ") && strings.Trim(text, " ") != "" {
				text = " " + text + " "
			}
			out.WriteString(fence + text + fence)
		default:
			out.WriteString(escapeText(text, lineStart, i+1 == len(nodes)))
		}
		lineStart = false
	}
	closeTo(0)
	return out.String()
}
