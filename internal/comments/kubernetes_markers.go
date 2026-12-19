package comments

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

var (
	kubeMarkerName   = lazyre.MustCompile(`^\+` + identifier + `(?:[.:-][\pL\pN_]+)*`)
	kubeMarkerField  = lazyre.MustCompile(`^` + identifier + `[ \t]*=`)
	kubeMarkerAtom   = lazyre.MustCompile(`^[\pL\pN_./+*?@%~!-]+`)
	kubeScaffoldName = lazyre.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z][a-z0-9]*){0,3}$`)
)

const kubeScaffoldPrefix = "+kubebuilder:scaffold:"

func kubebuilderScaffoldMarker(path, source, raw, name string) bool {
	if !kubeScaffoldName.MatchString(name) || strings.TrimSpace(source) != raw {
		return false
	}
	switch filepath.Ext(path) {
	case ".go":
		return strings.HasPrefix(raw, "//")
	case ".yml", ".yaml":
		return strings.HasPrefix(raw, "#")
	}
	return false
}

func kubernetesMarker(body string, site goCommentKind) bool {
	if site&(goKubeSite|goKubeEnumSite|goKubeDeprecatedSite) == 0 || !strings.HasPrefix(body, "+") {
		return false
	}
	head, payload, assigned := strings.Cut(body, "=")
	switch head {
	case "+k8s:deprecated":
		return assigned && site&goKubeDeprecatedSite != 0 && kubeDeprecatedField(payload)
	case "+featureGate":
		return assigned && site&(goKubeSite|goKubeEnumSite) != 0 && kubeCommaValues(payload, kubeIdentifier.MatchString)
	}
	if site&goKubeSite == 0 {
		return false
	}
	if strings.HasPrefix(head, "+protobuf.") {
		return assigned && protobufMarker(head, payload)
	}
	name := kubeMarkerName.FindString(body)
	if name == "" {
		return false
	}
	rest := body[len(name):]
	if short, ok := strings.CutPrefix(name, "+k8s:"); ok && validationGenTag(short) {
		return validationGenMarker(rest)
	}
	if !knownKubernetesMarker(name[1:]) {
		return false
	}
	switch name {
	case "+default":
		return assigned && head == name && kubeDefaultValue(payload)
	case "+kubebuilder:default":
		if assigned && (head == name || head == name+":") && kubeDefaultValue(payload) {
			return true
		}
	case "+groupName":
		if rest == "=" {
			return true
		}
	case "+patchStrategy":
		return assigned && head == name && kubePatchStrategy(payload)
	case "+genclient:onlyVerbs", "+genclient:skipVerbs":
		return kubeListMarker(rest, clientGenVerb)
	case "+k8s:deepcopy-gen":
		if value, options, comma := strings.Cut(rest, ","); comma {
			return (value == "=package" || value == "=true" || value == "=false") && kubeCommaValues(options, deepcopyGenOption)
		}
	case "+k8s:deepcopy-gen:interfaces":
		return kubeListMarker(rest, kubeQualifiedName.MatchString)
	case "+k8s:prerelease-lifecycle-gen:replacement":
		return lifecycleReplacement.MatchString(rest)
	case "+k8s:validation-gen":
		if validationGenTypeFilter.MatchString(rest) {
			return true
		}
	}
	if rest == "" {
		return true
	}
	rest, ok := strings.CutPrefix(strings.TrimPrefix(rest, ":"), "=")
	if !ok {
		return false
	}
	structMarker := name
	valueKind := kubeAnonymousMarkerValue(name)
	if colon := strings.LastIndexByte(name, ':'); colon >= 0 {
		structMarker = name[:colon]
		if valueKind == kubeAtom {
			valueKind = kubeNamedMarkerValue(structMarker, name[colon+1:])
		}
	}
	for {
		rest, ok = kubeMarkerValue(rest, valueKind, false)
		if !ok {
			return false
		}
		if rest == "" {
			return true
		}
		if rest[0] != ',' {
			return false
		}
		rest = strings.TrimSpace(rest[1:])
		field := kubeMarkerField.FindString(rest)
		if field == "" {
			return false
		}
		valueKind = kubeNamedMarkerValue(structMarker, strings.TrimSpace(field[:len(field)-1]))
		rest = rest[len(field):]
	}
}

func knownKubernetesMarker(name string) bool {
	prefix, suffix, namespaced := strings.Cut(name, ":")
	if namespaced {
		if prefix == "genclient" {
			switch suffix {
			case "nonNamespaced", "noVerbs", "onlyVerbs", "skipVerbs", "noStatus", "readonly", "method":
				return true
			}
			return false
		}
		family, _, _ := strings.Cut(suffix, ":")
		return knownGeneratorMarkerFamily(prefix, family)
	}
	switch name {
	case "genclient", "groupGoName", "groupName", "versionName", "optional", "required", "listType", "listMapKey", "mapType", "structType",
		"nullable", "default", "enum", "union", "unionDeprecated", "unionDiscriminator", "protobuf",
		"patchMergeKey", "patchStrategy", "validations":
		return true
	}
	return false
}

func knownGeneratorMarkerFamily(namespace, family string) bool {
	switch namespace {
	case "kubebuilder":
		switch family {
		case "ac", "default", "deprecatedversion", "example", "externalDocs", "metadata", "object", "printcolumn", "pruning", "rbac", "resource",
			"selectablefield", "skip", "skipversion", "storageversion", "subresource", "title", "unservedversion", "validation", "webhook", "webhookconfiguration":
			return true
		}
	case "k8s":
		switch family {
		case "applyconfiguration-gen", "client-gen", "conversion-fn", "conversion-gen", "conversion-gen-external-types", "deepcopy-gen",
			"defaulter-gen", "defaulter-gen-input", "informer-gen", "isSubresource", "lister-gen", "openapi-gen", "openapi-model-package",
			"prerelease-lifecycle-gen", "protobuf-gen", "register-gen", "supportsSubresource", "validation",
			"validation-gen", "validation-gen-deep-equal-func", "validation-gen-input", "validation-gen-nolint",
			"validation-gen-scheme-registry", "validation-gen-test-fixture", "validation-gen-test-targets":
			return true
		}
	case "operator-sdk":
		return family == "csv" || family == "gen-csv"
	case "controllertools":
		return family == "generateHelp" || family == "marker"
	}
	return false
}

func kubeMarkerValue(text string, kind kubeValueKind, inMap bool) (string, bool) {
	switch kind {
	case kubeText:
		return kubeMarkerItem(text, kind, inMap)
	case kubeTextList, kubeTextLists:
		text = strings.TrimSpace(text)
		if strings.HasPrefix(text, "{") {
			return kubeMarkerItem(text, kind, inMap)
		}
		kind = kind.element()
	}
	rest, ok := kubeMarkerItem(text, kind, inMap)
	for ok && strings.HasPrefix(rest, ";") {
		rest, ok = kubeMarkerItem(rest[1:], kind, inMap)
	}
	return rest, ok
}

func kubeMarkerItem(text string, kind kubeValueKind, inMap bool) (string, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", false
	}
	switch text[0] {
	case '"', '`':
		if kind == kubeAtom {
			return "", false
		}
		quoted, err := strconv.QuotedPrefix(text)
		return strings.TrimSpace(text[len(quoted):]), err == nil
	case '{':
		if kind != kubeText {
			return kubeMarkerCollection(text[1:], kind)
		}
	}
	if kind != kubeAtom {
		n := kubeBareStringEnd(text, inMap)
		return strings.TrimSpace(text[n:]), n != 0
	}
	atom := kubeMarkerAtom.FindString(text)
	return strings.TrimSpace(text[len(atom):]), atom != ""
}

func kubeMarkerCollection(rest string, kind kubeValueKind) (string, bool) {
	elem := kind.element()
	mapKeys := elem == kind
	rest = strings.TrimSpace(rest)
	for rest != "" && rest[0] != '}' {
		var ok bool
		rest, ok = kubeMarkerValue(rest, elem, mapKeys)
		if ok && mapKeys && strings.HasPrefix(rest, ":") {
			rest, ok = kubeMarkerValue(rest[1:], elem, false)
		}
		if !ok {
			return "", false
		}
		if !strings.HasPrefix(rest, ",") {
			break
		}
		rest = strings.TrimSpace(rest[1:])
	}
	after, ok := strings.CutPrefix(rest, "}")
	return strings.TrimSpace(after), ok
}
