package comments

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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
	warming     bool
	primed      map[primedKey][]sgMatch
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
	path    string
	entry   config.LangEntry
	ignores bool
}

type scanGroup struct {
	lang    string
	ignores bool
}

const ignoreDirective = "ast-grep-ignore"

func sourceJob(path string, entry config.LangEntry, content []byte) scanJob {
	return scanJob{path: path, entry: entry, ignores: bytes.Contains(content, []byte(ignoreDirective))}
}

type scanState struct {
	proseRun           int
	proseStart         int
	proseLast          int
	codeSeen           bool
	runExempt          bool
	prevFullline       bool
	lastCodeWasFuncdef bool
	proseSpan          int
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
		entry, ok := s.fileEntry(lm, p, p)
		if !ok || !config.IsSourceMode(entry.Mode, s.Scoped) || !s.cfg.ScopeAllows(p, entry.Profile) {
			continue
		}
		jobs = append(jobs, scanJob{path: p, entry: entry})
	}
	return jobs
}

func (s *Scanner) fileEntry(lm *config.LangMap, rel, path string) (config.LangEntry, bool) {
	if s.Scoped {
		return s.cfg.ScopedEntryForFile(lm, rel, path)
	}
	return lm.EntryFor(path)
}

func (s *Scanner) Scan(ctx context.Context, lm *config.LangMap, name string, content []byte) (FileScan, error) {
	return s.ScanWithBase(ctx, lm, name, content, nil)
}

func (s *Scanner) ScanWithBase(ctx context.Context, lm *config.LangMap, name string, content, before []byte) (FileScan, error) {
	result := FileScan{Name: name}
	if s.Scoped {
		if err := s.checkPolicy(); err != nil {
			return result, err
		}
	}
	var entry config.LangEntry
	var ok bool
	if s.Scoped {
		entry, ok = s.cfg.ScopedEntryForChange(lm, name, content, before)
	} else {
		first, _, _ := bytes.Cut(content, []byte{'\n'})
		entry, ok = lm.EntryForSource(name, string(first))
		ok = ok && config.IsSourceMode(entry.Mode, false) && s.cfg.ScopeAllows(name, entry.Profile)
	}
	if !ok {
		return result, nil
	}
	bundle, err := buildBundle(entry.Markers)
	if err != nil {
		return result, err
	}
	var matches []sgMatch
	if entry.Mode == "ast" {
		matches, err = s.extractSourceAST(ctx, name, content, entry, s.Scoped)
		if err != nil {
			return result, err
		}
	}
	return s.scanSourceMatches(name, entry, content, matches, bundle)
}

func (s *Scanner) ScanPair(ctx context.Context, lm *config.LangMap, name string, before, after, claimBase []byte) (FileScan, FileScan, error) {
	if s.Scoped {
		if err := s.checkPolicy(); err != nil {
			return FileScan{Name: name}, FileScan{Name: name}, err
		}
		oldEntry, oldOK := s.cfg.ScopedEntryForChange(lm, name, before, claimBase)
		newEntry, newOK := s.cfg.ScopedEntryForChange(lm, name, after, claimBase)
		if oldOK && newOK && oldEntry.Mode == "ast" && newEntry.Mode == "ast" && oldEntry.ASTLang == newEntry.ASTLang {
			base, current, err := s.scanASTPair(ctx, name, [2][]byte{before, after}, [2]config.LangEntry{oldEntry, newEntry})
			if err == nil {
				return base, current, nil
			}
		}
	}
	base, err := s.ScanWithBase(ctx, lm, name, before, claimBase)
	if err != nil || base.Malformed {
		return base, FileScan{Name: name}, err
	}
	current, err := s.ScanWithBase(ctx, lm, name, after, claimBase)
	return base, current, err
}

func (s *Scanner) scanASTPair(ctx context.Context, name string, contents [2][]byte, entries [2]config.LangEntry) (FileScan, FileScan, error) {
	var jobs [2]scanJob
	defer s.startWarm(map[scanGroup][]string{{lang: entries[0].ASTLang}: nil})()
	for i, content := range contents {
		path, err := stageSourceAST(name, content)
		if err != nil {
			return FileScan{}, FileScan{}, err
		}
		defer func() { _ = os.Remove(path) }()
		jobs[i] = sourceJob(path, entries[i], content)
	}
	astSet, err := s.extractAST(ctx, jobs[:], true)
	if err != nil {
		return FileScan{}, FileScan{}, err
	}
	bundles := map[string]*regexBundle{}
	scans := [2]FileScan{{Name: name}, {Name: name}}
	for i, job := range jobs {
		bundle, err := bundleFor(bundles, job.entry.Markers)
		if err != nil {
			return FileScan{}, FileScan{}, err
		}
		scans[i], err = s.scanSourceMatches(name, job.entry, contents[i], astSet[job.path], bundle)
		if err != nil {
			return FileScan{}, FileScan{}, err
		}
		if scans[i].Malformed {
			break
		}
	}
	return scans[0], scans[1], nil
}

func (s *Scanner) scanSourceMatches(name string, entry config.LangEntry, content []byte, matches []sgMatch, bundle *regexBundle) (FileScan, error) {
	var malformed bool
	if s.Scoped && entry.Mode == "ast" {
		matches, malformed = splitSyntaxMatches(matches)
	}
	scanned, err := s.scanContent(name, entry, content, matches, bundle, true)
	scanned.Malformed = malformed
	return scanned, err
}

func (s *Scanner) checkPolicy() error {
	if err := s.cfg.PolicyErr(); err != nil {
		return infraErrf("comment policy: %w", err)
	}
	return nil
}

func (s *Scanner) extractSourceAST(ctx context.Context, name string, content []byte, entry config.LangEntry, checkSyntax bool) ([]sgMatch, error) {
	if s.primed != nil && checkSyntax {
		if matches, ok := s.primed[primedKey{lang: entry.ASTLang, sum: sha256.Sum256(content)}]; ok {
			return slices.Clone(matches), nil
		}
	}
	path, err := stageSourceAST(name, content)
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(path) }()
	astSet, err := s.extractAST(ctx, []scanJob{sourceJob(path, entry, content)}, checkSyntax)
	if err != nil {
		return nil, err
	}
	return astSet[path], nil
}

func stageSourceAST(name string, content []byte) (string, error) {
	tmp, err := os.CreateTemp("", "substrate-comments-stdin-*"+filepath.Ext(name))
	if err != nil {
		return "", fmt.Errorf("comments: create stdin tmp file: %w", err)
	}
	path := tmp.Name()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		_ = os.Remove(path)
		return "", fmt.Errorf("comments: write stdin tmp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("comments: close stdin tmp file: %w", err)
	}
	return path, nil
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
		line, generated := GeneratedHeader(name, content)
		if generated && !inventory {
			return FileScan{Name: name}, nil
		}
		source := string(content)
		if err := validateASTSource(name, source, matches); err != nil {
			return FileScan{Name: name}, err
		}
		scanned := s.scanScoped(name, entry, source, matches, bundle, inventory, 0, generated)
		scanned.GeneratedLine = line
		return scanned, nil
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
				findings = append(findings, f)
			}
		}

		findings = updateProseRun(st, findings, name, lineno, fullline, comment, 0)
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

func updateProseRun(st *scanState, findings []Finding, name string, lineno int, fullline bool, comment string, span int) []Finding {
	if !fullline || !hasAlnum(comment) {
		st.proseRun = 0
		return findings
	}
	if st.proseRun == 0 || span != 0 && lineno != st.proseLast+1 {
		st.proseStart = lineno
		st.proseRun = 0
		st.proseSpan = span
		st.runExempt = !st.codeSeen || st.lastCodeWasFuncdef
	}
	st.proseRun++
	if span != 0 {
		st.proseLast = lineno
	}
	if st.proseRun == 3 && !st.runExempt {
		findings = append(findings, Finding{
			Name: name, Line: st.proseStart, Rule: "prose-block",
			Text: "3+ consecutive comment lines starting here", Mode: config.ModeBlock,
			span: st.proseSpan,
		})
		st.proseFinding = len(findings) - 1
	}
	if span != 0 && !st.runExempt && st.proseRun >= 3 {
		findings[st.proseFinding].endLine = lineno
	}
	return findings
}
