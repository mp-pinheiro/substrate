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
	active, fold bool
	end          string
	indent       int
}

type markdownScanner struct {
	lines        []string
	checker      checker
	result       FileScan
	pending      []string
	start        int
	list         []int
	blank        bool
	indented     bool
	table        bool
	listLabel    bool
	comment      bool
	commentBlock bool
	code         fence
	html         htmlBlock
	quoteLazy    bool
	quotedCode   fence
}

var (
	atxHeading = regexp.MustCompile(`^#{1,6}(?:[ \t]+|$)`)
	closingATX = regexp.MustCompile(`(?:^|[ \t]+)#+[ \t]*$`)
	reference  = regexp.MustCompile(`^\[(?:[^\[\]\\]|\\.)+\]:`)
	htmlStart  = regexp.MustCompile(`^</?([A-Za-z][A-Za-z0-9-]*)(?:[ \t/>]|$)`)
	htmlDecl   = regexp.MustCompile(`^<![A-Za-z]`)
	htmlBlocks = " address article aside base basefont blockquote body caption center col colgroup dd details dialog dir div dl dt fieldset figcaption figure footer form frame frameset h1 h2 h3 h4 h5 h6 head header hr html iframe legend li link main menu menuitem nav noframes ol optgroup option p param search section summary table tbody td tfoot th thead title tr track ul wbr "
)

func ScanMarkdown(name string, content []byte, cfg *config.Config) FileScan {
	s := markdownScanner{
		lines:   strings.Split(strings.TrimPrefix(string(content), "\ufeff"), "\n"),
		checker: newChecker(Document, cfg),
		result:  FileScan{Name: name},
		blank:   true,
	}
	for line := frontMatterEnd(s.lines); line < len(s.lines); line++ {
		line = s.scanLine(line)
	}
	s.flush(paragraph)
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
	if s.comment {
		s.appendLine(raw, line)
		if !s.comment && s.commentBlock {
			s.flush(paragraph)
		}
		return line
	}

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
				s.html = htmlBlock{}
			}
			s.blank = body == ""
			return line
		}
		s.html = htmlBlock{}
	}
	if body == "" {
		s.flush(paragraph)
		s.blank, s.table, s.quoteLazy = true, false, false
		s.quotedCode = fence{}
		return line
	}

	for len(s.list) > 0 && col < s.list[len(s.list)-1] {
		s.list = s.list[:len(s.list)-1]
	}
	base := 0
	if len(s.list) > 0 {
		base = s.list[len(s.list)-1]
	}
	if col >= 4 && base == 0 && (s.blank || s.indented) {
		s.flush(paragraph)
		s.indented, s.blank, s.table = true, false, false
		return line
	}
	s.indented = false
	if s.skipQuote(body, col-base) {
		s.flush(paragraph)
		s.blank, s.table = false, false
		return line
	}

	listItem := false
	for col-base <= 3 && !isThematic(body) {
		width, ok := listWidth(body)
		if !ok {
			break
		}
		lead, nextCol := indentation(body[width:], col+width)
		base = col + width + 1
		if lead > 0 && nextCol-col-width <= 4 {
			base = nextCol
		}
		s.list = append(s.list, base)
		body, col = body[width+lead:], nextCol
		if col < base {
			col = base
		}
		listItem = true
	}
	if listItem {
		s.flush(paragraph)
		s.table = false
		body = taskBody(body)
		if s.skipQuote(body, col-base) {
			s.blank = false
			return line
		}
	}

	if col-base <= 3 {
		if f := fenceAt(body); f.opens(body) {
			s.flush(paragraph)
			f.indent = base
			s.code = f
			s.blank, s.table = false, false
			return line
		}
		if label := atxHeading.FindStringIndex(body); label != nil {
			s.flush(paragraph)
			s.emit(heading, line, closingATX.ReplaceAllString(body[label[1]:], ""))
			s.blank, s.table = false, false
			return line
		}
		if len(s.pending) > 0 && isSetext(body) {
			s.flush(heading)
			s.blank, s.table = false, false
			return line
		}
		if isThematic(body) {
			s.flush(paragraph)
			if line > 0 && strings.TrimSpace(s.lines[line-1]) == "" && isSolidThematic(body) {
				s.emit(thematicBreak, line, strings.TrimRight(body, " \t"))
			}
			s.blank, s.table = false, false
			return line
		}
		if h := htmlBlockAt(body, len(s.pending) == 0); h.active {
			s.flush(paragraph)
			if !h.closes(body) {
				h.indent = base
				s.html = h
			}
			s.blank, s.table = false, false
			return line
		}
		if len(s.pending) == 0 && !s.table {
			if last := referenceEnd(s.lines, line, body); last >= line {
				s.blank = false
				return last
			}
		}
	}

	if len(s.pending) == 1 && isTableDelimiter(body, s.pending[0]) {
		s.flush(tableRow)
		s.blank, s.table = false, true
		return line
	}
	if s.table {
		s.emit(tableRow, line, body)
		return line
	}
	if strings.HasPrefix(body, "<!--") {
		s.flush(paragraph)
		s.commentBlock = true
	}
	if listItem {
		s.listLabel = true
	}
	s.appendLine(body, line)
	if s.commentBlock && !s.comment {
		s.flush(paragraph)
	}
	s.blank = body == ""
	return line
}

func (s *markdownScanner) flush(kind blockKind) {
	if len(s.pending) > 0 {
		if kind == paragraph && s.listLabel {
			kind = listParagraph
		}
		s.emit(kind, s.start, strings.Join(s.pending, "\n"))
		s.pending = s.pending[:0]
	}
	s.commentBlock = false
	s.listLabel = false
}

func (s *markdownScanner) appendLine(body string, line int) {
	if len(s.pending) == 0 {
		s.start = line
	}
	s.pending = append(s.pending, body)
	open := strings.LastIndex(body, "<!--")
	close := strings.LastIndex(body, "-->")
	if open <= close {
		if close >= 0 {
			s.comment = false
		}
		return
	}

	text := strings.Join(s.pending, "\n")
	preview := s.lines[line+1:]
	n := 0
	for n < len(preview) && !interruptsParagraph(preview[n]) {
		n++
	}
	end := len(text)
	if n > 0 {
		text += "\n" + strings.Join(preview[:n], "\n")
	}
	s.comment = false
	for _, span := range stripInline(text, true).multilineComments {
		if span.start < end && span.end > end {
			s.comment = true
			break
		}
	}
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
		isThematic(body) || htmlBlockAt(body, false).active || strings.HasPrefix(body, "<!--") {
		return true
	}
	_, item := listWidth(body)
	return item
}

func (s *markdownScanner) skipQuote(text string, indent int) bool {
	if indent <= 3 && strings.HasPrefix(text, ">") {
		body := strings.TrimLeft(text, "> \t")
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
	if s.quoteLazy && !interruptsParagraph(text) {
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
				return htmlBlock{active: true, fold: true, end: "</" + tag + ">"}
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
	if h.end == "" {
		return text == ""
	}
	if h.fold {
		text = strings.ToLower(text)
	}
	return strings.Contains(text, h.end)
}

func referenceEnd(lines []string, line int, body string) int {
	loc := reference.FindStringIndex(body)
	if loc == nil {
		return -1
	}
	text := strings.Trim(body[loc[1]:], " \t\r")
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

func isTableDelimiter(line, header string) bool {
	if !strings.ContainsRune(line, '|') && !strings.ContainsRune(header, '|') {
		return false
	}
	cells := tableCells(line)
	for _, cell := range cells {
		text := strings.TrimSpace(line[cell.start:cell.end])
		text = strings.TrimSuffix(strings.TrimPrefix(text, ":"), ":")
		if text == "" || text[0] != '-' || sameRun(text, 0) != len(text) {
			return false
		}
	}
	return len(cells) != 0 && len(cells) == len(tableCells(stripInline(header, true).text))
}
