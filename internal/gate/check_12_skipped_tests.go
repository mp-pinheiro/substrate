package gate

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/verifier"
)

const (
	skippedTestsCheck   = "12-skipped-tests.sh"
	skippedTestsPrefix  = "skipped-tests:"
	skippedTestsAdopted = skippedTestsPrefix + "adopted"
)

func check12SkippedTests(_ context.Context, inv []string, _ []byte, env map[string]string) (int, []MetricRecord, string, error) {
	cfg, err := config.LoadConfig(env["CONFIG"])
	if err != nil {
		return 2, nil, "", fmt.Errorf("skipped tests: load config: %w", err)
	}
	policy, err := verifier.Load(filepath.Join(env["SUBSTRATE_DIR"], "profiles"), cfg)
	if err != nil {
		return 2, nil, "", fmt.Errorf("skipped tests: load profiles: %w", err)
	}
	locations, err := policy.Scan(env["REPO_ROOT"], inv)
	if err != nil {
		return 2, nil, "", fmt.Errorf("skipped tests: scan inventory: %w", err)
	}
	baseline, err := config.LoadBaseline(env["BASELINE"])
	if err != nil {
		return 2, nil, "", fmt.Errorf("skipped tests: load baseline: %w", err)
	}
	_, adopted := baseline.Metrics[skippedTestsAdopted]
	adopting := !adopted && env["SUBSTRATE_ADOPT_SKIPPED_TESTS"] == "1"
	var metrics []MetricRecord
	byFile := make(map[string][]verifier.Location)
	for _, loc := range locations {
		if !loc.Suppressed {
			byFile[loc.Path] = append(byFile[loc.Path], loc)
		}
	}
	for _, f := range inv {
		if _, reviewed := baseline.Metrics[skippedTestsPrefix+f]; !reviewed {
			continue
		}
		if _, found := byFile[f]; !found && policy.Scans(f) {
			byFile[f] = nil
		}
	}
	var files []string
	for f := range byFile {
		files = append(files, f)
	}
	sort.Strings(files)
	var output strings.Builder
	adoptionNeeded := false
	for _, f := range files {
		key := skippedTestsPrefix + f
		allowance, err := baseline.Allowance(key)
		if err != nil {
			return 2, nil, "", fmt.Errorf("skipped tests: read ceiling for %s: %w", f, err)
		}
		_, reviewed := baseline.Metrics[key]
		found := byFile[f]
		metrics = append(metrics, MetricRecord{key, []byte(strconv.Itoa(len(found))), "lo"})
		if len(found) <= allowance || adopting && !reviewed {
			continue
		}
		adoptionNeeded = adoptionNeeded || !reviewed && !adopted
		for _, loc := range found {
			fmt.Fprintf(&output, "%s:%d: %s (skipped-test markers: %d, ceiling %d)\n", f, loc.Line, loc.Marker, len(found), allowance)
		}
	}
	if output.Len() == 0 {
		if adopted || policy.HasTestRules() && os.Getenv("SUBSTRATE_FILE_LIST") == "" {
			metrics = append(metrics, MetricRecord{skippedTestsAdopted, []byte("1"), "lo"})
		}
		return 0, metrics, "", nil
	}
	output.WriteString("Restore the verifier or use a reviewed gate:allow-skip on the same line as an intentional exception.\n")
	if adoptionNeeded {
		output.WriteString("To adopt existing skipped-test debt once, review the findings and run substrate gate --update-baseline (or pass --accept-baseline to substrate update).\n")
	}
	return 1, metrics, output.String(), nil
}
