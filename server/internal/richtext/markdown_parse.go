package richtext

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"still/internal/api"
)

// maxMarkdown is above the longest document and its longest encoding.
const maxMarkdown = 4 << 20
const maxNesting = 20

// FromMarkdown converts Markdown to a document the API accepts. Set page for
// Docs, which allow tables, task lists and level 1 headings. Unsupported
// Markdown is an error or stays as literal text. It is never dropped.
func FromMarkdown(source string, page bool) (api.RichText, error) {
	if len(source) > maxMarkdown {
		return nil, errLimit
	}
	if strings.TrimSpace(source) == "" {
		return Plain(""), nil
	}
	parser := markdownParser{page: page}
	blocks, err := parser.blocks(splitLines(source), 0)
	if err != nil {
		return nil, err
	}
	body := node{"type": "doc"}
	setContent(body, blocks)
	if _, err := Inspect(body, maxMarkdown, page); err != nil {
		return nil, err
	}
	return body, nil
}

func splitLines(source string) []string {
	return strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(source), "\n")
}

type markdownParser struct{ page bool }

var (
	fenceLine    = regexp.MustCompile("^(`{3,}|~{3,})[ \t]*(.*?)[ \t]*$")
	headingLine  = regexp.MustCompile(`^(#{1,6})(?:[ \t]+(.*?))?[ \t]*$`)
	headingClose = regexp.MustCompile(`(^|[ \t]+)#+$`)
	ruleLine     = regexp.MustCompile(`^(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$`)
	listLine     = regexp.MustCompile(`^([-*+]|([0-9]{1,7})[.)])([ \t]+|$)`)
	taskText     = regexp.MustCompile(`^\[([ xX])\](?:[ \t]+|$)`)
	setextLine   = regexp.MustCompile(`^(=+|-+)[ \t]*$`)
	tableRule    = regexp.MustCompile(`^\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$`)
	breakLine    = regexp.MustCompile(`^<br ?/?>[ \t]*$`)
	childrenLine = regexp.MustCompile(`^\{\{children:([0-9a-f-]{36})\}\}[ \t]*$`)
	reference    = regexp.MustCompile(`^\{\{(mention|issue|image|file):([0-9a-f-]{36})\}\}`)
	badReference = regexp.MustCompile(`^\{\{(mention|issue|image|file|children):`)
	webLink      = regexp.MustCompile(`^<(https?://[^\s<>]+)>`)
	inlineTag    = regexp.MustCompile(`^<(/?)(u|b|strong|i|em|s|del)>`)
)

var tagMarks = map[string]string{"u": "underline", "b": "bold", "strong": "bold", "i": "italic", "em": "italic", "s": "strike", "del": "strike"}

const listSeparator = "<!-- -->"

// indentOf counts leading columns, with tab stops of four.
func indentOf(line string) int {
	columns := 0
	for _, c := range line {
		switch c {
		case ' ':
			columns++
		case '\t':
			columns += 4 - columns%4
		default:
			return columns
		}
	}
	return columns
}

func isBlank(line string) bool { return strings.Trim(line, " \t") == "" }

// outdent removes up to n columns of leading whitespace.
func outdent(line string, n int) string {
	columns := 0
	for i, c := range line {
		if columns >= n {
			return strings.Repeat(" ", columns-n) + line[i:]
		}
		switch c {
		case ' ':
			columns++
		case '\t':
			columns += 4 - columns%4
		default:
			return line[i:]
		}
	}
	return strings.Repeat(" ", max(0, columns-n))
}

type listMarker struct {
	kind          byte // Bullet character, or the delimiter after a number.
	start, indent int
	width         int // Columns from the line start to the item's text.
	text          string
}

func parseMarker(line string) (listMarker, bool) {
	indent := indentOf(line)
	line = strings.TrimLeft(line, " \t")
	m := listLine.FindStringSubmatch(line)
	if indent > 3 || m == nil || ruleLine.MatchString(line) {
		return listMarker{}, false
	}
	out := listMarker{kind: m[1][len(m[1])-1], indent: indent, start: 1}
	if m[2] != "" {
		out.start, _ = strconv.Atoi(m[2])
	}
	rest := line[len(m[1]):]
	space := indentOf(rest)
	if space > 4 || isBlank(rest) {
		space = 1
	}
	out.width = indent + len(m[1]) + space
	out.text = outdent(rest, space)
	return out, true
}

func (m listMarker) ordered() bool { return m.kind == '.' || m.kind == ')' }

// valid excludes numbers that Still cannot store, which stay as plain text.
func (m listMarker) valid() bool { return m.start >= 1 && m.start <= 1_000_000 }

// startsBlock reports whether a line ends the paragraph before it.
func startsBlock(line string) bool {
	if indentOf(line) > 3 {
		return false
	}
	if m, ok := parseMarker(line); ok && !isBlank(m.text) && m.start == 1 {
		return true
	}
	line = strings.TrimLeft(line, " \t")
	return strings.HasPrefix(line, ">") || isFence(line) || headingLine.MatchString(line) || ruleLine.MatchString(line) ||
		breakLine.MatchString(line) || childrenLine.MatchString(line) || strings.TrimSpace(line) == listSeparator
}

func isFence(line string) bool {
	m := fenceLine.FindStringSubmatch(line)
	return m != nil && (m[1][0] == '~' || !strings.Contains(m[2], "`"))
}

func closesFence(line, fence string) bool {
	text := strings.Trim(line, " \t")
	return indentOf(line) < 4 && len(text) >= len(fence) && strings.Trim(text, fence[:1]) == ""
}

// container collects the lines of a quote or list item, and knows whether an
// unindented line may still continue its last paragraph.
type container struct {
	lines []string
	fence string
}

func (c *container) add(line string) {
	c.lines = append(c.lines, line)
	text := strings.TrimLeft(line, " \t")
	if c.fence != "" {
		if closesFence(line, c.fence) {
			c.fence = ""
		}
	} else if isFence(text) {
		c.fence = fenceLine.FindStringSubmatch(text)[1]
	}
}

func (c *container) continues(line string) bool {
	// Outside the item, any number starts the next one, not only 1.
	if _, ok := parseMarker(line); ok {
		return false
	}
	return c.fence == "" && len(c.lines) > 0 && !isBlank(c.lines[len(c.lines)-1]) && !startsBlock(line)
}

func (p markdownParser) blocks(lines []string, depth int) ([]node, error) {
	if depth > maxNesting {
		return nil, errLimit
	}
	var out []node
	for i := 0; i < len(lines); {
		line := lines[i]
		if isBlank(line) {
			i++
			continue
		}
		indent := indentOf(line)
		if indent > 3 {
			end := i + 1
			for next := end; next < len(lines) && (isBlank(lines[next]) || indentOf(lines[next]) > 3); next++ {
				if !isBlank(lines[next]) {
					end = next + 1
				}
			}
			code := make([]string, 0, end-i)
			for _, line := range lines[i:end] {
				code = append(code, outdent(line, 4))
			}
			out, i = append(out, codeNode("", strings.Join(code, "\n"))), end
			continue
		}
		text := strings.TrimLeft(line, " \t")
		if isFence(text) {
			n, end, err := p.fence(lines, i)
			if err != nil {
				return nil, err
			}
			out, i = append(out, n), end
			continue
		}
		if strings.TrimSpace(text) == listSeparator {
			i++
			continue
		}
		if breakLine.MatchString(text) {
			out, i = append(out, node{"type": "paragraph"}), i+1
			continue
		}
		if m := childrenLine.FindStringSubmatch(text); m != nil {
			if !p.page {
				return nil, errors.New("a live list of child issues is only available in docs")
			}
			out, i = append(out, node{"type": "issueChildren", "attrs": map[string]any{"id": m[1]}}), i+1
			continue
		}
		if m := headingLine.FindStringSubmatch(text); m != nil {
			n, err := p.heading(len(m[1]), headingClose.ReplaceAllString(m[2], ""))
			if err != nil {
				return nil, err
			}
			out, i = append(out, n), i+1
			continue
		}
		if ruleLine.MatchString(text) {
			out, i = append(out, node{"type": "horizontalRule"}), i+1
			continue
		}
		if text[0] == '>' {
			var c container
			for ; i < len(lines); i++ {
				rest := strings.TrimLeft(lines[i], " \t")
				if indentOf(lines[i]) < 4 && strings.HasPrefix(rest, ">") {
					c.add(outdent(rest[1:], 1))
				} else if !isBlank(lines[i]) && c.continues(lines[i]) {
					c.add(rest)
				} else {
					break
				}
			}
			children, err := p.blocks(c.lines, depth+1)
			if err != nil {
				return nil, err
			}
			if len(children) == 0 {
				children = []node{{"type": "paragraph"}}
			}
			quote := node{"type": "blockquote"}
			setContent(quote, children)
			out = append(out, quote)
			continue
		}
		if m, ok := parseMarker(line); ok && m.valid() {
			lists, end, err := p.list(lines, i, m, depth)
			if err != nil {
				return nil, err
			}
			out, i = append(out, lists...), end
			continue
		}
		if startsTable(lines, i) {
			n, end, err := p.table(lines, i)
			if err != nil {
				return nil, err
			}
			out, i = append(out, n), end
			continue
		}
		n, end, err := p.paragraph(lines, i)
		if err != nil {
			return nil, err
		}
		out, i = append(out, n), end
	}
	return out, nil
}

func codeNode(language, text string) node {
	n := node{"type": "codeBlock"}
	if language != "" {
		n["attrs"] = map[string]any{"language": language}
	}
	if text != "" {
		setContent(n, []node{{"type": "text", "text": text}})
	}
	return n
}

func (p markdownParser) fence(lines []string, i int) (node, int, error) {
	indent := indentOf(lines[i])
	m := fenceLine.FindStringSubmatch(strings.TrimLeft(lines[i], " \t"))
	var code []string
	for i++; i < len(lines) && !closesFence(lines[i], m[1]); i++ {
		code = append(code, outdent(lines[i], indent))
	}
	i = min(i+1, len(lines))
	text := strings.Join(code, "\n")
	if m[2] == jsonFence {
		var n node
		if err := json.Unmarshal([]byte(text), &n); err != nil || n == nil {
			return nil, 0, errors.New("a still-json block must contain one saved block, unchanged")
		}
		return n, i, nil
	}
	if m[2] != "" && !validAttrs("codeBlock", map[string]any{"language": m[2]}) {
		return nil, 0, fmt.Errorf("code block language %q is not supported; use one word of letters, digits, _, +, - or #", m[2])
	}
	return codeNode(m[2], text), i, nil
}

func (p markdownParser) heading(level int, text string) (node, error) {
	if level > 3 {
		return nil, errors.New("headings go down to level 3; use ### or bold text instead")
	}
	if level == 1 && !p.page {
		return nil, errors.New("level 1 headings are only available in docs; start at ##")
	}
	return p.textBlock(node{"type": "heading", "attrs": map[string]any{"level": level}}, text)
}

func (p markdownParser) textBlock(n node, text string) (node, error) {
	children, err := p.inline(strings.Trim(text, " \t"), 0)
	if err != nil {
		return nil, err
	}
	setContent(n, children)
	return n, nil
}

func (p markdownParser) paragraph(lines []string, i int) (node, int, error) {
	var text []string
	for start := i; i < len(lines) && !isBlank(lines[i]); i++ {
		if i > start {
			line := strings.TrimLeft(lines[i], " \t")
			if indentOf(lines[i]) < 4 && setextLine.MatchString(line) {
				level := 2
				if line[0] == '=' {
					level = 1
				}
				n, err := p.heading(level, strings.Join(text, "\n"))
				return n, i + 1, err
			}
			if startsBlock(lines[i]) || startsTable(lines, i) {
				break
			}
		}
		text = append(text, strings.TrimLeft(lines[i], " \t"))
	}
	n, err := p.textBlock(node{"type": "paragraph"}, strings.Join(text, "\n"))
	return n, i, err
}

func (p markdownParser) list(lines []string, i int, first listMarker, depth int) ([]node, int, error) {
	var out []node
	number := first.start
	for m := first; ; {
		var c container
		c.add(m.text)
		blanks := 0
		for i++; i < len(lines); i++ {
			line := lines[i]
			if isBlank(line) {
				blanks++
				continue
			}
			// Accept two spaces under "1." as well: models often write them.
			if indentOf(line) >= min(m.width, m.indent+2) {
				if blanks > 0 && len(c.lines) == 1 && isBlank(m.text) {
					break
				}
			} else if blanks > 0 || !c.continues(line) {
				break
			}
			for ; blanks > 0; blanks-- {
				c.add("")
			}
			c.add(outdent(line, m.width))
		}

		kind, itemKind := "bulletList", "listItem"
		var attrs map[string]any
		if m.ordered() {
			kind = "orderedList"
		} else if task := taskText.FindStringSubmatch(c.lines[0]); task != nil && p.page {
			kind, itemKind = "taskList", "taskItem"
			attrs = map[string]any{"checked": task[1] != " "}
			c.lines[0] = c.lines[0][len(task[0]):]
		}
		children, err := p.blocks(c.lines, depth+1)
		if err != nil {
			return nil, 0, err
		}
		// An item always opens with a paragraph, even if it is empty.
		if len(children) == 0 || children[0]["type"] != "paragraph" {
			children = append([]node{{"type": "paragraph"}}, children...)
		}
		item := node{"type": itemKind}
		if attrs != nil {
			item["attrs"] = attrs
		}
		setContent(item, children)
		// Task and plain items cannot share a list. Split it in place.
		if len(out) == 0 || out[len(out)-1]["type"] != kind {
			list := node{"type": kind}
			if kind == "orderedList" && number != 1 {
				list["attrs"] = map[string]any{"start": number}
			}
			out = append(out, list)
		}
		list := out[len(out)-1]
		content, _ := list["content"].([]any)
		list["content"] = append(content, item)

		if i >= len(lines) {
			return out, i, nil
		}
		next, ok := parseMarker(lines[i])
		if !ok || next.kind != first.kind {
			return out, i, nil
		}
		m = next
	}
}

func splitRow(line string) []string {
	line = strings.Trim(line, " \t")
	line = strings.TrimPrefix(line, "|")
	var cells []string
	var cell strings.Builder
	closed := false
	for i := 0; i < len(line); i++ {
		closed = false
		switch {
		case line[i] == '\\' && i+1 < len(line):
			i++
			if line[i] != '|' {
				cell.WriteByte('\\')
			}
			cell.WriteByte(line[i])
		case line[i] == '|':
			cells = append(cells, strings.Trim(cell.String(), " \t"))
			cell.Reset()
			closed = true
		default:
			cell.WriteByte(line[i])
		}
	}
	if !closed {
		cells = append(cells, strings.Trim(cell.String(), " \t"))
	}
	return cells
}

func startsTable(lines []string, i int) bool {
	return i+1 < len(lines) && strings.Contains(lines[i], "|") && indentOf(lines[i]) < 4 && indentOf(lines[i+1]) < 4 &&
		strings.Contains(lines[i+1], "|") && tableRule.MatchString(strings.TrimLeft(lines[i+1], " \t")) &&
		len(splitRow(lines[i])) == len(splitRow(lines[i+1]))
}

func (p markdownParser) table(lines []string, i int) (node, int, error) {
	if !p.page {
		return nil, 0, errors.New("tables are only available in docs; use a list instead")
	}
	var aligns []any
	for _, rule := range splitRow(lines[i+1]) {
		var align any
		switch left, right := strings.HasPrefix(rule, ":"), strings.HasSuffix(rule, ":"); {
		case left && right:
			align = "center"
		case left:
			align = "left"
		case right:
			align = "right"
		}
		aligns = append(aligns, align)
	}
	var rows []node
	for start := i; i < len(lines) && !isBlank(lines[i]); i++ {
		if i == start+1 {
			continue
		}
		if i > start && startsBlock(lines[i]) {
			break
		}
		cells := splitRow(lines[i])
		if len(cells) > len(aligns) {
			return nil, 0, fmt.Errorf("a table row has %d cells but its header has %d; write a literal | as \\|", len(cells), len(aligns))
		}
		kind := "tableCell"
		if i == start {
			kind = "tableHeader"
		}
		var row []node
		for j, align := range aligns {
			var text string
			if j < len(cells) {
				text = cells[j]
			}
			paragraph, err := p.textBlock(node{"type": "paragraph"}, text)
			if err != nil {
				return nil, 0, err
			}
			cell := node{"type": kind}
			if align != nil {
				cell["attrs"] = map[string]any{"align": align}
			}
			setContent(cell, []node{paragraph})
			row = append(row, cell)
		}
		n := node{"type": "tableRow"}
		setContent(n, row)
		rows = append(rows, n)
	}
	table := node{"type": "table"}
	setContent(table, rows)
	return table, i, nil
}

// piece is a node, or an emphasis delimiter that may turn out to be text.
type piece struct {
	node            node
	delim           byte
	count, original int
	opens, closes   bool
	marks           []any
}

func addMark(p *piece, mark node) {
	kind := p.node["type"]
	if p.delim == 0 && kind != "text" && kind != "hardBreak" {
		return // References cannot carry formatting.
	}
	existing := append(slices.Clone(marksOf(p.node)), p.marks...)
	if !slices.ContainsFunc(existing, func(m any) bool { return kindOf(m) == mark["type"] || kindOf(m) == "code" }) {
		p.marks = append(p.marks, mark)
	}
}

func isPunct(c byte) bool {
	return c > ' ' && c < 0x7f && !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z')
}

// pairs finds, in one pass, the end of every code span, bracket and tag, so
// that unclosed ones cannot make parsing quadratic.
func pairs(s string) map[int]int {
	out := map[int]int{}
	runs := map[int][]int{}
	for i := 0; i < len(s); i++ {
		if s[i] == '`' {
			start := i
			for i+1 < len(s) && s[i+1] == '`' {
				i++
			}
			runs[i+1-start] = append(runs[i+1-start], start)
		}
	}
	var brackets []int
	tags := map[string][]int{}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '`':
			n := 1
			for i+n < len(s) && s[i+n] == '`' {
				n++
			}
			later := runs[n]
			for len(later) > 0 && later[0] <= i {
				later = later[1:]
			}
			runs[n] = later
			if len(later) == 0 {
				i += n - 1
				continue
			}
			out[i] = later[0]
			i = later[0] + n - 1
		case '[':
			brackets = append(brackets, i)
		case ']':
			if len(brackets) > 0 {
				out[brackets[len(brackets)-1]] = i
				brackets = brackets[:len(brackets)-1]
			}
		case '<':
			m := inlineTag.FindStringSubmatch(s[i:min(len(s), i+10)])
			if m == nil {
				continue
			}
			if m[1] == "" {
				tags[m[2]] = append(tags[m[2]], i)
			} else if open := tags[m[2]]; len(open) > 0 {
				out[open[len(open)-1]] = i
				tags[m[2]] = open[:len(open)-1]
			}
		}
	}
	return out
}

func (p markdownParser) inline(s string, depth int) ([]node, error) {
	if depth > maxNesting {
		return nil, errLimit
	}
	var out []piece
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			out = append(out, piece{node: node{"type": "text", "text": text.String()}})
			text.Reset()
		}
	}
	add := func(nodes ...node) {
		flush()
		for _, n := range nodes {
			out = append(out, piece{node: n})
		}
	}
	marked := func(mark node, inside string) error {
		nodes, err := p.inline(inside, depth+1)
		if err != nil {
			return err
		}
		flush()
		for _, n := range nodes {
			item := piece{node: n}
			addMark(&item, mark)
			out = append(out, item)
		}
		return nil
	}
	ends := pairs(s)
	for i := 0; i < len(s); {
		c, rest := s[i], s[i:]
		end, paired := ends[i]
		switch c {
		case '\\':
			if len(rest) > 1 && rest[1] == '\n' {
				add(node{"type": "hardBreak"})
				i += 2
				continue
			}
			if len(rest) > 1 && isPunct(rest[1]) {
				text.WriteByte(rest[1])
				i += 2
				continue
			}
		case ' ', '\n':
			spaces := len(rest) - len(strings.TrimLeft(rest, " "))
			if spaces < len(rest) && rest[spaces] == '\n' {
				if spaces > 1 {
					add(node{"type": "hardBreak"})
				} else {
					text.WriteByte(' ')
				}
				i += spaces + 1
				continue
			}
			text.WriteString(rest[:spaces])
			i += spaces
			continue
		case '&':
			if strings.HasPrefix(rest, "&#32;") {
				text.WriteByte(' ')
				i += 5
				continue
			}
		case '`':
			n := len(rest) - len(strings.TrimLeft(rest, "`"))
			if !paired {
				text.WriteString(rest[:n])
				i += n
				continue
			}
			code := strings.ReplaceAll(s[i+n:end], "\n", " ")
			if len(code) > 2 && code[0] == ' ' && code[len(code)-1] == ' ' && strings.Trim(code, " ") != "" {
				code = code[1 : len(code)-1]
			}
			add(node{"type": "text", "text": code, "marks": []any{map[string]any{"type": "code"}}})
			i = end + n
			continue
		case '<':
			if m := breakTag(rest); m > 0 {
				add(node{"type": "hardBreak"})
				i += m
				continue
			}
			if m := webLink.FindStringSubmatch(rest); m != nil {
				if err := checkLink(m[1], ""); err != nil {
					return nil, err
				}
				add(node{"type": "text", "text": m[1], "marks": []any{linkMark(m[1], "")}})
				i += len(m[0])
				continue
			}
			if m := inlineTag.FindStringSubmatch(rest); m != nil && paired {
				if err := marked(node{"type": tagMarks[m[2]]}, s[i+len(m[0]):end]); err != nil {
					return nil, err
				}
				i = end + len(m[0]) + 1
				continue
			}
		case '{':
			if m := reference.FindStringSubmatch(rest); m != nil {
				for kind, name := range referenceNames {
					if name == m[1] {
						add(node{"type": kind, "attrs": map[string]any{"id": m[2]}})
					}
				}
				i += len(m[0])
				continue
			}
			if m := badReference.FindString(rest); m != "" {
				return nil, fmt.Errorf("%s needs a lowercase UUID and }}; {{children:UUID}} must be alone on its line, and literal braces are written \\{{", m)
			}
		case '!', '[':
			open := i
			if c == '!' {
				open++
				end, paired = ends[open]
			}
			if open >= len(s) || s[open] != '[' || !paired {
				break
			}
			href, title, size := parseDestination(s[end+1:])
			if size == 0 {
				break
			}
			if c == '!' {
				return nil, errors.New("images cannot be linked by URL; upload the file with upload_attachment, then insert {{image:UUID}}")
			}
			if err := checkLink(href, title); err != nil {
				return nil, err
			}
			inside := s[open+1 : end]
			if strings.TrimSpace(inside) == "" {
				inside = escapeText(href, false, false)
			}
			if err := marked(linkMark(href, title), inside); err != nil {
				return nil, err
			}
			i = end + 1 + size
			continue
		case '*', '_', '~':
			n := len(rest) - len(strings.TrimLeft(rest, string(c)))
			if c == '~' && n != 2 {
				text.WriteString(rest[:n])
				i += n
				continue
			}
			flush()
			out = append(out, delimiter(s, i, n))
			i += n
			continue
		}
		text.WriteByte(c)
		i++
	}
	flush()
	return emphasize(out), nil
}

func breakTag(s string) int {
	for _, tag := range []string{"<br>", "<br/>", "<br />"} {
		if strings.HasPrefix(s, tag) {
			return len(tag)
		}
	}
	return 0
}

func linkMark(href, title string) map[string]any {
	attrs := map[string]any{"href": href}
	if title != "" {
		attrs["title"] = title
	}
	return map[string]any{"type": "link", "attrs": attrs}
}

func checkLink(href, title string) error {
	if !validLink(linkMark(href, title)["attrs"].(map[string]any)) {
		return errors.New("links must be complete http or https addresses without a user name")
	}
	return nil
}

// parseDestination reads "(url)" or `(url "title")` and returns its length,
// or zero if the text is not a link destination.
func parseDestination(s string) (href, title string, size int) {
	if !strings.HasPrefix(s, "(") {
		return "", "", 0
	}
	i := 1
	if strings.HasPrefix(s[i:], "<") {
		end := strings.IndexAny(s[i:], ">\n")
		if end < 0 || s[i+end] != '>' {
			return "", "", 0
		}
		href, i = s[i+1:i+end], i+end+1
	} else {
		start, depth := i, 0
		for ; i < len(s) && s[i] > ' ' && s[i] != '<'; i++ {
			if s[i] == '(' {
				depth++
			} else if s[i] == ')' {
				if depth == 0 {
					break
				}
				depth--
			}
		}
		href = s[start:i]
	}
	spaces := len(s[i:]) - len(strings.TrimLeft(s[i:], " "))
	i += spaces
	if spaces > 0 && i < len(s) && (s[i] == '"' || s[i] == '\'') {
		quote := s[i]
		var out strings.Builder
		for i++; ; i++ {
			if i >= len(s) || s[i] == '\n' {
				return "", "", 0
			}
			if s[i] == quote {
				break
			}
			if s[i] == '\\' && i+1 < len(s) && isPunct(s[i+1]) {
				i++
			}
			out.WriteByte(s[i])
		}
		title = out.String()
		i++
		i += len(s[i:]) - len(strings.TrimLeft(s[i:], " "))
	}
	if href == "" || i >= len(s) || s[i] != ')' {
		return "", "", 0
	}
	return href, title, i + 1
}

// delimiter classifies a run of * _ or ~ by its neighbours, as CommonMark does.
func delimiter(s string, i, n int) piece {
	class := func(r rune, size int) (space, punct bool) {
		return size == 0 || unicode.IsSpace(r), size > 0 && (unicode.IsPunct(r) || unicode.IsSymbol(r))
	}
	beforeSpace, beforePunct := class(utf8.DecodeLastRuneInString(s[:i]))
	afterSpace, afterPunct := class(utf8.DecodeRuneInString(s[i+n:]))
	left := !afterSpace && (!afterPunct || beforeSpace || beforePunct)
	right := !beforeSpace && (!beforePunct || afterSpace || afterPunct)
	p := piece{delim: s[i], count: n, original: n, opens: left, closes: right}
	if s[i] == '_' {
		p.opens = left && (!right || beforePunct)
		p.closes = right && (!left || afterPunct)
	}
	return p
}

func emphasize(items []piece) []node {
	type key struct {
		delim byte
		opens bool
		size  int
	}
	bottom := map[key]int{} // Nothing at or before this index can match.
	for at := range items {
		closer := &items[at]
		if !closer.closes {
			continue
		}
		k := key{closer.delim, closer.opens, closer.original % 3}
		for closer.count > 0 {
			from := -1
			for j := at - 1; j >= bottom[k]; j-- {
				o := &items[j]
				if o.delim != closer.delim || !o.opens || o.count == 0 {
					continue
				}
				if (o.closes || closer.opens) && (o.original+closer.original)%3 == 0 && (o.original%3 != 0 || closer.original%3 != 0) {
					continue
				}
				from = j
				break
			}
			if from < 0 {
				bottom[k] = at
				break
			}
			opener := &items[from]
			used, kind := 1, "italic"
			if opener.count > 1 && closer.count > 1 {
				used, kind = 2, "bold"
			}
			if closer.delim == '~' {
				kind = "strike"
			}
			for j := from + 1; j < at; j++ {
				items[j].opens, items[j].closes = false, false
				addMark(&items[j], node{"type": kind})
			}
			opener.count -= used
			closer.count -= used
		}
	}
	var out []node
	for _, item := range items {
		n := item.node
		if item.delim != 0 {
			if item.count == 0 {
				continue
			}
			n = node{"type": "text", "text": strings.Repeat(string(item.delim), item.count)}
		}
		if len(item.marks) > 0 {
			setMarks(n, append(slices.Clone(marksOf(n)), item.marks...))
		}
		out = append(out, n)
	}
	return mergeText(out)
}

var numberStart = regexp.MustCompile(`^[0-9]{1,9}[.)](?:\s|$)`)

// escapeText writes literal text so that inline and blocks read it unchanged.
func escapeText(s string, lineStart, last bool) string {
	var out strings.Builder
	number := -1
	if lineStart && numberStart.MatchString(s) {
		number = strings.IndexAny(s, ".)")
	}
	at := func(i int) byte {
		if i < 0 || i >= len(s) {
			return 0
		}
		return s[i]
	}
	word := func(c byte) bool { return c >= 0x80 || c > ' ' && !isPunct(c) }
	for i := 0; i < len(s); i++ {
		c, next := s[i], at(i+1)
		if c == ' ' && (i == 0 && lineStart || i == len(s)-1 && last) {
			out.WriteString("&#32;")
			continue
		}
		var escape bool
		switch c {
		case '\\', '`', '*', '[', ']':
			escape = true
		case '_':
			escape = !word(at(i-1)) || !word(next)
		case '~':
			escape = next == '~' || at(i-1) == '~' || i == 0 || next == 0
		case '<':
			escape = next == '/' || next == '!' || next == 0 || word(next)
		case '{':
			escape = next == '{' || next == 0 || at(i-1) == '{'
		case '!':
			escape = next == '[' || next == 0
		case '&':
			escape = strings.HasPrefix(s[i:], "&#32;")
		case '>', '-', '+', '=':
			escape = lineStart && i == 0
		case '#':
			escape = lineStart && i == 0 || strings.Trim(s[i:], "#") == ""
		case '.', ')':
			escape = i == number
		}
		if escape {
			out.WriteByte('\\')
		}
		out.WriteByte(c)
	}
	return out.String()
}
