package gate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func check40DataValidity(ctx context.Context, inv []string, claims []byte, env map[string]string) (int, []MetricRecord, string, error) {
	repoRoot := env["REPO_ROOT"]
	configPath := env["CONFIG"]

	unscanned := loadUnscanned2(configPath)

	var findings []string
	rc := 0

	for _, f := range inv {
		if isUnscanned2(f, unscanned) {
			continue
		}
		if !strings.HasSuffix(f, ".json") {
			continue
		}
		fullPath := filepath.Join(repoRoot, f)
		data, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		if isJSONC(f) {
			data = stripJSONC(data)
		}
		if data == nil || !json.Valid(data) {
			findings = append(findings, fmt.Sprintf("invalid JSON: %s", f))
			rc = 1
		}
	}

	return rc, nil, strings.Join(findings, "\n"), nil
}

func isJSONC(path string) bool {
	base := filepath.Base(path)
	if strings.HasPrefix(base, "tsconfig") || strings.HasPrefix(base, "jsconfig") {
		return true
	}
	dir := filepath.Base(filepath.Dir(path))
	return dir == ".vscode" || base == "devcontainer.json" || base == ".devcontainer.json"
}

func stripJSONC(data []byte) []byte {
	data = bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))
	out := make([]byte, 0, len(data))
	pendingComma := -1
	var prev byte
	for i := 0; i < len(data); i++ {
		c := data[i]
		switch {
		case c == '"':
			start := i
			for i++; i < len(data) && data[i] != '"'; i++ {
				if data[i] == '\\' {
					i++
				}
			}
			if i >= len(data) {
				return nil
			}
			pendingComma = -1
			prev = '"'
			out = append(out, data[start:i+1]...)
		case c == '/' && i+1 < len(data) && data[i+1] == '/':
			for i < len(data) && data[i] != '\n' {
				i++
			}
			if i < len(data) {
				out = append(out, '\n')
			}
		case c == '/' && i+1 < len(data) && data[i+1] == '*':
			end := bytes.Index(data[i+2:], []byte("*/"))
			if end < 0 {
				return nil
			}
			i += end + 3
			out = append(out, ' ')
		case c == ',':
			pendingComma = -1
			if prev != 0 && prev != ',' && prev != '{' && prev != '[' && prev != ':' {
				pendingComma = len(out)
			}
			prev = c
			out = append(out, c)
		case c == '}' || c == ']':
			if pendingComma >= 0 {
				out[pendingComma] = ' '
			}
			pendingComma = -1
			prev = c
			out = append(out, c)
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			out = append(out, c)
		default:
			pendingComma = -1
			prev = c
			out = append(out, c)
		}
	}
	return out
}

func loadUnscanned2(configPath string) []string {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil
	}
	var cfg struct {
		Unscanned []string `json:"unscanned"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil
	}
	return cfg.Unscanned
}

func isUnscanned2(path string, patterns []string) bool {
	for _, p := range patterns {
		if matchUnscannedShell(p, path) {
			return true
		}
	}
	return false
}
