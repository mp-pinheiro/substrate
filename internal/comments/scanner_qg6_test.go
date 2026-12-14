package comments

import (
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestCurrentKubernetesMarkerFamilies(t *testing.T) {
	const activation = qgSlash + " +k8s:applyconfiguration-gen=false\n" + qgSlash + " +k8s:client-gen=false\n" + qgSlash + " +k8s:informer-gen=false\n" + qgSlash + " +k8s:lister-gen=false\n" + qgSlash + " +k8s:register-gen=true\n" + qgSlash + " +k8s:validation-gen=TypesWithField=TypeMeta\n" + qgSlash + " +k8s:validation-gen=TypesWithSuffix=Status\n" + qgSlash + " +groupGoName=Widgets\n\npackage v1\n"
	assertPolicyLines(t, "go", config.PolicyDirectives, "doc.go", activation, nil)
	for _, marker := range []string{
		`+k8s:maxProperties=10`, `+k8s:minProperties=1`, `+k8s:eq="Always"`, `+k8s:dependentRequired=foo`, `+k8s:dependentForbidden=foo`,
		`+k8s:monotonic`, `+k8s:customValidation`, `+k8s:modeDiscriminator`, `+k8s:validation-gen-deep-equal-func=equalWidget`,
		`+kubebuilder:selectablefield:JSONPath=".spec.color"`, `+operator-sdk:csv:customresourcedefinitions:displayName="Widget"`, `+controllertools:generateHelp:category="CRD processing"`,
	} {
		t.Run(marker, func(t *testing.T) {
			assertPolicyLines(t, "go", config.PolicyDirectives, "types.go", "package v1\n"+qgSlash+" "+marker+"\ntype Widget struct{}\n", nil)
		})
	}
}

func TestOpenAPIPlainMarkerForms(t *testing.T) {
	const extra = "package v1\n\n" + qgSlash + " +union\ntype Choice struct {\n  " + qgSlash + " +unionDiscriminator\n  Kind string\n  " + qgSlash + " +unionDeprecated\n  Old *string\n}\n\n" + qgSlash + " +validations=rule\ntype Name []string\n"
	assertPolicyLines(t, "go", config.PolicyDirectives, "types.go", extra, nil)
	assertPolicyLines(t, "go", config.PolicyDirectives, "body.go", "package v1\nfunc f() {\n  "+qgSlash+" +patchMergeKey=type\n}\n", []int{3})
}

func TestKubernetesGeneratorCommaValues(t *testing.T) {
	for _, marker := range []string{
		"+genclient:onlyVerbs=create,get", "+genclient:skipVerbs=get,update", "+genclient:onlyVerbs=deleteWithResult,deleteCollection,applyStatus", "+genclient:onlyVerbs=get",
		"+genclient:method=UpdateScale,verb=update,subresource=scale,input=Scale,result=Scale",
		"+k8s:deepcopy-gen=package,register", "+k8s:deepcopy-gen=package,register=false",
		"+k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object,fmt.Stringer",
		"+k8s:prerelease-lifecycle-gen:replacement=wardle.example.com,v1,Flunder",
		"+k8s:prerelease-lifecycle-gen:replacement=,v1,Pod",
	} {
		t.Run(marker, func(t *testing.T) {
			assertPolicyLines(t, "go", config.PolicyDirectives, "types.go", "package v1\n"+qgSlash+" "+marker+"\ntype Widget struct{}\n", nil)
		})
	}
	for _, marker := range []string{
		"+genclient:onlyVerbs=create,ship", "+genclient:onlyVerbs=create, get", "+genclient:skipVerbs=get,", "+genclient:onlyVerbs=",
		"+genclient:onlyVerbs=create,reason=the vendor needs this", "+k8s:deepcopy-gen=package,reason=\"This is for the old API\"",
		"+k8s:deepcopy-gen:interfaces=fmt.Stringer,maintain backwards compatibility",
		"+k8s:prerelease-lifecycle-gen:replacement=wardle.example.com,v1,Flunder,because this works around an issue",
	} {
		assertPolicyLines(t, "go", config.PolicyDirectives, "types.go", "package v1\n"+qgSlash+" "+marker+"\ntype Widget struct{}\n", []int{2})
	}
}

func TestValidationGenCodetagGrammar(t *testing.T) {
	for _, marker := range []string{
		`+k8s:beta(since: "1.38")=+k8s:required`,
		`+k8s:beta(since: "1.38")=+k8s:ifEnabled(Features)=+k8s:eachVal=+k8s:maxLength=32`,
		`+k8s:item(name: "cache", port: 0x50)=+k8s:immutable`,
		`+k8s:ifEnabled("FeatureX")=+k8s:eq="a\"b\\c"`,
		"+k8s:eq=`Always`", `+k8s:minimum=-2`, `+k8s:ifEnabled(Feature,)=+k8s:required`,
		`+k8s:optional()`, `+k8s:eq=true`,
	} {
		t.Run(marker, func(t *testing.T) {
			assertPolicyLines(t, "go", config.PolicyDirectives, "types.go", "package v1\ntype Widget struct {\n  "+qgSlash+" "+marker+"\n  Name string\n}\n", nil)
		})
	}
	for _, marker := range []string{
		`+k8s:beta(since: "1.38")=+k8s:note="Now we loop over the items and return the first match"`,
		`+k8s:beta(since: "1.38")=+k8s:required:note="This is unregistered"`,
		`+k8s:beta(since: "1.38")=+kubebuilder:object:root=true`,
		`+k8s:ifOptionEnabled(Feature)=+k8s:required`,
		`+k8s:beta(since: "1.38", other)=+k8s:required`, `+k8s:beta("1.38", "hint")=+k8s:required`,
		`+k8s:beta(since: )=+k8s:required`, `+k8s:beta(since: "1.38")= +k8s:required`,
		`+k8s:beta(since: "1.38")=+k8s:required # This is a temporary hack`,
		`+k8s:beta(since: "1.38")=+k8s:eq="not\nvalid"`, `+k8s:beta(since: "1.38")=+k8s:required=`,
	} {
		t.Run(marker, func(t *testing.T) {
			assertPolicyLines(t, "go", config.PolicyDirectives, "types.go", "package v1\n"+qgSlash+" "+marker+"\ntype Widget struct{}\n", []int{2})
		})
	}
	const nested = `+k8s:beta(since: "1.38")=+k8s:required`
	assertPolicyLines(t, "go", config.PolicyDirectives, "body.go", "package v1\nfunc f() {\n  "+qgSlash+" "+nested+"\n}\n", []int{3})
}
