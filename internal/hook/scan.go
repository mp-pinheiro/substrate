package hook

import (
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

	"github.com/mp-pinheiro/substrate/internal/bashglob"
	"github.com/mp-pinheiro/substrate/internal/comments"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/gate"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/policy"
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
	stdout, stderr, code := changedFilesScan(ctx, e, payload)
	writeResult(stdout, stderr)
	return code
}

func changedFilesScan(ctx context.Context, e env, payload hookPayload) ([]byte, []byte, int) {
	call := parseScanCall(payload)
	paths := e.paths()
	_, statErr := os.Stat(paths.ConfigPath)
	if statErr != nil && call == nil {
		return nil, nil, 0
	}
	repo, err := e.repo()
	if err != nil {
		return nil, nil, 0
	}
	changes, major, err := scanChanges(ctx, repo, paths.RepoRoot)
	if err != nil {
		if major >= 1 {
			return nil, fmt.Appendf(nil, "governed scan: %v\n", err), 2
		}
		return nil, nil, 0
	}
	if major < 1 && (statErr != nil || call != nil && call.failureEvent) {
		return nil, nil, 0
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
		return nil, []byte(message), 2
	}
	governed := ""
	if major >= 1 {
		if cfg.Present && !cfg.ContractsValid() {
			return nil, []byte("governed scan: invalid substrate.json contracts; check name, regen and paths\n"), 2
		}
		verifierErr := policy.ConfigureVerifier(cfg, paths.SubstrateDir, major)
		governed = deletedProtected(paths.RepoRoot, repo.Kind, cfg, changes) + governedReport(ctx, paths.RepoRoot, repo, cfg, call, changes)
		if verifierErr != nil {
			return nil, fmt.Appendf([]byte(governed), "blocked: %v\n", verifierErr), 2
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
			return nil, nil, 0
		}
		return nil, []byte(governed), 2
	}
	if !cfg.PathRulesValid(major) {
		return nil, []byte(config.PathRulesHint + ": fix the config\n"), 2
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
		return nil, nil, 0
	}
	return nil, []byte(report.String()), 2
}

func loadScanCache(path string) map[string]bool {
	lines := readCacheLines(path)
	if len(lines) > 4096 {
		_ = os.WriteFile(path, nil, 0o600)
		return nil
	}
	return lines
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

func scanLiveSlop(ctx context.Context, paths config.Paths, repo *vcs.Repo, cfg *config.Config, changed []string, major int, call *scanCall, governed string) ([]byte, []byte, int) {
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
	skipSlop := false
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
			skipSlop = !scan.checks.comments && !scan.checks.prose
		}
		if infraErr == nil && !skipSlop {
			renames, infraErr = base.WorktreeRenames(ctx, true)
		}
	}
	var report, warnings strings.Builder
	if scan != nil && scan.Warning != nil {
		fmt.Fprintf(&warnings, "Warning: %v\n", scan.Warning)
	}
	var markerReport *markerWarnings
	if call != nil {
		markerReport = markerWarningsFor(&warnings, paths.RepoRoot, base.Tree, call)
	}
	var newEntries []string
	for _, rel := range changed {
		if cfg.Protects(rel) {
			fmt.Fprintf(&report, "protected path written outside the write hook: %s — revert it and edit the source instead\n", rel)
			continue
		}
		if skipSlop {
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
	return slopScanOutput(report.String(), warnings.String())
}

func finishSlopScan(report, warnings string) int {
	stdout, stderr, code := slopScanOutput(report, warnings)
	writeResult(stdout, stderr)
	return code
}

func slopScanOutput(report, warnings string) ([]byte, []byte, int) {
	if report != "" {
		return nil, []byte(report + warnings), 2
	}
	if warnings != "" {
		jsonOut, _ := json.Marshal(map[string]map[string]string{"hookSpecificOutput": {
			"hookEventName":     "PostToolUse",
			"additionalContext": strings.TrimSpace(warnings),
		}})
		return append(jsonOut, '\n'), []byte(warnings), 0
	}
	return nil, nil, 0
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
