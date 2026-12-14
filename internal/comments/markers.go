package comments

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
)

type Marker struct {
	Name   string
	Line   int
	Kind   string
	Unused bool
}

type MarkerReport struct {
	Markers []Marker
	New     []Finding
}

func (s *Scanner) Markers(ctx context.Context, lm *config.LangMap, root string, files []string, preview bool) (MarkerReport, error) {
	var result MarkerReport
	if s.Scoped {
		if err := s.checkPolicy(); err != nil {
			return result, err
		}
	}
	var jobs []scanJob
	sources := make(map[string][]byte)
	for _, rel := range files {
		path := filepath.Join(root, rel)
		info, err := os.Lstat(path)
		if err != nil {
			return result, fmt.Errorf("markers: stat %s: %w", rel, err)
		}
		if !info.Mode().IsRegular() {
			continue
		}
		entry, ok := s.fileEntry(lm, rel, path)
		if !ok || !config.IsSourceMode(entry.Mode, true) || !s.cfg.ScopeAllows(rel, entry.Profile) {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return result, fmt.Errorf("markers: read %s: %w", rel, err)
		}
		if bytes.Contains(data, []byte("gate:allow-")) {
			jobs = append(jobs, scanJob{path: path, entry: entry})
			sources[path] = data
		}
	}
	astSet, err := s.extractAST(ctx, jobs, false)
	if err != nil {
		return result, err
	}
	bundles := map[string]*regexBundle{}
	for _, job := range jobs {
		source := string(sources[job.path])
		lines := splitSourceLines(source)
		matches := astSet[job.path]
		ast := legacyASTComments(matches)
		if s.Scoped {
			if err := validateASTSource(job.path, source, matches); err != nil {
				return result, err
			}
		}
		bundle, err := bundleFor(bundles, job.entry.Markers)
		if err != nil {
			return result, err
		}
		name := strings.TrimPrefix(job.path, root+"/")
		generated := false
		if s.Scoped {
			_, generated = GeneratedHeader(name, sources[job.path])
		}
		scan := func(scoped bool, without int) []Finding {
			if scoped && s.Scoped {
				if generated {
					return nil
				}
				return s.scanScoped(name, job.entry, source, matches, bundle, false, without, false).Findings
			}
			return scanLines(name, job.entry, lines, ast, bundle, s.allowTagsRe, scoped, without)
		}
		base := scan(true, 0)
		if preview {
			old := scan(false, 0)
			for _, finding := range base {
				if !slices.ContainsFunc(old, finding.sameDiagnostic) {
					result.New = append(result.New, finding)
				}
			}
			continue
		}
		if s.Scoped {
			spans, _ := extractSourceComments(name, source, lines, job.entry, matches, false)
			for _, span := range spans {
				for i, line := range span.lines {
					reportMarkers(&result, name, span.start+i, line.raw, base, scan)
				}
			}
			continue
		}
		var state *lmState
		var markerLines map[int]string
		if job.entry.Mode != "ast" {
			state = newLMState(job.entry)
		} else {
			markerLines = astMarkerLines(ast)
		}
		for i, line := range lines {
			comment := markerLines[i+1]
			if state != nil {
				comment, _ = state.scan(line)
			}
			reportMarkers(&result, name, i+1, comment, base, scan)
		}
	}
	return result, nil
}

func reportMarkers(result *MarkerReport, name string, line int, text string, base []Finding, scan func(bool, int) []Finding) {
	for _, kind := range markerRe.FindAllString(text, -1) {
		m := Marker{Name: name, Line: line, Kind: strings.TrimPrefix(kind, "gate:allow-")}
		if kind == commentMarker {
			m.Unused = true
			for _, finding := range scan(true, line) {
				if !slices.ContainsFunc(base, finding.sameDiagnostic) {
					m.Unused = false
					break
				}
			}
		}
		result.Markers = append(result.Markers, m)
	}
}

func astMarkerLines(ast map[int]string) map[int]string {
	lines := make(map[int]string)
	for n, text := range ast {
		if !strings.Contains(text, "gate:allow-") {
			continue
		}
		for i, line := range strings.Split(text, "\n") {
			if strings.Contains(line, "gate:allow-") {
				if prior := lines[n+i]; prior != "" {
					line = prior + " " + line
				}
				lines[n+i] = line
			}
		}
	}
	return lines
}
