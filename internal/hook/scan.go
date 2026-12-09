package hook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/bashglob"
	"github.com/mp-pinheiro/substrate/internal/comments"
	"github.com/mp-pinheiro/substrate/internal/config"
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
	ns := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%s", repoRoot, sigFile(baselinePath), sigFile(configPath), EngineVersion)))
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

func renderIntroducedFindings(report *strings.Builder, findings []comments.Finding) {
	for _, f := range findings {
		fmt.Fprintln(report, f.String())
	}
	report.WriteString("\ncomment gate: remove the new findings (compared with the committed version) or encode the fact in names/structure.\n")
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

func dispatchChangedFilesScan(ctx context.Context, e env, stdin io.Reader) int {
	payload, _ := io.ReadAll(stdin)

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
	scanner.Scoped = major >= 1

	cachePath := scanCachePath(paths.RepoRoot, paths.BaselinePath, paths.ConfigPath)
	compare := scanner.Scoped && call != nil
	cachePrefix := ""
	useCache := true
	revision := ""
	if scanner.Scoped {
		cachePath += "-scoped"
		cachePrefix = sigFile(paths.LangMapPath) + "|"
		if compare {
			rev, revFailure, revErr := repo.Revision(ctx)
			useCache = revErr == nil && revFailure == "" && rev != ""
			if useCache {
				revision = rev
				cachePrefix += rev + "|"
			}
		}
	}
	var cacheLines map[string]bool
	if useCache {
		cacheLines = readCacheLines(cachePath)
		if len(cacheLines) > 4096 {
			cacheLines = nil
			_ = os.WriteFile(cachePath, nil, 0o600)
		}
	}

	var report strings.Builder
	var newEntries []string
	for _, path := range changedPaths {
		if cfg.Protects(path) {
			fmt.Fprintf(&report, "protected path written outside the write hook: %s — revert it and edit the source instead\n", path)
			continue
		}
		full := filepath.Join(paths.RepoRoot, path)
		stat := os.Stat
		if scanner.Scoped {
			stat = os.Lstat
		}
		info, statErr := stat(full)
		if statErr != nil || !info.Mode().IsRegular() {
			continue
		}
		if matchesAny(cfg.Unscanned, path) {
			continue
		}
		cacheName := path
		if scanner.Scoped {
			cacheName = strconv.Quote(path)
		}
		key := cachePrefix + cacheName + "|" + sigFile(full)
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
			report.WriteString(renderRatchetFindings(path, result, scanner.Scoped))
			continue
		}
		if compare && len(result.Findings) != 0 {
			var prior []comments.Finding
			if base, ok := repo.BaseContent(ctx, path, revision); ok {
				var scanErr error
				prior, scanErr = scanner.ScanReader(ctx, lm, path, strings.NewReader(base))
				if scanErr != nil {
					report.WriteString(renderInfraFailureEntry(scanErr))
					continue
				}
			}
			if introduced := comments.NewFindings(result.Findings, prior); len(introduced) != 0 {
				renderIntroducedFindings(&report, introduced)
				continue
			}
		}
		if useCache {
			newEntries = append(newEntries, key)
		}
	}
	appendCacheLines(cachePath, newEntries)
	report.WriteString(governed)

	if report.Len() == 0 {
		return 0
	}
	writeResult(nil, []byte(report.String()))
	return 2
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
