package comments

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

const (
	protoIdent     = `[A-Za-z_][A-Za-z0-9_]*`
	protoFullIdent = protoIdent + `(?:\.` + protoIdent + `)*`
)

var (
	kubeIdentifier    = lazyre.MustCompile(`^` + identifier + `$`)
	protobufOptionKey = lazyre.MustCompile(`^(?:` + protoIdent + `|\(` + protoFullIdent + `\))(?:\.` + protoIdent + `)*$`)
	protobufScalar    = lazyre.MustCompile(`^(?:\.?` + protoFullIdent + `|[+-]?(?:0[xX][0-9a-fA-F]+|(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?|inf|nan))$`)
)

func kubeDefaultValue(value string) bool {
	if json.Valid([]byte(value)) {
		return true
	}
	ref, ok := strings.CutPrefix(value, "ref(")
	if !ok {
		return false
	}
	ref, ok = strings.CutSuffix(ref, ")")
	return ok && (kubeIdentifier.MatchString(ref) || kubeQualifiedName.MatchString(ref))
}

func kubePatchStrategy(value string) bool {
	switch value {
	case "merge", "replace", "retainKeys", "merge,retainKeys", "retainKeys,merge", "replace,retainKeys", "retainKeys,replace":
		return true
	}
	return false
}

func kubeDeprecatedField(value string) bool {
	name, option, comma := strings.Cut(value, ",")
	if !kubeIdentifier.MatchString(name) {
		return false
	}
	if !comma {
		return true
	}
	number, ok := strings.CutPrefix(option, "protobuf=")
	if !ok {
		return false
	}
	tag, err := strconv.ParseUint(number, 10, 29)
	return err == nil && tag != 0
}

func protobufMarker(name, value string) bool {
	switch name {
	case "+protobuf.nullable", "+protobuf.options.marshal", "+protobuf.options.(gogoproto.goproto_stringer)":
		return value == "true" || value == "false"
	case "+protobuf.as", "+protobuf.embed":
		return kubeIdentifier.MatchString(value) || kubeQualifiedName.MatchString(value)
	}
	option, ok := strings.CutPrefix(name, "+protobuf.options.")
	return ok && protobufOptionKey.MatchString(option) && protobufScalar.MatchString(value)
}
