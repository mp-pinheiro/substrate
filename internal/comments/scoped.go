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
	codeID      string
}

func (s *Scanner) scanScoped(name string, entry config.LangEntry, source string, matches []sgMatch, bundle *regexBundle, inventory bool, without int) FileScan {
	result := FileScan{Name: name}
	if entry.Mode == "ast" && len(matches) == 0 {
		return result
	}
	lines := splitSourceLines(source)
	spans, code := extractSourceComments(name, source, lines, entry, matches)
	ext := filepath.Ext(name)
	st := scopedState{
		scanner: s, name: name, entry: entry, bundle: bundle, lines: lines, code: code,
		python: entry.ASTLang == "python" || ext == ".py",
		shell:  shellSourceFile(name, entry),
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
		if inventory {
			result.Spans = append(result.Spans, span.inventory())
			for i, line := range span.lines {
				for range commentMarkerCount(line.raw) {
					result.Markers = append(result.Markers, MarkerUse{Line: span.start + i, Text: line.raw})
				}
			}
		}

		if span.doc {
			doc := span.docSpan(name, entry.ASTLang, code)
			if inventory {
				result.Docs = append(result.Docs, doc)
			}
			result.Findings = st.checkDoc(result.Findings, span, i+1, doc)
		} else if s.cfg.Directives() {
			header := !st.inline.codeSeen && !hasNonSpace(span.before)
			if !span.allowComment() {
				if n := authoredLine(span, code, header, st.python); n != 0 {
					result.Findings = append(result.Findings, st.finding(n, i+1, config.RuleAuthored, lines[n-1], span.identity()))
				}
			}
		} else {
			result.Findings = st.checkInline(result.Findings, span, i+1)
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

func (c sourceComment) allowComment() bool {
	for _, line := range c.lines {
		if commentMarkerCount(line.raw) > 0 {
			return true
		}
	}
	return false
}

func (c sourceComment) identity() string {
	if len(c.lines) == 1 {
		return c.lines[0].raw
	}
	var text strings.Builder
	for i, line := range c.lines {
		if i > 0 {
			text.WriteByte('\n')
		}
		text.WriteString(line.raw)
	}
	return text.String()
}

func (c sourceComment) inventory() Span {
	lines := make([]string, len(c.lines))
	for i, line := range c.lines {
		lines[i] = line.raw
	}
	return Span{Start: c.start, End: c.end(), Identity: strings.Join(lines, "\n"), Lines: lines, Doc: c.doc}
}

func (st *scopedState) finding(line, span int, rule, text, identity string) Finding {
	return Finding{Name: st.name, Line: line, Rule: rule, Text: text, Mode: st.scanner.cfg.CommentRuleMode(rule), identity: identity, span: span}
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

func (st *scopedState) checkDoc(out []Finding, span sourceComment, index int, doc DocSpan) []Finding {
	if span.allowComment() || !span.pythonDoc && (onlyDocMarkers(span) || onlyTypeTags(span)) {
		return out
	}
	if st.scanner.cfg.Directives() {
		if !st.scanner.cfg.DocCommentsAllowed() {
			out = append(out, st.finding(doc.Start, index, config.RuleAuthored, docExcerpt(doc, span), span.identity()))
		}
		return out
	}
	if docRestatesName(doc) {
		out = append(out, st.finding(doc.Start, index, "doc-restates-name", docExcerpt(doc, span), span.identity()))
	}
	if st.scanner.DocCheck != nil {
		for _, finding := range st.scanner.DocCheck(doc) {
			if finding.Name == "" {
				finding.Name = st.name
			}
			if finding.Line == 0 {
				finding.Line = doc.Start
			}
			finding.span = index
			finding.identity = span.identity()
			out = append(out, finding)
		}
	}
	return out
}

func onlyDocMarkers(span sourceComment) bool {
	hasMarker := false
	for _, line := range span.lines {
		if line.body == "" {
			continue
		}
		if !markerExempts(line.raw, true) {
			return false
		}
		hasMarker = true
	}
	return hasMarker
}

func docExcerpt(doc DocSpan, span sourceComment) string {
	if doc.Text == "" {
		return span.lines[0].raw
	}
	first, _, _ := strings.Cut(doc.Text, "\n")
	return first
}

func (st *scopedState) checkInline(out []Finding, span sourceComment, index int) []Finding {
	blockIdentity := ""
	if span.block && span.allowComment() {
		st.breakRuns()
		st.inline.prevFullline = true
		return out
	}
	var blockText string
	blockFirst := 0
	if span.block {
		var text strings.Builder
		for i, line := range span.lines {
			if line.body != "" {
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
		if markerExempts(line.raw, true) || isDirectiveExempt(line.raw, st.scanner.allowTagsRe) ||
			span.block && isDirectiveExempt(line.body, st.scanner.allowTagsRe) {
			st.breakRuns()
			st.inline.prevFullline = true
			continue
		}
		st.seeCode(st.code[n-1])
		comment := line.raw
		if span.block {
			comment = line.body
		}
		identity := line.raw
		if span.block {
			if blockIdentity == "" {
				blockIdentity = span.identity()
			}
			identity = blockIdentity
		}
		text := st.lines[n-1]
		if comment != "" {
			if f, ok := classify(st.name, n, text, comment, span.block, st.entry.Markers, st.bundle, line.full, st.inline.prevFullline, st.scanner.cfg, line.body); ok {
				f.identity, f.span = identity, index
				out = append(out, f)
			}
		}
		out = updateProseRun(&st.inline, out, st.name, n, line.full, comment, true)
		st.inline.prevFullline = line.full

		var next string
		if i+1 < len(span.lines) {
			next = span.lines[i+1].body
		}
		if answerPreamble(line.body, next) {
			out = append(out, st.finding(n, index, "chat-residue", "[answer-preamble] "+text, identity))
		} else if isChatResidue(line.body) {
			out = append(out, st.finding(n, index, "chat-residue", text, identity))
		}
		if isChangeNote(line.body) {
			out = append(out, st.finding(n, index, "change-note", text, identity))
		}
		if hasEmoji(line.body) {
			out = append(out, st.finding(n, index, "emoji", text, identity))
		}
		if !span.block || i == blockFirst {
			candidate := line.body
			if span.block {
				candidate = blockText
			}
			if op, object := templateObject(candidate); op != "" && restatesTemplate(op, object, span, st.code, st.python, st.shell) {
				out = append(out, st.finding(n, index, "restates-template", text, identity))
			}
		}
		if line.full && looksLikeCode(line.body) {
			st.codeRun++
			switch st.codeRun {
			case 1:
				st.codeStart, st.codeSpan, st.codeID = n, index, identity
			case 2:
				out = append(out, st.finding(st.codeStart, st.codeSpan, "commented-out-code", st.lines[st.codeStart-1], st.codeID))
			}
		} else {
			st.codeRun = 0
		}
	}
	return out
}

func commentMarkerCount(text string) int {
	if !strings.Contains(text, commentMarker) {
		return 0
	}
	count := 0
	for _, kind := range markerRe.FindAllString(text, -1) {
		if kind == commentMarker {
			count++
		}
	}
	return count
}

func stripCommentMarker(text string) string {
	return strings.TrimSpace(markerRe.ReplaceAllStringFunc(text, removeCommentMarker))
}
