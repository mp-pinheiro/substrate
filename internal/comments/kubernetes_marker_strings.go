package comments

import (
	"strings"
	"unicode"
)

type kubeValueKind uint8

const (
	kubeAtom kubeValueKind = iota
	kubeText
	kubeTextList
	kubeTextLists
	kubeAny
)

func kubeAnonymousMarkerValue(name string) kubeValueKind {
	if marker, ok := strings.CutPrefix(name, "+kubebuilder:validation:"); ok {
		marker = strings.TrimPrefix(marker, "items:")
		switch marker {
		case "Pattern", "Format", "Type":
			return kubeText
		case "AtMostOneOf", "ExactlyOneOf", "AtLeastOneOf":
			return kubeTextList
		case "Enum":
			return kubeAny
		}
	}
	switch name {
	case "+kubebuilder:default", "+kubebuilder:example", "+kubebuilder:title", "+k8s:validation:enum":
		return kubeAny
	case "+groupName", "+versionName", "+listMapKey", "+listType", "+mapType", "+structType", "+kubebuilder:ac:output:package",
		"+k8s:isSubresource", "+k8s:supportsSubresource", "+k8s:validation:format", "+k8s:validation:pattern",
		"+operator-sdk:gen-csv:customresourcedefinitions.displayName", "+operator-sdk:gen-csv:customresourcedefinitions.resources",
		"+operator-sdk:gen-csv:customresourcedefinitions.specDescriptors.displayName", "+operator-sdk:gen-csv:customresourcedefinitions.specDescriptors.x-descriptors",
		"+operator-sdk:gen-csv:customresourcedefinitions.statusDescriptors.displayName", "+operator-sdk:gen-csv:customresourcedefinitions.statusDescriptors.x-descriptors":
		return kubeText
	}
	return kubeAtom
}

func kubeNamedMarkerValue(marker, field string) kubeValueKind {
	switch marker {
	case "+kubebuilder:validation:XValidation", "+kubebuilder:validation:items:XValidation":
		return kubeTextField(field, "rule", "message", "messageExpression", "reason", "fieldPath")
	case "+kubebuilder:printcolumn":
		return kubeTextField(field, "name", "type", "description", "format", "JSONPath")
	case "+kubebuilder:resource":
		if kubeFieldIn(field, "shortName", "categories") {
			return kubeTextList
		}
		return kubeTextField(field, "path", "singular", "scope")
	case "+kubebuilder:selectablefield":
		return kubeTextField(field, "JSONPath")
	case "+kubebuilder:subresource:scale":
		return kubeTextField(field, "specpath", "statuspath", "selectorpath")
	case "+kubebuilder:deprecatedversion":
		return kubeTextField(field, "warning")
	case "+kubebuilder:metadata":
		if kubeFieldIn(field, "annotations", "labels") {
			return kubeTextList
		}
	case "+kubebuilder:externalDocs":
		return kubeTextField(field, "url", "description")
	case "+kubebuilder:rbac":
		if kubeFieldIn(field, "groups", "resources", "resourceNames", "verbs", "urls") {
			return kubeTextList
		}
		return kubeTextField(field, "namespace", "roleName")
	case "+kubebuilder:webhook":
		if kubeFieldIn(field, "groups", "resources", "verbs", "versions", "webhookVersions", "admissionReviewVersions") {
			return kubeTextList
		}
		return kubeTextField(field, "failurePolicy", "matchPolicy", "sideEffects", "name", "serviceName", "serviceNamespace", "path", "reinvocationPolicy", "url", "patch")
	case "+kubebuilder:webhookconfiguration":
		return kubeTextField(field, "name")
	case "+controllertools:generateHelp", "+controllertools:marker:generateHelp":
		return kubeTextField(field, "category")
	case "+operator-sdk:csv:customresourcedefinitions":
		switch field {
		case "resources":
			return kubeTextLists
		case "xDescriptors":
			return kubeTextList
		}
		return kubeTextField(field, "type", "displayName")
	}
	return kubeAtom
}

func kubeTextField(field string, names ...string) kubeValueKind {
	if kubeFieldIn(field, names...) {
		return kubeText
	}
	return kubeAtom
}

func kubeFieldIn(field string, names ...string) bool {
	for _, name := range names {
		if field == name {
			return true
		}
	}
	return false
}

func (kind kubeValueKind) element() kubeValueKind {
	switch kind {
	case kubeTextList:
		return kubeText
	case kubeTextLists:
		return kubeTextList
	}
	return kind
}

func kubeBareStringEnd(text string, inMap bool) int {
	for i, r := range text {
		if r == ',' || r == ';' || r == '}' || inMap && r == ':' || unicode.IsSpace(r) {
			return i
		}
	}
	return len(text)
}
