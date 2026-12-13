package comments

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type Scanner struct {
	Scoped      bool
	DocCheck    func(DocSpan) []Finding
	cfg         *config.Config
	sgArgs      []string
	allowTagsRe *regexp.Regexp
}

func NewScanner(cfg *config.Config) *Scanner {
	s := &Scanner{cfg: cfg, allowTagsRe: buildAllowTagsRegex(cfg)}
	switch {
	case xshell.Have("ast-grep"):
		s.sgArgs = []string{"ast-grep"}
	case xshell.Have("bunx"):
		s.sgArgs = []string{"bunx", "--yes", "@ast-grep/cli@0.45.0"}
	}
	return s
}

type scanJob struct {
	path  string
	entry config.LangEntry
}

type scanState struct {
	proseRun           int
	proseStart         int
	codeSeen           bool
	runExempt          bool
	prevFullline       bool
	lastCodeWasFuncdef bool
	prosePrefix        [2]string
	proseText          strings.Builder
	proseFinding       int
}

func (s *Scanner) ScanFiles(ctx context.Context, lm *config.LangMap, paths []string) ([]Finding, error) {
	return s.scanJobs(ctx, s.collectJobs(lm, paths))
}

func (s *Scanner) scanJobs(ctx context.Context, jobs []scanJob) ([]Finding, error) {
	if s.Scoped {
		if err := s.checkPolicy(); err != nil {
			return nil, err
		}
	}
	if len(jobs) == 0 {
		return nil, nil
	}
	astSet, err := s.extractAST(ctx, jobs, false)
	if err != nil {
		return nil, err
	}
	bundles := map[string]*regexBundle{}
	var findings []Finding
	for _, j := range jobs {
		fs, scanErr := s.scanOneFile(j.path, j.path, j.entry, astSet, bundles)
		if scanErr != nil {
			return nil, scanErr
		}
		if len(findings) == 0 {
			findings = fs
		} else {
			findings = append(findings, fs...)
		}
	}
	return findings, nil
}

func (s *Scanner) collectJobs(lm *config.LangMap, paths []string) []scanJob {
	var jobs []scanJob
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		entry, ok := lm.EntryFor(p)
		if !ok || !config.IsSourceMode(entry.Mode, s.Scoped) || !s.cfg.ScopeAllows(p, entry.Profile) {
			continue
		}
		jobs = append(jobs, scanJob{path: p, entry: entry})
	}
	return jobs
}

func (s *Scanner) Scan(ctx context.Context, lm *config.LangMap, name string, content []byte) (FileScan, error) {
	return s.scanSource(ctx, lm, name, content)
}

func (s *Scanner) scanSource(ctx context.Context, lm *config.LangMap, name string, content []byte) (FileScan, error) {
	result := FileScan{Name: name}
	if s.Scoped {
		if err := s.checkPolicy(); err != nil {
			return result, err
		}
	}
	first, _, _ := bytes.Cut(content, []byte{'\n'})
	entry, ok := lm.EntryForSource(name, string(first))
	if !ok || !config.IsSourceMode(entry.Mode, s.Scoped) || !s.cfg.ScopeAllows(name, entry.Profile) {
		return result, nil
	}
	bundle, err := buildBundle(entry.Markers)
	if err != nil {
		return result, err
	}
	var matches []sgMatch
	if entry.Mode == "ast" {
		checkSyntax := s.Scoped
		matches, err = s.extractSourceAST(ctx, name, content, entry, checkSyntax)
		if err != nil {
			return result, err
		}
		if checkSyntax {
			matches, result.Malformed = splitSyntaxMatches(matches)
		}
	}
	scanned, err := s.scanContent(name, entry, content, matches, bundle, true)
	scanned.Malformed = result.Malformed
	return scanned, err
}

func (s *Scanner) checkPolicy() error {
	if err := s.cfg.PolicyErr(); err != nil {
		return infraErrf("comment policy: %w", err)
	}
	return nil
}

func (s *Scanner) extractSourceAST(ctx context.Context, name string, content []byte, entry config.LangEntry, checkSyntax bool) ([]sgMatch, error) {
	ext := ""
	if strings.Contains(filepath.Base(name), ".") {
		if idx := strings.LastIndexByte(name, '.'); idx >= 0 {
			ext = name[idx:]
		}
	}
	tmp, err := os.CreateTemp("", "substrate-comments-stdin-*"+ext)
	if err != nil {
		return nil, fmt.Errorf("comments: create stdin tmp file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return nil, fmt.Errorf("comments: write stdin tmp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("comments: close stdin tmp file: %w", err)
	}

	astSet, err := s.extractAST(ctx, []scanJob{{path: tmpPath, entry: entry}}, checkSyntax)
	if err != nil {
		return nil, err
	}
	return astSet[tmpPath], nil
}

func bundleFor(cache map[string]*regexBundle, markers []string) (*regexBundle, error) {
	key := markersAlt(markers)
	if b, ok := cache[key]; ok {
		return b, nil
	}
	b, err := buildBundle(markers)
	if err != nil {
		return nil, err
	}
	cache[key] = b
	return b, nil
}

func (s *Scanner) scanOneFile(path, name string, entry config.LangEntry, astSet map[string][]sgMatch, bundles map[string]*regexBundle) ([]Finding, error) {
	bundle, err := bundleFor(bundles, entry.Markers)
	if err != nil {
		return nil, err
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("comments: read %s: %w", path, err)
	}
	result, err := s.scanContent(name, entry, content, astSet[path], bundle, false)
	return result.Findings, err
}

func (s *Scanner) scanContent(name string, entry config.LangEntry, content []byte, matches []sgMatch, bundle *regexBundle, inventory bool) (FileScan, error) {
	if s.Scoped {
		source := string(content)
		if err := validateASTSource(name, source, matches); err != nil {
			return FileScan{Name: name}, err
		}
		return s.scanScoped(name, entry, source, matches, bundle, inventory, 0), nil
	}
	return FileScan{Name: name, Findings: scanLines(name, entry, splitBashLines(content), legacyASTComments(matches), bundle, s.allowTagsRe, false, 0)}, nil
}

func scanLines(name string, entry config.LangEntry, lines []string, fileComments map[int]string, bundle *regexBundle, tags *regexp.Regexp, scoped bool, without int) []Finding {

	var lm *lmState
	if entry.Mode != "ast" {
		lm = newLMState(entry)
	}

	st := &scanState{}
	var findings []Finding
	for i, line := range lines {
		lineno := i + 1
		comment, fromBlock := extractComment(entry.Mode, line, lineno, fileComments, lm, scoped)
		markerText := comment
		astBlockLine := false
		if entry.Mode == "ast" && scoped {
			markerText = fileComments[lineno]
			if without >= lineno && markerText != "" {
				markerText = removeMarkerOnLine(markerText, without-lineno)
				comment, _, _ = strings.Cut(markerText, "\n")
			}
			for _, block := range entry.Block {
				if tail, ok := strings.CutPrefix(comment, block[0]); ok {
					comment = strings.TrimLeft(tail, "*")
					fromBlock = true
					astBlockLine = strings.HasPrefix(strings.TrimSpace(line), block[0])
					break
				}
			}
		} else if lineno == without {
			comment = markerRe.ReplaceAllStringFunc(comment, removeCommentMarker)
			markerText = comment
		}

		if markerExempts(markerText, scoped) || comment != "" && isDirectiveExempt(comment, tags) {
			st.proseRun = 0
			st.prevFullline = true
			continue
		}

		fullline := astBlockLine || computeFullline(entry, lm, bundle, line, comment)

		if !fullline && hasNonSpace(line) {
			st.codeSeen = true
			st.lastCodeWasFuncdef = funcdefRegex.MatchString(line)
		}

		if comment != "" {
			if f, ok := classify(name, lineno, line, comment, fromBlock, entry.Markers, bundle, fullline, st.prevFullline, nil, ""); ok {
				if scoped {
					f.identity = commentIdentity(markerText)
				}
				findings = append(findings, f)
			}
		}

		findings = updateProseRun(st, findings, name, lineno, fullline, comment, scoped)
		st.prevFullline = fullline
	}
	return findings
}

func extractComment(mode, line string, lineno int, fileComments map[int]string, lm *lmState, scoped bool) (string, bool) {
	if mode == "ast" {
		if text, ok := fileComments[lineno]; ok {
			if scoped {
				first, _, _ := strings.Cut(text, "\n")
				return first, false
			}
			return line, false
		}
		return "", false
	}
	return lm.scan(line)
}

func removeMarkerOnLine(text string, line int) string {
	start := 0
	for range line {
		next := strings.IndexByte(text[start:], '\n')
		if next < 0 {
			return text
		}
		start += next + 1
	}
	segment, rest, multiline := strings.Cut(text[start:], "\n")
	segment = markerRe.ReplaceAllStringFunc(segment, removeCommentMarker)
	if multiline {
		return text[:start] + segment + "\n" + rest
	}
	return text[:start] + segment
}

func commentIdentity(text string) string {
	first, rest, multiline := strings.Cut(text, "\n")
	if !multiline {
		return strings.TrimSpace(first)
	}
	var b strings.Builder
	b.WriteString(strings.TrimSpace(first))
	for {
		b.WriteByte('\n')
		first, rest, multiline = strings.Cut(rest, "\n")
		b.WriteString(strings.TrimSpace(first))
		if !multiline {
			return b.String()
		}
	}
}

func computeFullline(entry config.LangEntry, lm *lmState, bundle *regexBundle, line, comment string) bool {
	if comment == "" {
		return false
	}
	if entry.Mode == "ast" {
		return bundle.fullLineAST.MatchString(line)
	}
	trimmedLine := trimLeadingSpace(line)
	trimmedComment := trimLeadingSpace(comment)
	if trimmedLine == trimmedComment {
		return true
	}
	if bundle.fullLineLM.MatchString(trimmedLine) {
		return true
	}
	return lm.bo != "" && strings.HasPrefix(trimmedLine, lm.bo)
}

func classify(name string, lineno int, line, comment string, fromBlock bool, markers []string, bundle *regexBundle, fullline, prevFullline bool, cfg *config.Config, taskText string) (Finding, bool) {
	ctext := comment
	if fromBlock && len(markers) > 0 {
		ctext = markers[0] + " " + trimLeadingSpace(comment)
	}
	lower := strings.ToLower(ctext)

	switch {
	case bundle.banner.MatchString(lower) || bannerFallbackRegex.MatchString(lower):
		return Finding{Name: name, Line: lineno, Rule: "banner", Text: line, Mode: config.ModeBlock}, true
	case bundle.todo.MatchString(lower) && (cfg == nil || !cfg.TaskAccepted(taskText)):
		return Finding{Name: name, Line: lineno, Rule: "todo-chatter", Text: line, Mode: config.ModeBlock}, true
	case !fullline || !prevFullline:
		for i, pat := range bundle.patterns {
			if !pat.MatchString(lower) {
				continue
			}
			if patternNames[i] == "restates-code" && causalRegex.MatchString(lower) {
				continue
			}
			return Finding{Name: name, Line: lineno, Rule: patternNames[i], Text: line, Mode: config.ModeBlock}, true
		}
	}
	return Finding{}, false
}

func updateProseRun(st *scanState, findings []Finding, name string, lineno int, fullline bool, comment string, scoped bool) []Finding {
	if !fullline || !hasAlnum(comment) {
		st.proseRun = 0
		return findings
	}
	if st.proseRun == 0 {
		st.proseStart = lineno
		st.runExempt = !st.codeSeen || st.lastCodeWasFuncdef
		st.proseText.Reset()
	}
	st.proseRun++
	if scoped && !st.runExempt {
		text := strings.TrimSpace(comment)
		switch st.proseRun {
		case 1, 2:
			st.prosePrefix[st.proseRun-1] = text
		case 3:
			st.proseText.WriteString(st.prosePrefix[0])
			st.proseText.WriteByte('\n')
			st.proseText.WriteString(st.prosePrefix[1])
			fallthrough
		default:
			st.proseText.WriteByte('\n')
			st.proseText.WriteString(text)
		}
	}
	if st.proseRun == 3 && !st.runExempt {
		st.proseFinding = len(findings)
		findings = append(findings, Finding{
			Name: name, Line: st.proseStart, Rule: "prose-block",
			Text: "3+ consecutive comment lines starting here", Mode: config.ModeBlock,
		})
	}
	if scoped && !st.runExempt && st.proseRun >= 3 {
		findings[st.proseFinding].identity = st.proseText.String()
	}
	return findings
}
