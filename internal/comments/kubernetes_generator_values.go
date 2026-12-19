package comments

import (
	"strings"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

var (
	kubeQualifiedName      = lazyre.MustCompile(`^[\pL\pN_.~+-]+(?:/[\pL\pN_.~+-]+)*\.[\pL_][\pL\p{Nd}_]*$`)
	lifecycleReplacement    = lazyre.MustCompile(`^=[a-z0-9.-]*,v[a-z0-9]*,[A-Z][A-Za-z0-9_]*$`)
	validationGenTypeFilter = lazyre.MustCompile(`^=TypesWith(?:Field|Suffix)=` + identifier + `$`)
)

func kubeListMarker(rest string, accepts func(string) bool) bool {
	values, ok := strings.CutPrefix(rest, "=")
	return ok && kubeCommaValues(values, accepts)
}

func kubeCommaValues(values string, accepts func(string) bool) bool {
	for {
		value, remaining, more := strings.Cut(values, ",")
		if !accepts(value) {
			return false
		}
		if !more {
			return true
		}
		values = remaining
	}
}

func clientGenVerb(value string) bool {
	switch value {
	case "apply", "applyStatus", "create", "delete", "deleteCollection", "deleteWithResult", "get", "list", "patch", "update", "updateStatus", "watch":
		return true
	}
	return false
}

func deepcopyGenOption(value string) bool {
	switch value {
	case "register", "register=true", "register=false":
		return true
	}
	return false
}
