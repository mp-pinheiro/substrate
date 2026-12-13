package hook

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mp-pinheiro/substrate/internal/bashglob"
	"github.com/mp-pinheiro/substrate/internal/comments"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/gate"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/logx"
	"github.com/mp-pinheiro/substrate/internal/policy"
	"github.com/mp-pinheiro/substrate/internal/slop"
	"github.com/mp-pinheiro/substrate/internal/vcs"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

func matchesAny(globs []string, path string) bool {
	for _, g := range globs {
		if bashglob.Match(g, path) {
			return true
		}
	}
	return false
}

func isDeleteStatus(kind vcs.Kind, status string) bool {
	if kind == vcs.KindJJ {
		return status == "D"
	}
	return strings.Contains(status, "D")
}

func sigFile(path string) string {
	sum, err := xshell.SHA256File(path)
	if err != nil {
		return "0"
	}
	return sum
}

// EngineVersion is baked into the hash so a cache never survives an incompatible engine change.
func scanCachePath(repoRoot, baselinePath, configPath string) string {
	return scanCacheFile(fmt.Sprintf("%s|%s|%s|%s", repoRoot, sigFile(baselinePath), sigFile(configPath), EngineVersion))
}

func scanCacheFile(identity string) string {
	ns := sha256.Sum256([]byte(identity))
	tmp := os.Getenv("TMPDIR")
	if tmp == "" {
		tmp = "/tmp"
	}
	return filepath.Join(tmp, fmt.Sprintf("substrate-scan-go-%d-%s", os.Getuid(), hex.EncodeToString(ns[:])[:16]))
}

func readCacheLines(path string) map[string]bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]bool{}
	}
	lines := strings.Split(string(data), "\n")
	set := make(map[string]bool, len(lines))
	for _, l := range lines {
		if l != "" {
			set[l] = true
		}
	}
	return set
}

func appendCacheLines(path string, entries []string) {
	if len(entries) == 0 {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	for _, e := range entries {
		_, _ = f.WriteString(e + "\n")
	}
}

func renderRatchetFindings(rel string, r comments.RatchetResult, scoped bool) string {
	var b strings.Builder
	for _, f := range r.Findings {
		b.WriteString(f.String())
		b.WriteString("\n")
	}
	b.WriteString("\ncomment gate: remove the flagged comments or encode the fact in names/structure.\n")
	if !scoped {
		b.WriteString("A rare, genuinely non-obvious fact may stay: append \"gate:allow-comment\" to the line.\n")
	}
	fmt.Fprintf(&b, "comment ratchet: %s has %d finding(s), grandfathered allowance is %d.\n", rel, r.Count, r.Allowance)
	return b.String()
}

func infraFailureText(err error) (stdout, stderr string) {
	code := 3
	var infra *comments.InfrastructureError
	if errors.As(err, &infra) {
		code = infra.Code
	}
	stdout = fmt.Sprintf("\ncomment ratchet: detector infrastructure failed (rc=%d) — fix it before editing\n", code)
	stderr = err.Error() + "\n"
	return stdout, stderr
}

// renderInfraFailureEntry: order matters — stderr must precede stdout to match bash's `2>&1` capture.
func renderInfraFailureEntry(err error) string {
	stdout, stderr := infraFailureText(err)
	return stderr + stdout
}

// corruptJSON mirrors `jq -e . PATH`: a missing file, invalid JSON, or a
// document whose decoded value is JSON null/false all count as corrupt.
func corruptJSON(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return true
	}
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return true
	}
	if v == nil {
		return true
	}
	b, isBool := v.(bool)
	return isBool && !b
}

func precheckInfra(paths config.Paths) error {
	if corruptJSON(paths.LangMapPath) {
		return &comments.InfrastructureError{Code: 3, Err: fmt.Errorf("comment gate: langmap missing or corrupt: %s", paths.LangMapPath)}
	}
	if corruptJSON(paths.ConfigPath) {
		return &comments.InfrastructureError{Code: 3, Err: fmt.Errorf("comment gate: config missing or corrupt: %s", paths.ConfigPath)}
	}
	return nil
}

func dispatchChangedFilesScan(ctx context.Context, e env, payload hookPayload) int {
	call := parseScanCall(payload)
	paths := e.paths()
	_, statErr := os.Stat(paths.ConfigPath)
	if statErr != nil && call == nil {
		return 0
	}
	repo, err := e.repo()
	if err != nil {
		return 0
	}
	changes, major, err := scanChanges(ctx, repo, paths.RepoRoot)
	if err != nil {
		if major >= 1 {
			writeResult(nil, []byte(fmt.Sprintf("governed scan: %v\n", err)))
			return 2
		}
		return 0
	}
	if major < 1 && (statErr != nil || call != nil && call.failureEvent) {
		return 0
	}
	cfg, err := config.LoadConfig(paths.ConfigPath)
	if cfg == nil {
		cfg = &config.Config{}
	}
	if major >= 1 && (err != nil || !cfg.PathRulesValid(major)) {
		message := config.PathRulesHint + ": fix the config\n"
		if err != nil {
			message = fmt.Sprintf("governed scan: %v\n", err)
		}
		writeResult(nil, []byte(message))
		return 2
	}
	governed := ""
	if major >= 1 {
		if cfg.Present && !cfg.ContractsValid() {
			writeResult(nil, []byte("governed scan: invalid substrate.json contracts; check name, regen and paths\n"))
			return 2
		}
		verifierErr := policy.ConfigureVerifier(cfg, paths.SubstrateDir, major)
		governed = deletedProtected(paths.RepoRoot, repo.Kind, cfg, changes) + governedReport(ctx, paths.RepoRoot, repo, cfg, call, changes)
		if verifierErr != nil {
			writeResult(nil, []byte(governed))
			return failVerifierPolicy(verifierErr)
		}
	}

	var changedPaths []string
	for _, c := range changes {
		if !isDeleteStatus(repo.Kind, c.Status) {
			changedPaths = append(changedPaths, c.Path)
		}
	}
	if len(changedPaths) == 0 {
		if governed == "" {
			return 0
		}
		writeResult(nil, []byte(governed))
		return 2
	}
	if !cfg.PathRulesValid(major) {
		writeResult(nil, []byte(config.PathRulesHint+": fix the config\n"))
		return 2
	}

	if major >= 1 {
		return scanLiveSlop(ctx, paths, repo, cfg, changedPaths, major, call, governed)
	}

	infraErr := precheckInfra(paths)
	var lm *config.LangMap
	if infraErr == nil {
		lm, err = config.LoadLangMap(paths.LangMapPath)
		if err != nil {
			infraErr = &comments.InfrastructureError{Code: 3, Err: err}
		}
	}
	baseline, err := config.LoadBaseline(paths.BaselinePath)
	if err != nil {
		// bash's comment-ratchet.sh treats an unreadable baseline as allowed=0 and proceeds;
		// nil is safe here since Baseline's Allowance has a nil-receiver guard (baseline.go).
		baseline = nil
	}
	scanner := comments.NewScanner(cfg)

	cachePath := scanCachePath(paths.RepoRoot, paths.BaselinePath, paths.ConfigPath)
	cacheLines := loadScanCache(cachePath)

	var report strings.Builder
	var newEntries []string
	for _, path := range changedPaths {
		if cfg.Protects(path) {
			fmt.Fprintf(&report, "protected path written outside the write hook: %s — revert it and edit the source instead\n", path)
			continue
		}
		full := filepath.Join(paths.RepoRoot, path)
		info, statErr := os.Stat(full)
		if statErr != nil || !info.Mode().IsRegular() {
			continue
		}
		if matchesAny(cfg.Unscanned, path) {
			continue
		}
		key := path + "|" + sigFile(full)
		if cacheLines[key] {
			continue
		}
		if infraErr != nil {
			report.WriteString(renderInfraFailureEntry(infraErr))
			continue
		}
		result, ratchetErr := comments.Ratchet(ctx, scanner, lm, baseline, paths.RepoRoot, path)
		if ratchetErr != nil {
			var baselineErr *comments.BaselineMetricError
			if errors.As(ratchetErr, &baselineErr) {
				report.WriteString(baselineErr.Error() + "\n")
				continue
			}
			report.WriteString(renderInfraFailureEntry(ratchetErr))
			continue
		}
		if result.Blocked {
			report.WriteString(renderRatchetFindings(path, result, false))
			continue
		}
		newEntries = append(newEntries, key)
	}
	appendCacheLines(cachePath, newEntries)
	report.WriteString(governed)

	if report.Len() == 0 {
		return 0
	}
	writeResult(nil, []byte(report.String()))
	return 2
}

func loadScanCache(path string) map[string]bool {
	lines := readCacheLines(path)
	if len(lines) > 4096 {
		_ = os.WriteFile(path, nil, 0o600)
		return nil
	}
	return lines
}

type scanContent func(string) ([]byte, bool, error)

type scopedSlopScan struct {
	gate.SlopPolicy
	baseline *config.Baseline
	scanner  *comments.Scanner
	base     gate.Base
}

func newScopedSlopScan(ctx context.Context, cand *config.Config, lm *config.LangMap, baseline *config.Baseline, base gate.Base, major int) (*scopedSlopScan, error) {
	p, err := gate.LoadSlopPolicy(func(rel string) ([]byte, bool, error) {
		return base.ReadFile(ctx, rel)
	}, cand, lm, major)
	if err != nil {
		return nil, fmt.Errorf("comment gate: %w", err)
	}
	return &scopedSlopScan{SlopPolicy: p, baseline: baseline, scanner: slop.NewScanner(p.Config), base: base}, nil
}

func slopScanBase(ctx context.Context, repo *vcs.Repo) (gate.Base, error) {
	if repo.Kind == vcs.KindGit {
		base, err := gate.GitHeadBase(ctx, repo.Root)
		if err != nil {
			return gate.Base{}, fmt.Errorf("resolve the committed revision: %w", err)
		}
		return base, nil
	}
	parents, err := gate.JJWorkingParents(ctx, repo.Root)
	if err != nil {
		return gate.Base{}, fmt.Errorf("resolve the Jujutsu working-copy parents: %w", err)
	}
	if len(parents) == 0 || strings.Trim(parents[0], "0") == "" {
		return gate.Base{}, nil
	}
	base, err := gate.BaseAtRevision(ctx, repo.Root, parents[0])
	if err != nil {
		return gate.Base{}, fmt.Errorf("read the Jujutsu parent revision: %w", err)
	}
	return base, nil
}

func scanLiveSlop(ctx context.Context, paths config.Paths, repo *vcs.Repo, cfg *config.Config, changed []string, major int, call *scanCall, governed string) int {
	base, baseErr := slopScanBase(ctx, repo)
	useCache := baseErr == nil && base.Tree != ""
	cachePath := scanCachePath(paths.RepoRoot, paths.BaselinePath, paths.ConfigPath) + "-slop"
	prefix := sigFile(paths.LangMapPath) + "|" + base.Tree + "|" + strconv.FormatBool(call != nil) + "|"
	var cache map[string]bool
	if useCache {
		cache = loadScanCache(cachePath)
	}

	infraErr := precheckInfra(paths)
	var scan *scopedSlopScan
	var renames map[string]string
	if infraErr == nil {
		infraErr = baseErr
	}
	if infraErr == nil {
		data, err := os.ReadFile(paths.LangMapPath)
		if infraErr = err; infraErr == nil {
			var lm *config.LangMap
			lm, infraErr = config.ParseLangMap(paths.LangMapPath, data, major)
			if infraErr == nil {
				baseline, _ := config.LoadBaseline(paths.BaselinePath)
				scan, infraErr = newScopedSlopScan(ctx, cfg, lm, baseline, base, major)
			}
		}
		if infraErr == nil {
			renames, infraErr = base.WorktreeRenames(ctx, true)
		}
	}
	var report, warnings strings.Builder
	if scan != nil && scan.Warning != nil {
		fmt.Fprintf(&warnings, "Warning: %v\n", scan.Warning)
	}
	var markerReport *markerWarnings
	if call != nil {
		path := filepath.Join(scanCacheFile(paths.RepoRoot+"|"+EngineVersion)+"-markers", "seen.json")
		markerReport = &markerWarnings{output: &warnings, path: path, tree: base.Tree, session: call.session}
	}
	var newEntries []string
	for _, rel := range changed {
		if cfg.Protects(rel) {
			fmt.Fprintf(&report, "protected path written outside the write hook: %s — revert it and edit the source instead\n", rel)
			continue
		}
		data, present, err := gate.ReadWorktreeFile(paths.RepoRoot, rel)
		if err != nil {
			report.WriteString(renderInfraFailureEntry(err))
			continue
		}
		if !present {
			continue
		}
		if infraErr != nil {
			report.WriteString(renderInfraFailureEntry(infraErr))
			continue
		}
		if scan.Config.Unscans(rel) {
			continue
		}
		source := rel
		if old, ok := renames[rel]; ok {
			source = old
		}
		key := ""
		if useCache {
			key = prefix + strconv.Quote(rel) + "|" + strconv.Quote(source) + "|" + xshell.SHA256Bytes(data)
			if cache[key] {
				continue
			}
		}
		if scan.check(ctx, &report, markerReport, rel, source, data) && useCache {
			newEntries = append(newEntries, key)
		}
	}
	appendCacheLines(cachePath, newEntries)
	report.WriteString(governed)
	return finishSlopScan(report.String(), warnings.String())
}

type markerWarnings struct {
	output              *strings.Builder
	path, tree, session string
}

func (w *markerWarnings) emit(rel string, markers []slop.Marker) {
	if len(markers) == 0 {
		return
	}
	var copies map[string]int
	if len(markers) > 1 {
		copies = make(map[string]int)
	}
	now := time.Now()
	for _, marker := range markers {
		identity := marker.Token + "\x00" + strings.Join(strings.Fields(marker.Text), " ")
		ordinal := copies[identity]
		if copies != nil {
			copies[identity] = ordinal + 1
		}
		key := xshell.SHA256Bytes([]byte(w.session + "\x00" + w.tree + "\x00" + rel + "\x00" + identity + "\x00" + strconv.Itoa(ordinal)))
		if rememberReadNote(w.path, key, now) {
			fmt.Fprintf(w.output, "Warning: new %s at %s:%d: %s\n", marker.Token, rel, marker.Line, marker.Text)
		}
	}
}

func (s *scopedSlopScan) check(ctx context.Context, report *strings.Builder, warnings *markerWarnings, rel, source string, data []byte) bool {
	kind := slop.Classify(s.Config, s.LangMap, rel, data)
	if kind == slop.KindNone {
		return true
	}
	current, err := slop.Scan(ctx, s.scanner, s.Config, s.LangMap, rel, kind, data)
	if err != nil {
		report.WriteString(renderInfraFailureEntry(err))
		return false
	}
	label, metric := "comment", "comments:"
	if kind == slop.KindMarkdown {
		label, metric = "prose", "prose:"
	}
	markers := warnings != nil && len(current.Comments.Markers)+len(current.Prose.Markers) != 0
	var prior slop.Result
	if s.base.Tree != "" {
		hasBlocks := false
		for _, f := range current.Comments.Findings {
			hasBlocks = hasBlocks || f.Mode == config.ModeBlock
		}
		for _, f := range current.Prose.Findings {
			hasBlocks = hasBlocks || f.Mode == config.ModeBlock
		}
		if !hasBlocks && !markers {
			return true
		}
		priorPath, before, found, err := s.BeforeFile(ctx, s.base, rel, source, kind)
		if err != nil {
			report.WriteString(renderInfraFailureEntry(err))
			return false
		}
		if found {
			if bytes.Equal(data, before) {
				return true
			}
			prior, err = slop.Scan(ctx, s.scanner, s.Config, s.LangMap, priorPath, kind, before)
			if err != nil {
				report.WriteString(renderInfraFailureEntry(err))
				return false
			}
		}
	}
	cacheable := true
	if markers {
		fresh := slop.NewMarkers(current, prior)
		warnings.emit(rel, fresh)
		cacheable = len(fresh) == 0
	}
	if s.base.Tree == "" {
		allowance, err := s.baseline.Allowance(metric + source)
		if err != nil {
			fmt.Fprintln(report, err)
			return false
		}
		count := 0
		for _, f := range current.Comments.Findings {
			if f.Mode == config.ModeBlock {
				count++
			}
		}
		for _, f := range current.Prose.Findings {
			if f.Mode == config.ModeBlock {
				count++
			}
		}
		if count <= allowance {
			return cacheable
		}
		for _, f := range current.Comments.Findings {
			if f.Mode == config.ModeBlock {
				fmt.Fprintln(report, f.String())
			}
		}
		for _, f := range current.Prose.Findings {
			if f.Mode == config.ModeBlock {
				fmt.Fprintln(report, f.String())
			}
		}
		fmt.Fprintf(report, "%s ratchet: %s has %d finding(s), grandfathered allowance is %d.\n", label, rel, count, allowance)
		return false
	}
	introduced := slop.Introduced(current, prior)
	if introduced.Empty() {
		return cacheable
	}
	for _, line := range introduced.Lines() {
		fmt.Fprintln(report, line)
	}
	if kind == slop.KindMarkdown {
		report.WriteString("prose gate: rewrite the new findings (compared with the committed version) in plain language.\n")
	} else {
		report.WriteString("comment gate: remove the new findings (compared with the committed version) or move the fact into names or structure.\n")
	}
	return false
}

func finishSlopScan(report, warnings string) int {
	if report != "" {
		writeResult(nil, []byte(report+warnings))
		return 2
	}
	if warnings != "" {
		jsonOut, _ := json.Marshal(map[string]map[string]string{"hookSpecificOutput": {
			"hookEventName":     "PostToolUse",
			"additionalContext": strings.TrimSpace(warnings),
		}})
		writeResult(append(jsonOut, '\n'), []byte(warnings))
	}
	return 0
}

func dispatchIndexScan(ctx context.Context, e env) (int, bool) {
	root := e.repoRoot
	read := func(rel string) ([]byte, bool, error) {
		return indexContent(ctx, root, rel)
	}
	version, _, err := read(kitVersionPath)
	if err != nil {
		return finishSlopScan(err.Error()+"\n", ""), true
	}
	major := kitver.ParseMajor(string(version))
	if major < 1 {
		repo := &vcs.Repo{Root: root, Kind: vcs.KindGit}
		committed, _ := repo.BaseContent(ctx, kitVersionPath, "")
		major = kitver.ParseMajor(committed)
		if major < 1 {
			return 0, false
		}
	}
	err = scanIndex(ctx, root, major, read)
	if err != nil {
		return finishSlopScan(err.Error()+"\n", ""), true
	}
	return 0, true
}

func indexContent(ctx context.Context, root, rel string) ([]byte, bool, error) {
	res, err := xshell.RunInC(ctx, root, "git", "show", ":"+rel)
	if err != nil {
		return nil, false, fmt.Errorf("read index file %s: %w", rel, err)
	}
	if res.Code == 0 {
		return res.Stdout, true, nil
	}
	lookup, lookupErr := xshell.RunInC(ctx, root, "git", "--literal-pathspecs", "ls-files", "-z", "--cached", "--", rel)
	if lookupErr == nil && lookup.Code == 0 && len(lookup.Stdout) == 0 {
		return nil, false, nil
	}
	return nil, false, fmt.Errorf("read index file %s: %w", rel, xshell.Check(res, nil))
}

func scanIndex(ctx context.Context, root string, major int, read scanContent) error {
	base, err := gate.GitHeadBase(ctx, root)
	if err != nil {
		return fmt.Errorf("comment gate: %w", err)
	}
	configData, found, err := read("substrate.json")
	if err != nil {
		return err
	}
	if !found {
		return errors.New("comment gate: substrate.json is missing from the index")
	}
	cfg, err := config.ParseConfig("substrate.json", configData)
	if err != nil {
		return fmt.Errorf("comment gate: %w", err)
	}
	langData, found, err := read(".substrate/langmap.json")
	if err != nil {
		return err
	}
	if !found {
		return errors.New("comment gate: .substrate/langmap.json is missing from the index")
	}
	lm, err := config.ParseLangMap(".substrate/langmap.json", langData, major)
	if err != nil {
		return fmt.Errorf("comment gate: %w", err)
	}
	baselineData, found, err := read("substrate-baseline.json")
	if err != nil {
		return err
	}
	var baseline *config.Baseline
	if found {
		baseline, err = config.ParseBaseline("substrate-baseline.json", baselineData)
		if err != nil {
			return fmt.Errorf("comment gate: %w", err)
		}
	}
	scan, err := newScopedSlopScan(ctx, cfg, lm, baseline, base, major)
	if err != nil {
		return err
	}
	if scan.Warning != nil {
		logx.Err().Warnf("%v", scan.Warning)
	}
	res, err := xshell.RunInC(ctx, root, "git", "diff", "--cached", "--raw", "-z", "--find-renames", "--diff-filter=AMRT", "--")
	if err := xshell.Check(res, err); err != nil {
		return fmt.Errorf("list changed index files: %w", err)
	}
	var report strings.Builder
	for rest := string(res.Stdout); rest != ""; {
		meta, body, _ := strings.Cut(rest, "\x00")
		rel, remaining, ok := strings.Cut(body, "\x00")
		if !ok {
			return errors.New("invalid Git index diff record")
		}
		rest = remaining
		source := rel
		if status := meta[strings.LastIndexByte(meta, ' ')+1:]; strings.HasPrefix(status, "R") {
			rel, rest, ok = strings.Cut(rest, "\x00")
			if !ok {
				return errors.New("invalid Git index rename record")
			}
		}
		_, mode, _ := strings.Cut(meta, " ")
		if !strings.HasPrefix(mode, "100") {
			continue
		}
		if cfg.Protects(rel) {
			fmt.Fprintf(&report, "protected path written outside the write hook: %s — revert it and edit the source instead\n", rel)
			continue
		}
		if scan.Config.Unscans(rel) {
			continue
		}
		data, found, err := read(rel)
		if err != nil {
			return err
		}
		if found {
			scan.check(ctx, &report, nil, rel, source, data)
		}
	}
	if report.Len() != 0 {
		return errors.New(strings.TrimSpace(report.String()))
	}
	return nil
}

func dispatchCommentRatchet(ctx context.Context, e env, args []string) int {
	if len(args) == 0 || args[0] == "" {
		return 0
	}
	file := args[0]
	if prefix := e.repoRoot + "/"; strings.HasPrefix(file, prefix) {
		file = strings.TrimPrefix(file, prefix)
	}
	full := filepath.Join(e.repoRoot, file)
	info, err := os.Stat(full)
	if err != nil || !info.Mode().IsRegular() {
		return 0
	}

	paths := e.paths()
	if infraErr := precheckInfra(paths); infraErr != nil {
		stdout, stderr := infraFailureText(infraErr)
		writeResult([]byte(stdout), []byte(stderr))
		return 1
	}

	cfg, cfgErr := config.LoadConfig(paths.ConfigPath)
	if cfgErr != nil || cfg == nil {
		cfg = &config.Config{}
	}
	lm, lmErr := config.LoadLangMap(paths.LangMapPath)
	if lmErr != nil {
		stdout, stderr := infraFailureText(&comments.InfrastructureError{Code: 3, Err: lmErr})
		writeResult([]byte(stdout), []byte(stderr))
		return 1
	}
	baseline, baselineErr := config.LoadBaseline(paths.BaselinePath)
	if baselineErr != nil {
		baseline = nil
	}
	scanner := comments.NewScanner(cfg)
	scanner.Scoped = kitver.Major(e.repoRoot) >= 1

	result, ratchetErr := comments.Ratchet(ctx, scanner, lm, baseline, e.repoRoot, file)
	if ratchetErr != nil {
		var baselineErr *comments.BaselineMetricError
		if errors.As(ratchetErr, &baselineErr) {
			writeResult([]byte(baselineErr.Error()+"\n"), nil)
			return 1
		}
		stdout, stderr := infraFailureText(ratchetErr)
		writeResult([]byte(stdout), []byte(stderr))
		return 1
	}
	if result.Blocked {
		writeResult([]byte(renderRatchetFindings(file, result, scanner.Scoped)), nil)
		return 1
	}
	return 0
}
