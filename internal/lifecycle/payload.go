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

func toolPhaseFromPayload(payload []byte) (event, toolUseID string) {
	val, err := canonjson.Unmarshal(payload)
	if err != nil {
		return "", ""
	}
	obj, ok := val.(*canonjson.Object)
	if !ok {
		return "", ""
	}
	return objString(obj, "hook_event_name"), objString(obj, "tool_use_id")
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
