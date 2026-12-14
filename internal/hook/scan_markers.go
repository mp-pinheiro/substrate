package hook

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mp-pinheiro/substrate/internal/policy"
	"github.com/mp-pinheiro/substrate/internal/slop"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type markerWarnings struct {
	output              *strings.Builder
	path, tree, session string
	edit                *scanApproval
}

func markerWarningsFor(output *strings.Builder, root, tree string, call *scanCall) *markerWarnings {
	path := filepath.Join(scanCacheFile(root+"|"+EngineVersion)+"-markers", "seen.json")
	warnings := &markerWarnings{output: output, path: path, tree: tree, session: call.session}
	if call.isEditTool() {
		approval := call.editApproval(root)
		warnings.edit = &approval
	}
	return warnings
}

func (w *markerWarnings) emit(rel string, markers []slop.Marker) {
	if len(markers) == 0 || w.edit != nil && !w.edit.covers(rel, policy.LevelAsk) {
		return
	}
	var copies map[string]int
	if len(markers) > 1 {
		copies = make(map[string]int)
	}
	now := time.Now()
	for _, marker := range markers {
		identity := marker.Token + "\x00" + strings.Join(strings.Fields(marker.Text), " ")
		ordinal := copies[identity]
		if copies != nil {
			copies[identity] = ordinal + 1
		}
		key := xshell.SHA256Bytes([]byte(w.session + "\x00" + w.tree + "\x00" + rel + "\x00" + identity + "\x00" + strconv.Itoa(ordinal)))
		if rememberReadNote(w.path, key, now) && w.edit == nil {
			fmt.Fprintf(w.output, "Warning: new %s at %s:%d: %s\n", marker.Token, rel, marker.Line, marker.Text)
		}
	}
}
