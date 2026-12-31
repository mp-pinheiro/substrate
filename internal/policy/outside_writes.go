package policy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

func inOtherCheckout(path string) bool {
	exists := func(dir, name string) bool {
		_, err := os.Stat(filepath.Join(dir, name))
		return err == nil
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if exists(dir, ".substrate/VERSION") || exists(dir, "substrate.json") && (exists(dir, ".git") || exists(dir, ".jj")) {
			return true
		}
		if dir == filepath.Dir(dir) {
			return false
		}
	}
}

func outsideWriteDecision(path string, raw []byte) Decision {
	var call struct {
		Tool     string         `json:"tool_name"`
		Resolved bool           `json:"substrate_resolved_target"`
		Input    map[string]any `json:"tool_input"`
	}
	if json.Unmarshal(raw, &call) != nil {
		return outsideWriteHint(path)
	}
	names := []string{"file_path", "path", "notebook_path"}
	if call.Resolved {
		names = names[:1]
	}
	for _, key := range names {
		if name, given := call.Input[key]; given && name != path {
			return outsideWriteHint(path)
		}
	}
	switch call.Tool {
	case "Write", "Edit", "MultiEdit", "NotebookEdit":
		return outsidePathDecision(path, false)
	case "write":
		return outsidePathDecision(path, true)
	case "edit":
		if d := outsidePathDecision(path, true); d.Level == LevelBlock {
			return d
		}
		_, list := call.Input["edits"]
		_, alias := call.Input["_input"]
		patch, given := call.Input["input"]
		script, _ := patch.(string)
		switch {
		case list || alias:
		case !given:
			return allow()
		case call.Resolved && strings.HasPrefix(script, "@@:open "):
			for _, row := range scriptHeader.FindAllString(script, -1) {
				if d := outsidePathDecision(strings.TrimPrefix(row, "@@:open "), true); d.Level == LevelBlock {
					return d
				}
			}
			return allow()
		}
	}
	return outsideWriteHint(path)
}

func outsideWriteHint(path string) Decision {
	return block("blocked: %s is outside the repository; change it with the write tool, using exactly this absolute path\n", path)
}

func outsidePathDecision(path string, omp bool) Decision {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return outsideWriteHint(path)
	}
	i := strings.IndexFunc(path, func(r rune) bool { return !unicode.IsPrint(r) })
	if i < 0 && strings.HasSuffix(path, " ") {
		i = len(path) - 1
	}
	if i >= 0 {
		r, _ := utf8.DecodeRuneInString(path[i:])
		return block("blocked: %q contains a disallowed character (U+%04X). Ask the user to choose a path without that character.\n", path, r)
	}
	if omp && strings.Contains(path, ":") {
		return block("blocked: %q contains a colon (:), which omp treats as a member separator. Ask the user to choose a path without a colon.\n", path)
	}
	return allow()
}

var scriptHeader = lazyre.MustCompile(`(?m)^@@:open.*$`)
