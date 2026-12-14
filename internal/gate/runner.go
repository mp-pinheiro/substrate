package gate

import (
	"context"
	"fmt"
	"maps"
	"os"
	"strings"
	"time"

	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/logx"
	"github.com/mp-pinheiro/substrate/internal/recovery"
)

func emitFailure(flags PreflightFlags, report recovery.Report, rc int) int {
	recovery.Emit(report, flags.JSON)
	return rc
}
func engineIdentityFailure(flags PreflightFlags, err error) int {
	report := recovery.Report{
		Status:  "blocked",
		Code:    "gate.infrastructure",
		Owner:   "user",
		Retry:   "terminal",
		Summary: "gate engine provenance does not match the vendored kit",
		Details: []string{err.Error()},
		Next:    "install the engine pinned by .substrate/engine.json, then rerun the gate",
	}
	if flags.JSON {
		return emitFailure(flags, report, 12)
	}
	fmt.Fprintf(os.Stderr, "gate: %v\n", err)
	return 12
}

func gateFailure(flags PreflightFlags, results []CheckResult, ratchet *RatchetResult) recovery.Report {
	details := make([]string, 0)
	for _, result := range results {
		if result.RC == 0 {
			continue
		}
		class := "finding"
		if result.RC >= 2 {
			class = "infrastructure"
		}
		details = append(details, fmt.Sprintf("%s: exit=%d (%s)\n%s", result.Name, result.RC, class, result.Output))
	}
	code := "gate.findings"
	next := "fix the named checks, then rerun substrate-engine gate"
	if ratchet != nil {
		if len(ratchet.Worse) > 0 || len(ratchet.FailureDetails) > 0 {
			code = "gate.ratchet"
			next = "refactor first; if that costs more, present these exact keys and the alternative to the user"
		}
		if len(ratchet.FailureDetails) > 0 {
			details = append(details, ratchet.FailureDetails...)
		} else {
			details = append(details, ratchet.Worse...)
		}
		if flags.slopV1 && !flags.slopReadOnly {
			for _, line := range ratchet.Worse {
				if isSlopMetric(metricKey(line)) {
					details = append(details, slopCeilingHelp)
					break
				}
			}
		}
	}
	for _, warning := range ratchetWarnings(ratchet) {
		details = append(details, warning)
	}
	if len(details) == 0 {
		details = append(details, "gate failed without detector details")
	}
	return recovery.Report{Status: "blocked", Code: code, Owner: "agent", Retry: "after-change", Summary: "gate checks did not pass", Details: details, Next: next}
}

func ratchetWarnings(r *RatchetResult) []string {
	if r == nil {
		return nil
	}
	return append([]string(nil), r.BudgetWarn...)
}

func resolveSlopGateInputs(ctx context.Context, repoRoot string, kitMajor int) (*slopGateInputs, error) {
	base, baseErr := ResolveBase(ctx, repoRoot)
	var candidate Base
	if base.candidateRevision != "" {
		candidate = Base{Tree: base.candidateRevision, git: base.git, Description: "the CI candidate commit"}
		version, found, err := candidate.ReadFile(ctx, ".substrate/VERSION")
		if err != nil {
			return nil, fmt.Errorf("read CI candidate kit version: %w", err)
		}
		if found {
			kitMajor = kitver.ParseMajor(string(version))
		}
	}
	if baseErr != nil {
		if kitMajor < 1 {
			return nil, nil
		}
		return nil, baseErr
	}
	version, present, err := base.ReadFile(ctx, ".substrate/VERSION")
	if err != nil && kitMajor >= 1 {
		return nil, fmt.Errorf("read comparison base kit version: %w", err)
	}
	if present {
		kitMajor = max(kitMajor, kitver.ParseMajor(string(version)))
	}
	if kitMajor < 1 {
		return nil, nil
	}
	inputs := &slopGateInputs{base: base, candidate: candidate, kitMajor: kitMajor}
	if candidate.Tree == "" && present && os.Getenv("SUBSTRATE_MAINTENANCE_CANDIDATE") == "1" {
		current, err := os.ReadFile(repoRoot + "/.substrate/VERSION")
		if err != nil {
			return nil, fmt.Errorf("read maintenance candidate kit version: %w", err)
		}
		inputs.trustBase = strings.TrimSpace(string(version)) != strings.TrimSpace(string(current))
	}
	return inputs, nil
}

func Run(ctx context.Context, args []string, version string) int {
	subDir, repoRoot, err := ResolveRoots()
	if err != nil {
		if containsJSON(args) {
			recovery.Emit(recovery.Report{Status: "blocked", Code: "gate.infrastructure", Owner: "user", Retry: "terminal", Summary: "gate could not resolve repository roots", Details: []string{err.Error()}, Next: "repair the repository setup, then rerun the gate"}, true)
		} else {
			fmt.Fprintf(os.Stderr, "gate: %v\n", err)
		}
		return 12
	}
	flags, rest, err := ParseFlags(args)
	if err != nil {
		if containsJSON(args) {
			recovery.Emit(recovery.Report{Status: "blocked", Code: "gate.infrastructure", Owner: "user", Retry: "terminal", Summary: "gate arguments are invalid", Details: []string{err.Error()}, Next: "correct the command arguments"}, true)
		} else {
			fmt.Fprintf(os.Stderr, "gate: %v\n", err)
		}
		return 12
	}
	executable, err := os.Executable()
	if err != nil {
		return engineIdentityFailure(flags, fmt.Errorf("engine provenance: resolve executable: %w", err))
	}
	if err := verifyEngineIdentity(repoRoot, version, executable); err != nil {
		return engineIdentityFailure(flags, err)
	}
	kitMajor := kitver.Major(repoRoot)
	for _, r := range rest {
		if r == "--list-checks" {
			return listChecks(ctx, repoRoot, subDir, kitMajor)
		}
	}

	configPath := repoRoot + "/substrate.json"
	langmapPath := subDir + "/langmap.json"
	baselinePath := repoRoot + "/substrate-baseline.json"

	rc := RunPreflight(Preflight{
		SubDir:   subDir,
		RepoRoot: repoRoot,
		Config:   configPath,
		Langmap:  langmapPath,
		Baseline: baselinePath,
		Flags:    flags,
	})
	if rc != 0 {
		if flags.JSON {
			return emitFailure(flags, recovery.Report{Status: "blocked", Code: "gate.infrastructure", Owner: "user", Retry: "terminal", Summary: "gate preflight failed", Details: []string{"preflight rejected the gate inputs"}, Next: "repair the reported preflight issue, then rerun the gate"}, rc)
		}
		return rc
	}
	if flags.AcceptRegression && strings.Contains(","+flags.AcceptKeys+",", ",max_file_lines,") {
		const next = "max_file_lines is an informational measurement; accept oversized_files instead when a reviewed regression is unavoidable"
		report := recovery.Report{Status: "blocked", Code: "gate.budget-acceptance", Owner: "user", Retry: "terminal", Summary: "max_file_lines cannot be accepted as a regression", Details: []string{next}, Next: next}
		return emitFailure(flags, report, 1)
	}

	slopInputs, err := resolveSlopGateInputs(ctx, repoRoot, kitMajor)
	if err != nil {
		report := recovery.Report{Status: "blocked", Code: "gate.infrastructure", Owner: "user", Retry: "terminal", Summary: "gate could not resolve the slop comparison base", Details: []string{err.Error()}, Next: "make the reported revision available and rerun the gate"}
		return emitFailure(flags, report, 2)
	}
	var nativeCtx context.Context
	if slopInputs != nil {
		flags.slopV1 = true
		flags.slopHasBase = slopInputs.base.Tree != ""
		flags.slopReadOnly = slopInputs.candidate.Tree != ""
		if flags.slopReadOnly && flags.UpdateBaseline {
			return emitFailure(flags, recovery.Report{
				Status: "blocked", Code: "gate.ratchet", Owner: "user", Retry: "terminal",
				Summary: "CI cannot write the slop baseline", Details: []string{slopCeilingHelp},
				Next: "record the ceiling locally and commit it before pushing",
			}, 1)
		}
		slopInputs.writeBaseline = flags.UpdateBaseline
		slopInputs.adoptBaseline = flags.adoptsBaseline()
		if !flags.slopHasBase && flags.AcceptRegression {
			if flags.AcceptKeys == "" {
				slopInputs.acceptAll = true
			} else {
				for _, key := range strings.Split(flags.AcceptKeys, ",") {
					key = strings.TrimSpace(key)
					if isSlopMetric(key) {
						if slopInputs.acceptKeys == nil {
							slopInputs.acceptKeys = make(map[string]bool)
						}
						slopInputs.acceptKeys[key] = true
					}
				}
			}
		}
		nativeCtx = context.WithValue(ctx, gateBaseKey{}, slopInputs)
	}

	fileList := os.Getenv("SUBSTRATE_FILE_LIST")
	inventory, err := BuildInventory(repoRoot, subDir, fileList)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gate: %v\n", err)
		return 3
	}
	defer os.Remove(inventory)

	fullInventory := ""
	if kitMajor >= 1 {
		fullInventory = inventory
		if fileList != "" && (fileExists(repoRoot+"/.git") || fileExists(repoRoot+"/.jj")) {
			fullInventory, err = BuildInventory(repoRoot, subDir, "")
			if err != nil {
				fmt.Fprintf(os.Stderr, "gate: full %v\n", err)
				return 3
			}
			defer os.Remove(fullInventory)
		}
	}

	claimsOut := os.Getenv("SUBSTRATE_CLAIMS_OUT")
	claims, err := BuildClaims(repoRoot, langmapPath, configPath, inventory, claimsOut)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gate: %v\n", err)
		return 3
	}
	defer os.Remove(claims)

	specs, err := discoverChecks(repoRoot, subDir, kitMajor >= 1, slopInputs != nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gate: %v\n", err)
		return 3
	}

	gateStart := time.Now()
	logx.Out().Infof("substrate gate: %s (%d checks)", repoRoot, len(specs))

	ctxRun := RunContext{
		SubDir:            subDir,
		RepoRoot:          repoRoot,
		Config:            configPath,
		Langmap:           langmapPath,
		Baseline:          baselinePath,
		Inventory:         inventory,
		FullInventory:     fullInventory,
		Claims:            claims,
		nativeCtx:         nativeCtx,
		adoptSkippedTests: flags.UpdateBaseline && !flags.TightenBaseline && !flags.AcceptRegression && fileList == "",
	}

	claimsData, err := os.ReadFile(claims)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gate: reading CLAIMS: %v\n", err)
	}
	if err := RunChecks(&ctxRun, specs, claimsData); err != nil {
		fmt.Fprintf(os.Stderr, "gate: %v\n", err)
		return 3
	}
	if slopInputs != nil {
		for _, rules := range slopInputs.metricRules {
			if flags.slopMetrics == nil {
				flags.slopMetrics = rules
			} else {
				maps.Copy(flags.slopMetrics, rules)
			}
		}
	}

	var ratchetResult *RatchetResult
	metricsFile, err := os.CreateTemp("", "substrate-metrics-*")
	if err == nil {
		metricsPath := metricsFile.Name()
		for _, result := range ctxRun.Results {
			if result.Name == skippedTestsCheck && len(result.Metrics) > 0 {
				flags.nativeSkipMetrics = make(map[string]MetricRecord, len(result.Metrics))
				for _, record := range result.Metrics {
					flags.nativeSkipMetrics[record.Name] = record
				}
				break
			}
		}
		allMetrics, _ := CollectAllMetrics(ctxRun.Results, ctxRun.RunDir)
		for _, m := range allMetrics {
			if record, owned := flags.nativeSkipMetrics[m.Name]; owned {
				m = record
			}
			dir := m.Dir
			if dir == "" {
				dir = "lo"
			}
			fmt.Fprintf(metricsFile, `{"name":%q,"value":%s,"dir":"%s"}`+"\n", m.Name, string(m.RawValue), dir)
		}
		metricsFile.Close()

		metricsOut := os.Getenv("SUBSTRATE_METRICS_OUT")
		if metricsOut != "" {
			stagedMove(metricsPath, metricsOut)
		}

		var ratchetFailures int
		ratchetResult, ratchetFailures = RunRatchet(metricsPath, baselinePath, configPath, flags)
		if ratchetFailures > 0 {
			ctxRun.Failures += ratchetFailures
		}

		if flags.UpdateBaseline {
			if ctxRun.Failures > 0 {
				warn("refusing to update baseline with %d failing check(s) — fix detector failures; use --accept-regression only for metric regressions", ctxRun.Failures)
			} else {
				if WriteBaseline(baselinePath, metricsPath, configPath, flags, ratchetResult.AcceptedNow, ratchetResult.Tolerated) != 0 {
					ctxRun.Failures++
				}
			}
		}

		os.Remove(metricsPath)
	}
	defer os.RemoveAll(ctxRun.RunDir)

	took := FormatDuration(int(time.Since(gateStart).Milliseconds()))
	if ctxRun.Failures > 0 {
		warn("gate: %d check(s) failed (%s)", ctxRun.Failures, took)
		report := gateFailure(flags, ctxRun.Results, ratchetResult)
		if kitMajor >= 1 || slopInputs != nil {
			for _, check := range ctxRun.Results {
				if check.RC != 0 {
					report.FailedChecks = append(report.FailedChecks, check.Name)
				}
			}
		}
		return emitFailure(flags, report, 1)
	}
	successMsg("gate: all checks passed (%s)", took)
	return 0
}

func listChecks(ctx context.Context, repoRoot, subDir string, kitMajor int) int {
	slopV1 := kitMajor >= 1
	if !slopV1 {
		inputs, _ := resolveSlopGateInputs(ctx, repoRoot, kitMajor)
		slopV1 = inputs != nil
	}
	specs, err := discoverChecks(repoRoot, subDir, kitMajor >= 1, slopV1)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gate: %v\n", err)
		return 2
	}
	for _, s := range specs {
		kind := "[bash]"
		if s.Path == "" {
			kind = "[native]"
		}
		fmt.Printf("%s %s\n", kind, s.Name)
	}
	return 0
}
func containsJSON(args []string) bool {
	for _, arg := range args {
		if arg == "--json" {
			return true
		}
	}
	return false
}

func warn(format string, args ...interface{}) {
	logx.Err().Warnf(format, args...)
}

func info(format string, args ...interface{}) {
	logx.Err().Infof(format, args...)
}

func successMsg(format string, args ...interface{}) {
	logx.Err().Successf(format, args...)
}
