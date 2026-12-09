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
	var jobs []scanJob
	sources := make(map[string][]string)
	for _, rel := range files {
		path := filepath.Join(root, rel)
		info, err := os.Lstat(path)
		if err != nil {
			return result, fmt.Errorf("markers: stat %s: %w", rel, err)
		}
		if !info.Mode().IsRegular() {
			continue
		}
		entry, ok := lm.EntryFor(path)
		if !ok || entry.Mode == "exempt" || !s.cfg.ScopeAllows(rel, entry.Profile) {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return result, fmt.Errorf("markers: read %s: %w", rel, err)
		}
		if bytes.Contains(data, []byte("gate:allow-")) {
			jobs = append(jobs, scanJob{path: path, entry: entry})
			sources[path] = splitBashLines(data)
		}
	}
	astSet, err := s.extractAST(ctx, jobs)
	if err != nil {
		return result, err
	}
	bundles := map[string]*regexBundle{}
	for _, job := range jobs {
		lines := sources[job.path]
		ast := astSet[job.path]
		bundle, err := bundleFor(bundles, job.entry.Markers)
		if err != nil {
			return result, err
		}
		name := strings.TrimPrefix(job.path, root+"/")
		scan := func(scoped bool, without int) []Finding {
			return scanLines(name, job.entry, lines, ast, bundle, s.allowTagsRe, scoped, without)
		}
		base := scan(true, 0)
		if preview {
			old := scan(false, 0)
			for _, finding := range base {
				if !slices.Contains(old, finding) {
					result.New = append(result.New, finding)
				}
			}
			continue
		}
		var state *lmState
		if job.entry.Mode != "ast" {
			state = newLMState(job.entry)
		}
		for i, line := range lines {
			comment, _ := extractComment(job.entry.Mode, line, i+1, ast, state, true)
			for _, kind := range markerRe.FindAllString(comment, -1) {
				m := Marker{Name: name, Line: i + 1, Kind: strings.TrimPrefix(kind, "gate:allow-")}
				if kind == commentMarker {
					m.Unused = true
					for _, finding := range scan(true, i+1) {
						if !slices.Contains(base, finding) {
							m.Unused = false
							break
						}
					}
				}
				result.Markers = append(result.Markers, m)
			}
		}
	}
	return result, nil
}
