package policy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"unicode"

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

func writesOnly(path string, raw []byte) bool {
	var call struct {
		Tool     string         `json:"tool_name"`
		Resolved bool           `json:"substrate_resolved_target"`
		Input    map[string]any `json:"tool_input"`
	}
	if json.Unmarshal(raw, &call) != nil {
		return false
	}
	names := []string{"file_path", "path", "notebook_path"}
	if call.Resolved {
		names = names[:1]
	}
	for _, key := range names {
		if name, given := call.Input[key]; given && name != path {
			return false
		}
	}
	switch call.Tool {
	case "Write", "Edit", "MultiEdit", "NotebookEdit":
		return plainPath(path)
	case "write":
		return plainOMPPath(path)
	case "edit":
		_, list := call.Input["edits"]
		_, alias := call.Input["_input"]
		patch, given := call.Input["input"]
		script, _ := patch.(string)
		return plainOMPPath(path) && !list && !alias && (!given || call.Resolved && plainScript(script))
	}
	return false
}

func plainPath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && strings.TrimSpace(path) == path &&
		!strings.ContainsFunc(path, func(r rune) bool { return !unicode.IsPrint(r) })
}

func plainOMPPath(path string) bool {
	return plainPath(path) && !strings.Contains(path, ":")
}

var scriptHeader = lazyre.MustCompile(`(?m)^@@:open.*$`)

func plainScript(script string) bool {
	if !strings.HasPrefix(script, "@@:open ") {
		return false
	}
	for _, row := range scriptHeader.FindAllString(script, -1) {
		if !plainOMPPath(strings.TrimPrefix(row, "@@:open ")) {
			return false
		}
	}
	return true
}
