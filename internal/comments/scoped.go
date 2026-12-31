package comments

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
)

type scopedState struct {
	scanner     *Scanner
	name        string
	entry       config.LangEntry
	bundle      *regexBundle
	lines, code []string
	python      bool
	shell       bool
	inline      scanState
	codeRun     int
	codeStart   int
	codeSpan    int
}

func (s *Scanner) scanScoped(name string, entry config.LangEntry, source string, matches []sgMatch, bundle *regexBundle, inventory bool, without int, generated bool) FileScan {
	result := FileScan{Name: name}
	if entry.Mode == "ast" && len(matches) == 0 && !lexesShell(name, source, entry) {
		return result
	}
	lines := splitSourceLines(source)
	directivesOnly := s.cfg.Directives()
	allowDocs := directivesOnly && s.cfg.DocCommentsAllowed()
	spans, code := extractSourceComments(name, source, lines, entry, matches, allowDocs)
	if len(spans) == 0 {
		return result
	}
	st := scopedState{
		scanner: s, name: name, entry: entry, bundle: bundle, lines: lines, code: code,
		python: entry.ASTLang == "python" || filepath.Ext(name) == ".py",
		shell:  shellSourceFile(name, entry),
	}
	var directives directiveScan
	if !generated {
		directives = newDirectiveScan(name, entry, source, lines, code, spans, allowDocs)
	}
	if inventory {
		result.lines = lines
		result.Spans = make([]Span, 0, len(spans))
	}

	next := 0
	for i, span := range spans {
		if next < span.start-1 {
			st.breakRuns()
			for _, line := range code[next : span.start-1] {
				st.seeCode(line)
			}
		}
		next = max(next, span.end())
		if without >= span.start && without <= span.end() {
			line := &span.lines[without-span.start]
			line.raw = stripCommentMarker(line.raw)
			line.body = stripCommentMarker(line.body)
			if span.pythonDoc {
				span.literal = removeMarkerOnLine(span.literal, without-span.start)
			}
		}
		var doc DocSpan
		if allowDocs && directives.goKind(span.start)&goTopLevelDoc != 0 && span.lines[0].full {
			span.doc = true
		}
		if span.doc {
			doc = span.docSpan(name, entry.ASTLang, code)
			if span.pythonDoc {
				span.setPythonDocBodies(doc)
			}
			if inventory {
				result.Docs = append(result.Docs, doc)
			}
		}
		var exempt []bool
		var tails []string
		if generated {
			exempt = markDirectiveLines(nil, len(span.lines), 0, len(span.lines)-1)
		} else {
			exempt = directives.exemptions(span, directivesOnly)
			if !directivesOnly {
				exempt, tails = directives.intentDirectiveTails(span, exempt)
			}
		}
		if inventory {
			result.Spans = append(result.Spans, span.inventory(exempt))
			for i, line := range span.lines {
				result.Markers = appendMarkerUses(result.Markers, span.start+i, line.raw)
			}
		}
		if generated {
			continue
		}

		if span.doc {
			result.Findings = st.checkDoc(result.Findings, span, i+1, doc, exempt)
		} else if directivesOnly {
			result.Findings = st.checkAuthored(result.Findings, span, i+1, exempt)
		} else {
			result.Findings = st.checkInline(result.Findings, span, i+1, exempt, tails)
			continue
		}
		st.breakRuns()
		for _, line := range code[span.start-1 : span.end()] {
			st.seeCode(line)
		}
	}
	sort.SliceStable(result.Findings, func(i, j int) bool { return result.Findings[i].Line < result.Findings[j].Line })
	return result
}

func (c sourceComment) setPythonDocBodies(doc DocSpan) {
	text := doc.Text
	for i := range c.lines {
		c.lines[i].body = ""
		if c.start+i >= doc.TextLine {
			c.lines[i].body, text, _ = strings.Cut(text, "\n")
		}
	}
}

func (c sourceComment) inventory(exempt []bool) Span {
	lines := make([]string, len(c.lines))
	normalized := make([]string, len(c.lines))
	for i, line := range c.lines {
		lines[i] = line.raw
		normalized[i] = normalizeCommentText(line.body)
	}
	return Span{Start: c.start, End: c.end(), Identity: strings.Join(lines, "\n"), Lines: lines, Doc: c.doc, normalized: normalized, exempt: exempt}
}

func (st *scopedState) finding(line, span int, rule, text string) Finding {
	return Finding{Name: st.name, Line: line, Rule: rule, Text: text, Mode: st.scanner.cfg.CommentRuleMode(rule), span: span}
}

func (st *scopedState) seeCode(line string) {
	if hasNonSpace(line) {
		st.inline.codeSeen = true
		st.inline.lastCodeWasFuncdef = funcdefRegex.MatchString(line)
	}
}

func (st *scopedState) breakRuns() {
	st.inline.proseRun = 0
	st.inline.prevFullline = false
	st.codeRun = 0
}

func shellSourceFile(name string, entry config.LangEntry) bool {
	ext := filepath.Ext(name)
	return entry.ASTLang == "bash" || entry.Profile == "shell" || strings.HasPrefix(ext, ".zsh") || ext == ".sh" || ext == ".bash"
}

func (st *scopedState) checkAuthored(out []Finding, span sourceComment, index int, exempt []bool) []Finding {
	if row := authoredRow(span, exempt); row >= 0 {
		n := span.start + row
		f := st.finding(n, index, config.RuleAuthored, st.lines[n-1])
		f.endLine = span.end()
		out = append(out, f)
	}
	return out
}

func authoredRow(span sourceComment, exempt []bool) int {
	for i, line := range span.lines {
		if strings.TrimSpace(line.body) != "" && (exempt == nil || !exempt[i]) {
			return i
		}
	}
	if exempt == nil {
		return 0
	}
	return -1
}

func (st *scopedState) checkDoc(out []Finding, span sourceComment, index int, doc DocSpan, exempt []bool) []Finding {
	directives := st.scanner.cfg.Directives()
	if directives && !st.scanner.cfg.DocCommentsAllowed() {
		return st.checkAuthored(out, span, index, exempt)
	}
	if doc.Text == "" || authoredRow(span, exempt) == -1 {
		return out
	}
	if !directives && !exemptLine(exempt, doc.TextLine-span.start) && docRestatesName(doc) {
		out = append(out, st.finding(doc.TextLine, index, "doc-restates-name", docExcerpt(doc, span)))
	}
	if st.scanner.DocCheck != nil {
		for _, finding := range st.scanner.DocCheck(doc) {
			if finding.Name == "" {
				finding.Name = st.name
			}
			if finding.Line == 0 {
				finding.Line = doc.TextLine
			}
			if finding.Line >= span.start && finding.Line <= span.end() && exemptLine(exempt, finding.Line-span.start) {
				continue
			}
			finding.span = index
			out = append(out, finding)
		}
	}
	return out
}

func docExcerpt(doc DocSpan, span sourceComment) string {
	if doc.Text == "" {
		return span.lines[0].raw
	}
	first, _, _ := strings.Cut(doc.Text, "\n")
	return first
}

func (st *scopedState) checkInline(out []Finding, span sourceComment, index int, exempt []bool, tails []string) []Finding {
	var blockText string
	blockFirst := 0
	if span.block {
		var text strings.Builder
		for i, line := range span.lines {
			if tails != nil && tails[i] != "" {
				line.body = tails[i]
			}
			if line.body != "" && !exemptLine(exempt, i) && !st.hasAllowTag(line.body) {
				if text.Len() == 0 {
					blockFirst = i
				} else {
					text.WriteByte(' ')
				}
				text.WriteString(line.body)
			}
		}
		blockText = text.String()
	}

	for i, line := range span.lines {
		n := span.start + i
		st.seeCode(st.code[n-1])
		fromBlock := span.block || span.bareString
		if tails != nil && tails[i] != "" {
			line.body = tails[i]
			fromBlock = true
		}
		exempted := exemptLine(exempt, i)
		if st.hasAllowTag(line.body) || exempted && (scopedMarkerExempts(line) || legacyRemovalNote(line.body)) {
			st.breakRuns()
			st.inline.prevFullline = true
			continue
		}
		if exempted {
			if !line.full {
				st.breakRuns()
			} else if st.inline.proseRun != 0 && st.inline.proseLast == n-1 {
				st.inline.proseLast = n
			}
			continue
		}
		comment := line.raw
		if fromBlock {
			comment = line.body
		}
		text := st.lines[n-1]
		if comment != "" {
			if f, ok := classify(st.name, n, text, comment, fromBlock, st.entry.Markers, st.bundle, line.full, st.inline.prevFullline, st.scanner.cfg, line.body); ok {
				f.span = index
				out = append(out, f)
			}
		}
		out = updateProseRun(&st.inline, out, st.name, n, line.full, comment, index)
		st.inline.prevFullline = line.full

		var next string
		if i+1 < len(span.lines) {
			next = span.lines[i+1].body
			if tails != nil && tails[i+1] != "" {
				next = tails[i+1]
			}
		}
		if answerPreamble(line.body, next) {
			out = append(out, st.finding(n, index, "chat-residue", "[answer-preamble] "+text))
		} else if isChatResidue(line.body) {
			out = append(out, st.finding(n, index, "chat-residue", text))
		}
		if isChangeNote(line.body) {
			out = append(out, st.finding(n, index, "change-note", text))
		}
		if hasEmoji(line.body) {
			out = append(out, st.finding(n, index, "emoji", text))
		}
		if !span.block || i == blockFirst {
			candidate := line.body
			if span.block {
				candidate = blockText
			}
			if op, object := templateObject(candidate); op != "" && restatesTemplate(op, object, span, st.code, st.python, st.shell) {
				out = append(out, st.finding(n, index, "restates-template", text))
			}
		}
		if line.full && looksLikeCode(line.body) {
			st.codeRun++
			switch st.codeRun {
			case 1:
				st.codeStart, st.codeSpan = n, index
			case 2:
				f := st.finding(st.codeStart, st.codeSpan, "commented-out-code", st.lines[st.codeStart-1])
				f.endLine = n
				out = append(out, f)
			}
		} else {
			st.codeRun = 0
		}
	}
	return out
}

func exemptLine(exempt []bool, row int) bool {
	return exempt != nil && exempt[row]
}

func (st *scopedState) hasAllowTag(body string) bool {
	if st.scanner.cfg != nil {
		for _, tag := range st.scanner.cfg.CommentTags {
			if tag != "" && strings.HasPrefix(body, tag) {
				return true
			}
		}
	}
	return false
}

func stripCommentMarker(text string) string {
	return strings.TrimSpace(markerRe.ReplaceAllStringFunc(text, removeCommentMarker))
}
