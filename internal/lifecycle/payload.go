package lifecycle

import (
	"bytes"
	"strconv"

	"github.com/mp-pinheiro/substrate/internal/canonjson"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

// sessionFromPayload mirrors `jq -r '.session_id // empty'`; a non-object,
// non-null top level is malformed because jq can't index a scalar.
func sessionFromPayload(payload []byte) (session string, malformed bool) {
	trimmed := bytes.TrimSpace(payload)
	if len(trimmed) == 0 {
		return "", false
	}
	val, err := canonjson.Unmarshal(payload)
	if err != nil {
		return "", true
	}
	switch v := val.(type) {
	case nil:
		return "", false
	case *canonjson.Object:
		return xshell.CleanCommandSubst(jqRawSessionID(v)), false
	default:
		return "", true
	}
}

type toolPhase struct {
	event, id, cwd string
	files          []string
}

func toolPhaseFromPayload(payload []byte) toolPhase {
	val, err := canonjson.Unmarshal(payload)
	if err != nil {
		return toolPhase{}
	}
	obj, ok := val.(*canonjson.Object)
	if !ok {
		return toolPhase{}
	}
	input := objObject(obj, "tool_input")
	files := objStringArray(input, "paths")
	for _, key := range []string{"file_path", "notebook_path"} {
		if path := objString(input, key); path != "" {
			files = append(files, path)
		}
	}
	return toolPhase{event: objString(obj, "hook_event_name"), id: objString(obj, "tool_use_id"), cwd: objString(obj, "cwd"), files: files}
}

func jqRawSessionID(obj *canonjson.Object) string {
	v, ok := obj.Get("session_id")
	if !ok {
		return ""
	}
	switch t := v.(type) {
	case nil:
		return ""
	case bool:
		if !t {
			return ""
		}
		return "true"
	case string:
		return t
	case int64:
		return strconv.FormatInt(t, 10)
	default:
		b, err := canonjson.Marshal(v)
		if err != nil {
			return ""
		}
		return string(b)
	}
}
