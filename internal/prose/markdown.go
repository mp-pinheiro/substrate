package prose

import (
	"regexp"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
)

type blockKind int

const (
	paragraph blockKind = iota
	listParagraph
	heading
	tableRow
	thematicBreak
)

type fence struct {
	char         byte
	size, indent int
}

func fenceAt(text string) fence {
	if text == "" || text[0] != '`' && text[0] != '~' {
		return fence{}
	}
	n := sameRun(text, 0)
	if n < 3 {
		return fence{}
	}
	return fence{char: text[0], size: n}
}

func (f fence) opens(text string) bool {
	return f.size != 0 && (f.char != '`' || !strings.ContainsRune(text[f.size:], '`'))
}

func (f fence) closes(text string) bool {
	candidate := fenceAt(text)
	return candidate.char == f.char && candidate.size >= f.size && strings.TrimSpace(text[candidate.size:]) == ""
}

type htmlBlock struct {
	active, rawText bool
	end             string
	indent          int
}

type markdownBlock struct {
	kind    blockKind
	line    int
	raw     string
	columns int
}

type markdownScanner struct {
	lines      []string
	checker    checker
	result     FileScan
	blocks     []markdownBlock
	references map[string]struct{}
	pending    []string
	start      int
	containers []int
	table      int
	listLabel  bool
	refRun     bool
	code       fence
	html       htmlBlock
	quoteLazy  bool
	quotedCode fence
}

var (
	atxHeading = regexp.MustCompile(`^#{1,6}(?:[ \t]+|$)`)
	closingATX = regexp.MustCompile(`(?:^|[ \t]+)#+[ \t]*$`)
	reference  = regexp.MustCompile(`^\[(?:[^\[\]\\]|\\.)+\]:`)
	footnote   = regexp.MustCompile(`^\[\^(?:[^ \t\r\n\[\]\\]|\\[^ \t\r\n])+\]:`)
	htmlStart  = regexp.MustCompile(`^</?([A-Za-z][A-Za-z0-9-]*)(?:[ \t/>]|$)`)
	htmlDecl   = regexp.MustCompile(`^<![A-Za-z]`)
	rawHTMLEnd = regexp.MustCompile(`(?i)</(?:script|pre|style|textarea)>`)
	htmlBlocks = " address article aside base basefont blockquote body caption center col colgroup dd details dialog dir div dl dt fieldset figcaption figure footer form frame frameset h1 h2 h3 h4 h5 h6 head header hr html iframe legend li link main menu menuitem nav noframes ol optgroup option p param search section summary table tbody td tfoot th thead title tr track ul wbr "
)

func ScanMarkdown(name string, content []byte, cfg *config.Config) FileScan {
	s := markdownScanner{
		lines:   strings.Split(strings.TrimPrefix(string(content), "\ufeff"), "\n"),
		checker: newChecker(Document, cfg),
		result:  FileScan{Name: name},
	}
	for line := frontMatterEnd(s.lines); line < len(s.lines); line++ {
		line = s.scanLine(line)
	}
	s.flush(paragraph)
	for _, block := range s.blocks {
		s.emit(block)
	}
	return s.result
}

func frontMatterEnd(lines []string) int {
	if strings.TrimRight(lines[0], " \t\r") != "---" {
		return 0
	}
	for i, line := range lines[1:] {
		switch strings.TrimRight(line, " \t\r") {
		case "---", "...":
			return i + 2
		}
	}
	return 0
}

func (s *markdownScanner) scanLine(line int) int {
	raw := strings.TrimSuffix(s.lines[line], "\r")
	pad, col := indentation(raw, 0)
	body := raw[pad:]
	if s.code.size != 0 {
		if body == "" || col >= s.code.indent {
			if col-s.code.indent <= 3 && s.code.closes(body) {
				s.code = fence{}
			}
			return line
		}
		s.code = fence{}
	}
	if s.html.active {
		if body == "" || col >= s.html.indent {
			if s.html.closes(body) {
				if s.html.end == "-->" {
					_, tail, _ := strings.Cut(body, "-->")
					if tail != "" {
						s.addBlock(paragraph, line, tail)
					}
				}
				s.html = htmlBlock{}
			}
			return line
		}
		s.html = htmlBlock{}
	}
	if body == "" {
		s.flush(paragraph)
		s.table, s.quoteLazy, s.quotedCode = 0, false, fence{}
		return line
	}

	depth := len(s.containers)
	for depth > 0 && col < s.containers[depth-1] {
		depth--
	}
	base := 0
	if depth > 0 {
		base = s.containers[depth-1]
	}
	if depth < len(s.containers) {
		if (len(s.pending) > 0 || s.quoteLazy) && (col-base >= 4 || !interruptsParagraph(body)) {
			if !s.quoteLazy {
				s.appendLine(body, line)
			}
			return line
		}
		s.flush(paragraph)
		s.containers, s.table = s.containers[:depth], 0
	}
	if col-base >= 4 && len(s.pending) == 0 && !s.quoteLazy && !s.refRun {
		s.table = 0
		return line
	}
	if s.skipQuote(body, col-base) {
		s.flush(paragraph)
		s.table = 0
		return line
	}

	item, listItem := false, false
	for col-base <= 3 && !isThematic(body) {
		if loc := footnote.FindStringIndex(body); loc != nil {
			base += 4
			col = base
			s.containers = append(s.containers, base)
			body = strings.TrimLeft(body[loc[1]:], " \t")
			item, listItem = true, false
			continue
		}
		width, ok := listWidth(body)
		if !ok {
			break
		}
		lead, nextCol := indentation(body[width:], col+width)
		base = col + width + 1
		if lead > 0 && nextCol-col-width <= 4 {
			base = nextCol
		}
		s.containers = append(s.containers, base)
		body, col = body[width+lead:], max(base, nextCol)
		item, listItem = true, true
	}
	if item {
		s.flush(paragraph)
		s.table = 0
		if body == "" || col-base >= 4 {
			return line
		}
		if listItem {
			body = taskBody(body)
		}
		if s.skipQuote(body, col-base) {
			return line
		}
	}

	if col-base <= 3 {
		if f := fenceAt(body); f.opens(body) {
			s.flush(paragraph)
			f.indent = base
			s.code, s.table = f, 0
			return line
		}
		if label := atxHeading.FindStringIndex(body); label != nil {
			s.flush(paragraph)
			s.addBlock(heading, line, closingATX.ReplaceAllString(body[label[1]:], ""))
			s.table = 0
			return line
		}
		if len(s.pending) > 0 && isSetext(body) {
			s.flush(heading)
			s.table = 0
			return line
		}
		if isThematic(body) {
			s.flush(paragraph)
			if line > 0 && strings.TrimSpace(s.lines[line-1]) == "" && isSolidThematic(body) {
				s.addBlock(thematicBreak, line, strings.TrimRight(body, " \t"))
			}
			s.table = 0
			return line
		}
		if h := htmlBlockAt(body, len(s.pending) == 0 && !s.refRun); h.active {
			s.flush(paragraph)
			if !h.closes(body) {
				h.indent = base
				s.html = h
			} else if h.end == "-->" {
				s.addBlock(paragraph, line, body)
			}
			s.table = 0
			return line
		}
		if len(s.pending) == 0 && s.table == 0 {
			if loc := reference.FindStringIndex(body); loc != nil {
				label := referenceKey(body[1 : loc[1]-2])
				if label != "" {
					if last := referenceEnd(s.lines, line, body[loc[1]:]); last >= line {
						if s.references == nil {
							s.references = make(map[string]struct{})
						}
						s.references[label] = struct{}{}
						s.refRun = true
						return last
					}
				}
			}
		}
		if len(s.pending) == 1 {
			if columns := tableColumns(body, s.pending[0]); columns != 0 {
				s.table = columns
				s.flush(tableRow)
				return line
			}
		}
	}
	if s.table != 0 {
		s.addBlock(tableRow, line, body)
		return line
	}
	if listItem {
		s.listLabel = true
	}
	s.appendLine(body, line)
	return line
}

func (s *markdownScanner) flush(kind blockKind) {
	if len(s.pending) > 0 {
		if kind == paragraph && s.listLabel {
			kind = listParagraph
		}
		text := s.pending[0]
		if len(s.pending) > 1 {
			text = strings.Join(s.pending, "\n")
		}
		s.addBlock(kind, s.start, text)
		s.pending = s.pending[:0]
	}
	s.listLabel, s.refRun = false, false
}

func (s *markdownScanner) appendLine(body string, line int) {
	if len(s.pending) == 0 {
		s.start = line
	}
	s.pending = append(s.pending, body)
}

func (s *markdownScanner) addBlock(kind blockKind, line int, raw string) {
	block := markdownBlock{kind: kind, line: line, raw: raw, columns: s.table}
	if len(s.blocks) == 0 && !strings.ContainsRune(raw, '[') {
		s.emit(block)
		return
	}
	s.blocks = append(s.blocks, block)
}

func indentation(text string, col int) (int, int) {
	for i := range len(text) {
		switch text[i] {
		case ' ':
			col++
		case '\t':
			col += 4 - col%4
		default:
			return i, col
		}
	}
	return len(text), col
}

func listWidth(text string) (int, bool) {
	if text == "" {
		return 0, false
	}
	i := 1
	if strings.IndexByte("-*+", text[0]) < 0 {
		i = 0
		for i < len(text) && i < 9 && text[i] >= '0' && text[i] <= '9' {
			i++
		}
		if i == 0 || i == len(text) || text[i] != '.' && text[i] != ')' {
			return 0, false
		}
		i++
	}
	return i, i == len(text) || text[i] == ' ' || text[i] == '\t'
}

func taskBody(text string) string {
	if len(text) >= 4 && text[0] == '[' && strings.IndexByte(" xX", text[1]) >= 0 && text[2] == ']' && (text[3] == ' ' || text[3] == '\t') {
		return strings.TrimLeft(text[4:], " \t")
	}
	return text
}

func interruptsParagraph(raw string) bool {
	body := strings.Trim(raw, " \t\r")
	if body == "" || body[0] == '>' || atxHeading.MatchString(body) || fenceAt(body).opens(body) ||
		isThematic(body) || htmlBlockAt(body, false).active || footnote.MatchString(body) {
		return true
	}
	_, item := listWidth(body)
	return item
}

func (s *markdownScanner) skipQuote(text string, indent int) bool {
	if indent <= 3 && strings.HasPrefix(text, ">") {
		body := strings.TrimLeft(text, "> \t")
		for !isThematic(body) {
			width, ok := listWidth(body)
			if !ok {
				break
			}
			body = strings.TrimLeft(body[width:], " \t")
		}
		if s.quotedCode.size != 0 {
			if s.quotedCode.closes(body) {
				s.quotedCode = fence{}
			}
			s.quoteLazy = false
		} else if f := fenceAt(body); f.opens(body) {
			s.quotedCode, s.quoteLazy = f, false
		} else {
			s.quoteLazy = !interruptsParagraph(body)
		}
		return true
	}
	if s.quoteLazy && (indent >= 4 || !interruptsParagraph(text)) {
		return true
	}
	s.quoteLazy = false
	s.quotedCode = fence{}
	return false
}

func isSetext(text string) bool {
	text = strings.TrimRight(text, " \t")
	return text != "" && (text[0] == '=' || text[0] == '-') && sameRun(text, 0) == len(text)
}

func isThematic(text string) bool {
	if text == "" || strings.IndexByte("-*_", text[0]) < 0 {
		return false
	}
	count := 0
	for i := range len(text) {
		if text[i] == text[0] {
			count++
		} else if text[i] != ' ' && text[i] != '\t' {
			return false
		}
	}
	return count >= 3
}

func isSolidThematic(text string) bool {
	text = strings.TrimRight(text, " \t")
	return len(text) >= 3 && strings.IndexByte("-*_", text[0]) >= 0 && sameRun(text, 0) == len(text)
}

func htmlBlockAt(text string, startsBlock bool) htmlBlock {
	switch {
	case strings.HasPrefix(text, "<!--"):
		return htmlBlock{active: true, end: "-->"}
	case strings.HasPrefix(text, "<![CDATA["):
		return htmlBlock{active: true, end: "]]>"}
	case strings.HasPrefix(text, "<?"):
		return htmlBlock{active: true, end: "?>"}
	case htmlDecl.MatchString(text):
		return htmlBlock{active: true, end: ">"}
	}
	if parts := htmlStart.FindStringSubmatchIndex(text); parts != nil {
		tag := strings.ToLower(text[parts[2]:parts[3]])
		switch tag {
		case "script", "pre", "style", "textarea":
			if text[1] != '/' {
				return htmlBlock{active: true, rawText: true}
			}
		}
		if strings.Contains(htmlBlocks, " "+tag+" ") {
			return htmlBlock{active: true}
		}
		if startsBlock {
			if loc := htmlTag.FindStringIndex(text); loc != nil && strings.TrimSpace(text[loc[1]:]) == "" {
				return htmlBlock{active: true}
			}
		}
	}
	return htmlBlock{}
}

func (h htmlBlock) closes(text string) bool {
	if h.rawText {
		return rawHTMLEnd.MatchString(text)
	}
	if h.end == "" {
		return text == ""
	}
	return strings.Contains(text, h.end)
}

func referenceEnd(lines []string, line int, body string) int {
	text := strings.Trim(body, " \t\r")
	last := line
	if text == "" && last+1 < len(lines) {
		last++
		text = strings.Trim(lines[last], " \t\r")
	}
	end := destinationEnd(text, 0)
	if end < 0 {
		return -1
	}
	at := linkSpace(text, end)
	if at < len(text) {
		if at == end {
			return -1
		}
		return referenceTitleEnd(lines, last, text[at:])
	}
	if last+1 < len(lines) {
		if title := referenceTitleEnd(lines, last+1, strings.Trim(lines[last+1], " \t\r")); title >= 0 {
			return title
		}
	}
	return last
}

func referenceTitleEnd(lines []string, line int, text string) int {
	if text == "" || strings.IndexByte("\"'(", text[0]) < 0 {
		return -1
	}
	for {
		if end := linkTitleEnd(text, 0); end >= 0 {
			if strings.TrimSpace(text[end:]) == "" {
				return line
			}
			return -1
		}
		line++
		if line >= len(lines) || strings.TrimSpace(lines[line]) == "" {
			return -1
		}
		text += "\n" + lines[line]
	}
}

func tableCells(text string) []textRange {
	var cells []textRange
	start := 0
	for i := range len(text) {
		if text[i] != '|' || escaped(text, i) {
			continue
		}
		if start != 0 || strings.TrimSpace(text[:i]) != "" {
			cells = append(cells, textRange{start, i})
		}
		start = i + 1
	}
	if len(cells) == 0 && start == 0 || strings.TrimSpace(text[start:]) != "" {
		cells = append(cells, textRange{start, len(text)})
	}
	return cells
}

func tableColumns(line, header string) int {
	if !strings.ContainsRune(line, '|') && !strings.ContainsRune(header, '|') {
		return 0
	}
	cells := tableCells(line)
	for _, cell := range cells {
		text := strings.TrimSpace(line[cell.start:cell.end])
		text = strings.TrimSuffix(strings.TrimPrefix(text, ":"), ":")
		if text == "" || text[0] != '-' || sameRun(text, 0) != len(text) {
			return 0
		}
	}
	if len(cells) == len(tableCells(header)) {
		return len(cells)
	}
	return 0
}
