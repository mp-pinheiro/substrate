package verifier

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/bashglob"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/fastio"
)

type declaration struct {
	AskPaths  []string `json:"ask_paths"`
	Runner    string   `json:"runner"`
	TestFiles []string `json:"test_files"`
}

type source struct {
	profile string
	declaration
}

type Policy struct {
	cfg     *config.Config
	globs   []string
	sources []source
}

type Location struct {
	Path       string
	Line       int
	Marker     string
	Suppressed bool
}

func Load(profileDir string, cfg *config.Config) (*Policy, error) {
	p := &Policy{cfg: cfg}
	profiles := append([]string{"base"}, cfg.Profiles...)
	seen := make(map[string]bool, len(profiles))
	for _, name := range profiles {
		if seen[name] {
			continue
		}
		seen[name] = true
		if name == "." || name == ".." || filepath.Base(name) != name {
			return nil, fmt.Errorf("verifier policy: invalid profile name %q", name)
		}
		path := filepath.Join(profileDir, name, "profile.json")
		data, err := fastio.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("verifier policy: %w", err)
		}
		var raw struct {
			Verifier declaration `json:"verifier"`
		}
		if err := json.Unmarshal(data, &raw); err != nil {
			return nil, fmt.Errorf("verifier policy: parse %s: %w", path, err)
		}
		d := raw.Verifier
		for _, pattern := range d.AskPaths {
			if pattern == "" {
				return nil, fmt.Errorf("verifier policy: empty ask path in %s", path)
			}
			if !slices.Contains(p.globs, pattern) {
				p.globs = append(p.globs, pattern)
			}
		}
		if d.Runner == "" && len(d.TestFiles) == 0 {
			continue
		}
		switch d.Runner {
		case "go", "pytest", "javascript":
		default:
			return nil, fmt.Errorf("verifier policy: unknown runner %q in %s", d.Runner, path)
		}
		if len(d.TestFiles) == 0 || slices.Contains(d.TestFiles, "") {
			return nil, fmt.Errorf("verifier policy: missing test-file glob in %s", path)
		}
		p.sources = append(p.sources, source{profile: name, declaration: d})
	}
	return p, nil
}

func (p *Policy) AskGlobs() []string {
	return slices.Clone(p.globs)
}

func (p *Policy) Asks(rel string) bool {
	return matches(p.globs, rel)
}

func (p *Policy) HasTestRules() bool {
	return len(p.sources) > 0
}

func (p *Policy) Scans(rel string) bool {
	return p.runnerFor(rel) != ""
}

func (p *Policy) runnerFor(rel string) string {
	if strings.HasPrefix(rel, ".substrate/") || strings.Contains(rel, "/.substrate/") {
		return ""
	}
	for _, src := range p.sources {
		if matches(src.TestFiles, rel) && p.cfg.ScopeAllows(rel, src.profile) {
			return src.Runner
		}
	}
	return ""
}

func (p *Policy) Scan(repoRoot string, paths []string) ([]Location, error) {
	return p.scan(repoRoot, paths, false)
}

func (p *Policy) Suppressions(repoRoot string, paths []string) ([]Location, error) {
	return p.scan(repoRoot, paths, true)
}

func (p *Policy) scan(repoRoot string, paths []string, directives bool) ([]Location, error) {
	if !p.HasTestRules() {
		return nil, nil
	}
	var locations []Location
	for _, rel := range paths {
		runner := p.runnerFor(rel)
		if runner == "" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(repoRoot, rel))
		if err != nil {
			return nil, fmt.Errorf("verifier policy: read %s: %w", rel, err)
		}
		if directives && !bytes.Contains(data, []byte(allowSkipMarker)) {
			continue
		}
		if runner == "go" && !directives && !bytes.Contains(data, []byte("Skip")) {
			continue
		}
		var found []Location
		var allowed map[int]bool
		if runner == "go" {
			found, allowed, err = scanGo(rel, data)
			if err != nil {
				return nil, fmt.Errorf("verifier policy: %w", err)
			}
		} else {
			found, allowed = scanScript(rel, string(data), runner == "pytest")
		}
		if !directives {
			locations = append(locations, found...)
			continue
		}
		for _, loc := range found {
			if loc.Suppressed {
				allowed[loc.Line] = false
			}
		}
		start := len(locations)
		for line, unused := range allowed {
			locations = append(locations, Location{rel, line, allowSkipMarker, !unused})
		}
		slices.SortFunc(locations[start:], func(a, b Location) int { return a.Line - b.Line })
	}
	return locations, nil
}

func matches(globs []string, rel string) bool {
	for _, glob := range globs {
		if bashglob.Match(glob, rel) {
			return true
		}
	}
	return false
}
