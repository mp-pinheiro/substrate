package gate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

type unscannedPaths struct {
	literals map[string]bool
	globs    []unscannedGlob
}

type unscannedGlob struct {
	pattern  string
	segments []string
}

func newUnscannedPaths(entries []string) unscannedPaths {
	paths := unscannedPaths{literals: make(map[string]bool)}
	for _, entry := range entries {
		if !strings.ContainsAny(entry, `*?[\`) {
			paths.literals[entry] = true
			continue
		}
		glob := unscannedGlob{pattern: entry}
		if strings.Contains(entry, "**") {
			glob.segments = strings.Split(entry, "/")
		}
		paths.globs = append(paths.globs, glob)
	}
	return paths
}

func loadUnscanned(configPath string) unscannedPaths {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return unscannedPaths{}
	}
	var cfg struct {
		Unscanned []string `json:"unscanned"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return unscannedPaths{}
	}
	return newUnscannedPaths(cfg.Unscanned)
}

func (p unscannedPaths) match(name string) bool {
	if p.literals[name] {
		return true
	}
	for _, glob := range p.globs {
		if glob.match(name) {
			return true
		}
	}
	return false
}

func (g unscannedGlob) match(name string) bool {
	if matched, err := filepath.Match(g.pattern, name); err == nil && matched {
		return true
	}
	switch {
	case strings.HasPrefix(g.pattern, "*."):
		return strings.HasSuffix(name, g.pattern[1:])
	case g.segments != nil:
		return matchGlobstar(g.segments, strings.Split(name, "/"))
	case strings.HasSuffix(g.pattern, "/*"):
		return strings.HasPrefix(name, g.pattern[:len(g.pattern)-1])
	}
	return false
}

func matchGlobstar(pattern, name []string) bool {
	if len(pattern) == 0 {
		return len(name) == 0
	}
	if pattern[0] == "**" {
		for i := 0; i <= len(name); i++ {
			if matchGlobstar(pattern[1:], name[i:]) {
				return true
			}
		}
		return false
	}
	if len(name) == 0 {
		return false
	}
	if match, _ := filepath.Match(pattern[0], name[0]); !match {
		return false
	}
	return matchGlobstar(pattern[1:], name[1:])
}
