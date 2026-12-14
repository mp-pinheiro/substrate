package gate

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
)

type RatchetResult struct {
	AcceptedNow    []string
	Worse          []string
	Tolerated      []string
	Better         int
	BudgetWarn     []string
	FailureDetails []string
}

type slopMetricRule struct {
	source       string
	allowance    int
	hasAllowance bool
	adopting     bool
	recordable   bool
	preserve     bool
	writeCount   int
}

func isSlopMetric(name string) bool {
	return strings.HasPrefix(name, "comments:") || strings.HasPrefix(name, "prose:")
}

func moveSlopCeilings(metrics map[string]Number, dirs map[string]string, rules map[string]slopMetricRule) {
	for _, rule := range rules {
		if rule.source != "" {
			delete(metrics, rule.source)
			delete(dirs, rule.source)
		}
	}
	for name, rule := range rules {
		if rule.source == "" {
			continue
		}
		if rule.hasAllowance {
			metrics[name], _ = ParseNumber(strconv.AppendInt(nil, int64(rule.allowance), 10))
			dirs[name] = "lo"
		} else {
			delete(metrics, name)
			delete(dirs, name)
		}
	}
}

func applySlopWriteCounts(metrics map[string]Number, dirs map[string]string, rules map[string]slopMetricRule) {
	for name, rule := range rules {
		if rule.writeCount != 0 {
			metrics[name], _ = ParseNumber(strconv.AppendInt(nil, int64(rule.writeCount), 10))
			dirs[name] = "lo"
		}
	}
}

func RunRatchet(metricsOut, baselinePath, configPath string, flags PreflightFlags) (*RatchetResult, int) {
	result := &RatchetResult{}

	currentMetrics, currentDir, err := readMetricFile(metricsOut, true)
	if err != nil {
		detail := fmt.Sprintf("ratchet: cannot read metrics: %v", err)
		warn("%s", detail)
		result.FailureDetails = []string{detail}
		return result, 1
	}

	config := loadRatchetConfig(configPath)
	budgets := config.Budgets
	neverAccept := make(map[string]bool, len(config.Ratchet.NeverAccept))
	for _, key := range config.Ratchet.NeverAccept {
		neverAccept[key] = true
	}
	activeProfiles := make(map[string]bool, len(config.Profiles))
	for _, profile := range config.Profiles {
		activeProfiles[profile] = true
	}
	tolerance, err := parseTolerance(config.Ratchet.Tolerance)
	if err != nil {
		detail := fmt.Sprintf("ratchet: %v in substrate.json", err)
		warn("%s", detail)
		result.FailureDetails = []string{detail}
		return result, 1
	}

	_, statErr := os.Stat(baselinePath)
	initial := os.IsNotExist(statErr) && !flags.acceptsInitialDebt()
	if initial {
		total := len(currentMetrics)
		warn("ratchet: no baseline yet (%d metric(s) pending) — run --update-baseline on a green run to grandfather current debt", total)
		if !flags.slopV1 || flags.slopReadOnly || (!flags.slopHasBase && !flags.UpdateBaseline) {
			return result, 0
		}
	}

	baseMetrics, baseDir, err := loadBaseline(baselinePath, initial || flags.acceptsInitialDebt())
	if err != nil {
		detail := "ratchet: cannot read baseline metrics"
		warn("%s", detail)
		result.FailureDetails = []string{detail}
		return result, 1
	}
	moveSlopCeilings(baseMetrics, baseDir, flags.slopMetrics)
	if flags.UpdateBaseline {
		applySlopWriteCounts(currentMetrics, currentDir, flags.slopMetrics)
	}
	var missing []string
	for name := range baseMetrics {
		if name == "max_file_lines" || strings.Contains(name, ":") || baseDir[name] == "hi" {
			continue
		}
		if owner := metricProfileOwner(name); owner != "" && !activeProfiles[owner] {
			continue
		}
		if _, ok := currentMetrics[name]; !ok {
			missing = append(missing, fmt.Sprintf("%s: metric missing from current run — cannot pass blind", name))
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		for _, detail := range missing {
			warn("ratchet: %s", detail)
		}
		result.FailureDetails = append([]string(nil), missing...)
		return result, 1
	}

	var acceptSet map[string]bool
	if flags.AcceptRegression && flags.AcceptKeys != "" {
		acceptSet = make(map[string]bool)
		for _, key := range strings.Split(flags.AcceptKeys, ",") {
			acceptSet[strings.TrimSpace(key)] = true
		}
	}
	var worse, tolerated, recordable []string
	for name, cur := range currentMetrics {
		if _, owned := flags.nativeSkipMetrics[name]; name == "max_file_lines" || owned {
			continue
		}
		slopKey := flags.slopV1 && isSlopMetric(name)
		if initial && !slopKey {
			continue
		}
		dir := currentDir[name]
		if dir == "" {
			dir = baseDir[name]
		}
		if dir == "" {
			dir = "lo"
		}
		rule := flags.slopMetrics[name]
		base, ok := baseMetrics[name]
		if !ok {
			if rule.adopting {
				base = cur
			} else {
				base = Number{Sign: 0, Digits: "0", Exp: 0}
			}
		}
		slack := 0.0
		if ok {
			slack = tolerance[name]
		}
		curF := cur.Float64()
		baseF := base.Float64()
		budget := budgets[name]
		if slopKey {
			slack = 0
			if budget <= 0 || curF <= budget {
				if flags.slopReadOnly {
					continue
				}
				budget = 0
				if rule.recordable && !(flags.AcceptRegression && (flags.AcceptKeys == "" || acceptSet[name])) {
					recordable = append(recordable, name)
					continue
				}
			}
		}
		regressed := false
		drifted := false
		capMsg := ""

		if budget > 0 && dir != "hi" {
			regressed = curF > budget
			if curF > budget {
				capMsg = fmt.Sprintf(", hard cap %.0f — over cap", budget)
			} else {
				capMsg = fmt.Sprintf(", hard cap %.0f — %.0f under cap", budget, budget-curF)
			}
		} else if dir == "hi" {
			regressed = curF < baseF-slack-1e-9
			drifted = curF < baseF-1e-9
		} else {
			regressed = curF > baseF+slack+1e-9
			drifted = curF > baseF+1e-9
		}
		if regressed {
			bestText := string(base.Raw)
			if base.Raw == nil {
				bestText = "0"
			}
			if budget > 0 && dir != "hi" {
				bestText = fmt.Sprintf("%.0f", budget)
			}
			worse = append(worse, fmt.Sprintf("%s: %s (best %s%s)", name, string(cur.Raw), bestText, capMsg))
		} else if drifted {
			result.Tolerated = append(result.Tolerated, name)
			tolerated = append(tolerated, fmt.Sprintf("%s: %s (best %s, tolerance %s)", name, string(cur.Raw), string(base.Raw), strconv.FormatFloat(slack, 'g', -1, 64)))
		}
	}
	sort.Strings(worse)
	sort.Strings(tolerated)
	sort.Strings(result.Tolerated)
	result.Worse = append([]string(nil), worse...)
	result.FailureDetails = append([]string(nil), worse...)

	var better int
	for name := range baseMetrics {
		if _, owned := flags.nativeSkipMetrics[name]; name == "max_file_lines" || owned {
			continue
		}
		dir := currentDir[name]
		if dir == "" {
			dir = baseDir[name]
		}
		if dir == "" {
			dir = "lo"
		}
		cur, ok := currentMetrics[name]
		if !ok {
			continue
		}
		base := baseMetrics[name]
		curF := cur.Float64()
		baseF := base.Float64()
		if dir == "hi" {
			if curF > baseF+1e-9 {
				better++
			}
		} else if curF < baseF-1e-9 {
			better++
		}
	}

	var budgetWarn []string
	for name, cur := range currentMetrics {
		if _, owned := flags.nativeSkipMetrics[name]; owned {
			continue
		}
		budget, ok := budgets[name]
		if !ok || budget <= 0 {
			continue
		}
		curF := cur.Float64()
		if !math.IsInf(curF, 0) && curF/budget >= 0.8 {
			pct := int(curF * 100 / budget)
			budgetWarn = append(budgetWarn, fmt.Sprintf("%s: %s/%.0f (%d%% used)", name, string(cur.Raw), budget, pct))
		}
	}
	sort.Strings(budgetWarn)

	result.Better = better
	result.BudgetWarn = budgetWarn

	for _, bw := range budgetWarn {
		fmt.Println(bw)
	}
	if len(budgetWarn) > 0 {
		warn("ratchet: budget metric(s) at 80%%+ of cap — consider refactoring")
	}
	for _, line := range tolerated {
		fmt.Println(line)
	}
	if len(tolerated) > 0 {
		info("ratchet: %d metric(s) worse than baseline but within ratchet.tolerance (reported, not failing)", len(tolerated))
	}
	if len(recordable) > 0 {
		sort.Strings(recordable)
		info("slop: findings on unchanged text in %s; the next checkpoint records them", strings.Join(recordable, ", "))
	}

	if len(worse) > 0 {
		if flags.AcceptRegression && flags.AcceptKeys != "" {
			var accepted, rejected, neverAccepted []string
			for _, line := range worse {
				key := metricKey(line)
				if !acceptSet[key] {
					rejected = append(rejected, line)
					continue
				}
				if neverAccept[key] {
					neverAccepted = append(neverAccepted, line)
				} else {
					accepted = append(accepted, line)
					result.AcceptedNow = append(result.AcceptedNow, key)
				}
			}
			if len(neverAccepted) > 0 {
				for _, n := range neverAccepted {
					fmt.Println(n)
					key := metricKey(n)
					warn("FAIL ratchet: %s is never-acceptable (ratchet.never_accept in substrate.json) — fix the regression or change that policy in a separate reviewed commit", strings.TrimSpace(key))
				}
				result.Worse = worse
				return result, 1
			}
			if len(rejected) > 0 {
				for _, r := range rejected {
					fmt.Println(r)
				}
				warn("FAIL ratchet: non-accepted metrics regressed")
				result.Worse = worse
				return result, 1
			}
			if len(accepted) > 0 {
				for _, a := range accepted {
					fmt.Println(a)
				}
				warn("ratchet: accepted regression(s) per --accept-regression=%s", flags.AcceptKeys)
			}
		} else if flags.AcceptRegression {
			var neverAccepted []string
			for _, line := range worse {
				key := metricKey(line)
				if neverAccept[key] {
					neverAccepted = append(neverAccepted, line)
				} else {
					result.AcceptedNow = append(result.AcceptedNow, key)
				}
			}
			if len(neverAccepted) > 0 {
				for _, n := range neverAccepted {
					fmt.Println(n)
					key := metricKey(n)
					warn("FAIL ratchet: %s is never-acceptable (ratchet.never_accept in substrate.json) — fix the regression or change that policy in a separate reviewed commit", strings.TrimSpace(key))
				}
				result.Worse = worse
				return result, 1
			}
			for _, w := range worse {
				fmt.Println(w)
			}
			warn("ratchet: metrics regressed — explicit regression acceptance requested")
		} else {
			for _, w := range worse {
				fmt.Println(w)
			}
			warn("FAIL ratchet: metrics regressed beyond their grandfathered baseline")
			warn("ratchet: raising a ceiling is permanent and lands in the committed diff — cost the refactor before accepting (guides/working-with-the-gate.md, \"Accept or refactor\")")
			result.Worse = worse
			return result, 1
		}

	} else if better > 0 {
		info("ratchet: %d metric(s) improved on baseline — checkpoint locks them in automatically", better)
	} else if len(tolerated) == 0 && len(recordable) == 0 {
		successMsg("ratchet: all metrics at or better than baseline")
	}

	return result, 0
}
func metricKey(line string) string {
	index := strings.LastIndex(line, ": ")
	if index < 0 {
		return strings.TrimSpace(line)
	}
	return line[:index]
}

type ratchetConfig struct {
	Profiles []string           `json:"profiles"`
	Budgets  map[string]float64 `json:"budgets"`
	Ratchet  struct {
		NeverAccept []string        `json:"never_accept"`
		Tolerance   json.RawMessage `json:"tolerance"`
	} `json:"ratchet"`
}

func loadRatchetConfig(path string) ratchetConfig {
	var config ratchetConfig
	data, err := os.ReadFile(path)
	if err != nil {
		return config
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return ratchetConfig{}
	}
	return config
}

func parseTolerance(raw json.RawMessage) (map[string]float64, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("ratchet.tolerance must map metric keys to non-negative numbers")
	}
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	tolerance := make(map[string]float64, len(entries))
	for _, key := range keys {
		var value float64
		if err := json.Unmarshal(entries[key], &value); err != nil || value < 0 {
			return nil, fmt.Errorf("ratchet.tolerance.%s must be a non-negative number", key)
		}
		tolerance[key] = value
	}
	return tolerance, nil
}

func metricProfileOwner(name string) string {
	switch name {
	case "dead_code":
		return "python"
	case "dbt_undocumented":
		return "dbt"
	case "docs_unreachable_candidates", "docs_rumdl_candidates", "docs_vale_candidates", "docs_knip_candidates":
		return "docs"
	default:
		return ""
	}
}

func loadBaseline(path string, allowMissing bool) (map[string]Number, map[string]string, error) {
	data, err := os.ReadFile(path)
	if allowMissing && os.IsNotExist(err) {
		return make(map[string]Number), make(map[string]string), nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read baseline: %w", err)
	}
	var raw struct {
		Metrics   map[string]json.RawMessage `json:"metrics"`
		Direction map[string]string          `json:"direction"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, nil, fmt.Errorf("parse baseline: %w", err)
	}
	metrics := make(map[string]Number)
	for k, v := range raw.Metrics {
		n, err := ParseNumber(v)
		if err != nil {
			continue
		}
		metrics[k] = n
	}
	if raw.Direction == nil {
		raw.Direction = make(map[string]string)
	}
	return metrics, raw.Direction, nil
}
