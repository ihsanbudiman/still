// Package richtext validates the document subset shared by issues and comments.
package richtext

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"still/internal/api"
)

func Plain(value string) api.RichText {
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(value, "\r\n", "\n"), "\r", "\n"), "\n")
	content := make([]any, 0, len(lines))
	for _, line := range lines {
		p := map[string]any{"type": "paragraph"}
		if line != "" {
			p["content"] = []any{map[string]any{"type": "text", "text": line}}
		}
		content = append(content, p)
	}
	return api.RichText{"type": "doc", "content": content}
}

var errBody = errors.New("document contains unsupported formatting")
var errLimit = errors.New("document exceeds its size or nesting limit")

type Content struct {
	Text                            string
	Mentions, Issues, Images, Files []string
}

func (c Content) references() int {
	return len(c.Mentions) + len(c.Issues) + len(c.Images) + len(c.Files)
}

func (c Content) Attachments() []string {
	if len(c.Files) == 0 {
		return c.Images
	}
	if len(c.Images) == 0 {
		return c.Files
	}
	out := make([]string, 0, len(c.Images)+len(c.Files))
	out = append(out, c.Images...)
	return append(out, c.Files...)
}

// Inspect accepts the collaboration nodes and returns references that must
// be authorized by the caller before saving the document.
func Inspect(body api.RichText, maxChars int, page bool) (Content, error) {
	var out Content
	if body["type"] != "doc" || maxChars < 1 {
		return out, errBody
	}
	v := validator{max: maxChars, content: &out, page: page}
	if err := v.node(body, 0); err != nil {
		return Content{}, err
	}
	out.Text = v.text.String()
	return out, nil
}

type validator struct {
	content                   *Content
	page                      bool
	text                      strings.Builder
	blocks, nodes, chars, max int
}

// Validate returns the plain-text projection. Block boundaries are preserved,
// including empty paragraphs, without introducing a trailing newline.
func Validate(body api.RichText, maxChars int) (string, error) {
	if body["type"] != "doc" || maxChars < 1 {
		return "", errBody
	}
	v := validator{max: maxChars}
	if err := v.node(body, 0); err != nil {
		return "", err
	}
	return v.text.String(), nil
}

func (v *validator) write(s string) error {
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return errBody
	}
	v.chars += utf8.RuneCountInString(s)
	if v.chars > v.max {
		return errLimit
	}
	v.text.WriteString(s)
	return nil
}

func (v *validator) node(n map[string]any, level int) error {
	v.nodes++
	// Plain and migrated descriptions need at most one node per character
	// (paragraph break or nonempty text), plus the doc and first paragraph.
	if level > 24 || v.nodes > max(12000, v.max+2) {
		return errLimit
	}
	kind, _ := n["type"].(string)
	for key, value := range n {
		switch key {
		case "type":
		case "attrs":
			attrs, ok := value.(map[string]any)
			if !ok || (!validAttrs(kind, attrs) && !(v.page && kind == "heading" && len(attrs) == 1 && integerIn(attrs["level"], 1, 1))) {
				return errBody
			}
		case "text":
			if kind != "text" {
				return errBody
			}
		case "marks":
			if kind != "text" && kind != "hardBreak" || !validMarks(value) {
				return errBody
			}
		case "content":
			if kind == "text" || kind == "hardBreak" || kind == "horizontalRule" {
				return errBody
			}
			if _, ok := value.([]any); !ok {
				return errBody
			}
		default:
			return errBody
		}
	}
	children, _ := n["content"].([]any)
	switch kind {
	case "text":
		s, ok := n["text"].(string)
		if !ok || s == "" {
			return errBody
		}
		return v.write(s)
	case "hardBreak":
		return v.write("\n")
	case "mention", "issueChip", "privateImage", "privateFile":
		if v.content == nil || len(n) != 2 {
			return errBody
		}
		attrs, ok := n["attrs"].(map[string]any)
		if !ok {
			return errBody
		}
		id, ok := attrs["id"].(string)
		if !ok || len(id) != 36 {
			return errBody
		}
		switch kind {
		case "mention":
			v.content.Mentions = append(v.content.Mentions, id)
		case "issueChip":
			v.content.Issues = append(v.content.Issues, id)
		case "privateImage":
			v.content.Images = append(v.content.Images, id)
		case "privateFile":
			v.content.Files = append(v.content.Files, id)
		}
		if v.content.references() > 256 {
			return errLimit
		}
		return v.write("\uFFFC")
	case "issueChildren":
		// A live list of one issue's children. Only the parent is stored. Like
		// a divider, it takes one empty line in the text projection.
		attrs, _ := n["attrs"].(map[string]any)
		id, _ := attrs["id"].(string)
		if !v.page || v.content == nil || len(n) != 2 || len(id) != 36 {
			return errBody
		}
		v.content.Issues = append(v.content.Issues, id)
		if v.content.references() > 256 {
			return errLimit
		}
		if v.blocks > 0 {
			if err := v.write("\n"); err != nil {
				return err
			}
		}
		v.blocks++
		return nil
	case "taskList", "taskItem", "table", "tableRow", "tableHeader", "tableCell":
		if !v.page || len(children) == 0 || (kind == "taskItem" && n["attrs"] == nil) {
			return errBody
		}
		if kind == "table" {
			if len(children) > 100 {
				return errLimit
			}
			columns := 0
			for i, raw := range children {
				row, _ := raw.(map[string]any)
				cells, _ := row["content"].([]any)
				if i == 0 {
					columns = len(cells)
				}
				if columns == 0 || columns > 20 || len(cells) != columns {
					return errBody
				}
			}
		}
	case "horizontalRule", "paragraph", "heading", "codeBlock":
		if kind == "heading" && n["attrs"] == nil {
			return errBody
		}
		if v.blocks > 0 {
			if err := v.write("\n"); err != nil {
				return err
			}
		}
		v.blocks++
	case "doc", "blockquote", "listItem", "orderedList", "bulletList":
		if len(children) == 0 {
			return errBody
		}
	default:
		return errBody
	}
	for index, raw := range children {
		child, ok := raw.(map[string]any)
		if !ok {
			return errBody
		}
		childType, _ := child["type"].(string)
		if !allows(kind, childType, index) || (kind == "codeBlock" && child["marks"] != nil) {
			return errBody
		}
		if err := v.node(child, level+1); err != nil {
			return err
		}
	}
	return nil
}

func allows(parent, child string, index int) bool {
	switch parent {
	case "codeBlock":
		return child == "text"
	case "paragraph", "heading":
		return child == "text" || child == "hardBreak" || child == "mention" || child == "issueChip" || child == "privateImage" || child == "privateFile"
	case "taskList":
		return child == "taskItem"
	case "table":
		return child == "tableRow"
	case "tableRow":
		return child == "tableHeader" || child == "tableCell"
	case "tableHeader", "tableCell":
		return child == "paragraph" || child == "bulletList" || child == "orderedList" || child == "taskList" || child == "heading" || child == "blockquote" || child == "codeBlock" || child == "horizontalRule"
	case "orderedList", "bulletList":
		return child == "listItem"
	case "listItem", "taskItem":
		if index == 0 {
			return child == "paragraph"
		}
	case "doc", "blockquote":
	default:
		return false
	}
	switch child {
	case "table", "issueChildren":
		return parent == "doc"
	case "paragraph", "heading", "bulletList", "orderedList", "blockquote", "codeBlock", "horizontalRule", "taskList":
		return true
	}
	return false
}

func integerIn(value any, min, max int) bool {
	switch n := value.(type) {
	case float64:
		return n >= float64(min) && n <= float64(max) && n == float64(int(n))
	case int:
		return n >= min && n <= max
	case json.Number:
		i, err := n.Int64()
		return err == nil && i >= int64(min) && i <= int64(max)
	}
	return false
}

func validAttrs(kind string, attrs map[string]any) bool {
	switch kind {
	case "mention", "privateImage", "privateFile", "issueChip", "issueChildren":
		id, ok := attrs["id"].(string)
		return ok && len(id) == 36 && len(attrs) == 1
	case "taskItem":
		_, ok := attrs["checked"].(bool)
		return ok && len(attrs) == 1
	case "tableHeader", "tableCell":
		for k, v := range attrs {
			switch k {
			case "colspan", "rowspan":
				if !integerIn(v, 1, 1) {
					return false
				}
			case "colwidth":
				if v != nil {
					return false
				}
			case "align":
				if v != nil && v != "left" && v != "right" && v != "center" {
					return false
				}
			default:
				return false
			}
		}
		return true
	case "heading":
		return len(attrs) == 1 && integerIn(attrs["level"], 2, 3)
	case "orderedList":
		for k, v := range attrs {
			switch k {
			case "start":
				if !integerIn(v, 1, 1000000) {
					return false
				}
			case "type":
				if v != nil && v != "1" && v != "a" && v != "A" && v != "i" && v != "I" {
					return false
				}
			default:
				return false
			}
		}
		return true
	case "codeBlock":
		for k, v := range attrs {
			if k != "language" {
				return false
			}
			if v == nil {
				continue
			}
			lang, ok := v.(string)
			if !ok || len(lang) > 40 || strings.IndexFunc(lang, func(c rune) bool {
				return !unicode.IsLetter(c) && !unicode.IsDigit(c) && !strings.ContainsRune("_+-#", c)
			}) >= 0 {
				return false
			}
		}
		return true
	}
	return len(attrs) == 0
}

func validMarks(value any) bool {
	marks, ok := value.([]any)
	if !ok || len(marks) > 6 {
		return false
	}
	seen := make(map[string]bool, len(marks))
	for _, raw := range marks {
		mark, ok := raw.(map[string]any)
		if !ok {
			return false
		}
		kind, _ := mark["type"].(string)
		if seen[kind] {
			return false
		}
		seen[kind] = true
		switch kind {
		case "bold", "italic", "underline", "strike", "code":
			if len(mark) != 1 || kind == "code" && len(marks) != 1 {
				return false
			}
		case "link":
			attrs, ok := mark["attrs"].(map[string]any)
			if !ok || len(mark) != 2 || !validLink(attrs) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func validLink(attrs map[string]any) bool {
	href, ok := attrs["href"].(string)
	if !ok || len(href) > 2048 || strings.ContainsRune(href, '\\') || strings.IndexFunc(href, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return false
	}
	link, err := url.Parse(href)
	if err != nil || (link.Scheme != "http" && link.Scheme != "https") || link.Hostname() == "" || link.User != nil {
		return false
	}
	for name, v := range attrs {
		switch name {
		case "href":
		case "target":
			if v != nil && v != "_blank" && v != "_self" {
				return false
			}
		case "rel":
			if v == nil {
				continue
			}
			rel, ok := v.(string)
			if !ok || len(rel) > 64 {
				return false
			}
			for _, word := range strings.Fields(rel) {
				if word != "noopener" && word != "noreferrer" && word != "nofollow" {
					return false
				}
			}
		case "class":
			if v != nil {
				return false
			}
		case "title":
			if v != nil {
				title, ok := v.(string)
				if !ok || utf8.RuneCountInString(title) > 200 || strings.ContainsRune(title, 0) {
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}
