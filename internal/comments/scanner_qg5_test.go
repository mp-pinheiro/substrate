package comments

import (
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestKubebuilderScaffoldMarkerNameShape(t *testing.T) {
	const prefix = "+kubebuilder:scaffold:"
	for _, tc := range []struct {
		name string
		want []int
	}{
		{"builder", nil},
		{"e2e-metrics-webhooks-readiness", nil},
		{"now-we-loop-over-the-items-and-return-the-first-match", []int{3}},
		{"e2e-HTTP-readiness", []int{3}},
		{"e2e_metrics-readiness", []int{3}},
		{"e2e.metrics-readiness", []int{3}},
		{"e2e-metrics--readiness", []int{3}},
		{"e2e-metrics-readiness-", []int{3}},
		{"e2e:metrics", []int{3}},
		{"e2e-métrics", []int{3}},
		{"", []int{3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "package main\nfunc main() {\n  " + qgSlash + " " + prefix + tc.name + "\n}\n"
			assertPolicyLines(t, "go", config.PolicyDirectives, "main.go", source, tc.want)
		})
	}
	assertPolicyLines(t, "base", config.PolicyDirectives, "values.yaml", "replicas: 3\n"+qgHash+" "+prefix+"we-run-three-replicas-because-the-vendor-drops-one-node-every-night\nimage: app:1.0\n", []int{2})
}

func TestKubernetesMarkersRequireRealFamilies(t *testing.T) {
	for _, marker := range []string{
		`+kubebuilder:note="Now we loop over the items and return the first match"`,
		`+kubebuilder:comment="This is a temporary hack until the vendor fixes the API"`,
		`+kubebuilder:validationDescription:Format="This isn't a validation family"`,
		`+k8s:now-we-loop-over-the-items-and-return-the-first-match`,
		`+operator-sdk:note="This is a hand-written note"`,
		`+controllertools:note="This is a hand-written note"`,
	} {
		assertPolicyLines(t, "go", config.PolicyDirectives, "types.go", "package sample\n\n"+qgSlash+" "+marker+"\ntype Example struct{}\n", []int{3})
	}
	for _, tc := range []struct{ name, marker, upstream string }{
		{"CRD validation", `+kubebuilder:validation:XValidation:rule="self.size() > 0",message="at least one value is required"`, "https://github.com/kubernetes-sigs/controller-tools/blob/v0.19.0/pkg/crd/markers/validation.go"},
		{"CRD topology", "+kubebuilder:object:root=true", "https://github.com/kubernetes-sigs/controller-tools/blob/v0.19.0/pkg/object/gen.go"},
		{"RBAC", "+kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch", "https://github.com/kubernetes-sigs/controller-tools/blob/v0.19.0/pkg/rbac/parser.go"},
		{"Deepcopy", "+k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object", "https://github.com/kubernetes/code-generator/blob/v0.34.0/cmd/deepcopy-gen/generators/deepcopy.go"},
		{"OpenAPI", "+k8s:openapi-gen=true", "https://github.com/kubernetes/kube-openapi/blob/f3f2b991d03b/pkg/generators/openapi.go"},
		{"Declarative validation", "+k8s:maxLength=32", "https://github.com/kubernetes/code-generator/blob/v0.36.0/cmd/validation-gen/validators/limits.go"},
		{"Operator SDK", `+operator-sdk:gen-csv:customresourcedefinitions.displayName="Cache App"`, "https://github.com/operator-framework/operator-sdk/blob/v0.19.0/website/content/en/docs/golang/references/markers.md"},
		{"Operator SDK CSV", `+operator-sdk:csv:customresourcedefinitions:displayName="Cache App"`, "https://github.com/operator-framework/operator-sdk/blob/v1.40.0/internal/generate/clusterserviceversion/bases/definitions/markers.go"},
		{"Controller tooling", `+controllertools:marker:generateHelp:category="CRD processing"`, "https://github.com/kubernetes-sigs/controller-tools/blob/v0.19.0/pkg/crd/markers/topology.go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Log(tc.upstream)
			assertPolicyLines(t, "go", config.PolicyDirectives, "types.go", "package sample\n\n"+qgSlash+" "+tc.marker+"\ntype Example struct{}\n", nil)
		})
	}
}

const qgDeclarationDoc = "/" + "**\n * The connection stays idle until the first request.\n * Tests inject their own transport, so initialization\n * must not open a socket here.\n */"

func TestJSDocBeforeAssignmentsAndReturnedDefinitions(t *testing.T) {
	for _, tc := range []struct{ name, path, following string }{
		{"constructor property", "ctor.js", "this.x = new Map();"},
		{"prototype property", "ctor.js", "Foo.prototype.y = function() {};"},
		{"computed property", "ctor.js", "Foo.prototype['y'] = function() {};"},
		{"CommonJS export", "ctor.js", "exports.x = run;"},
		{"CommonJS module export", "ctor.js", "module.exports = run;"},
		{"parenthesized assignment", "ctor.js", "(exports.x = run);"},
		{"returned function", "wrap.ts", "return function run(): void {};"},
		{"returned arrow", "wrap.ts", "return (() => 42);"},
		{"returned generator", "wrap.js", "return function* items() { yield 1; };"},
		{"returned class", "wrap.js", "return class Reader {};"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertAllowedLocalJSDoc(t, tc.path, qgDeclarationDoc+"\n  "+tc.following)
		})
	}
}

func TestJSDocAcrossMachineDirectiveLines(t *testing.T) {
	for _, gap := range []string{
		qgSlash + " eslint-disable-next-line prefer-const",
		qgSlash + " eslint-disable-next-line prefer-const -- fixture storage",
		qgSlash + " @ts-expect-error alternative runtime types\n  " + qgSlash + " prettier-ignore",
	} {
		t.Run(gap, func(t *testing.T) {
			assertAllowedLocalJSDoc(t, "client.ts", qgDeclarationDoc+"\n  "+gap+"\n  let client: unknown = undefined;")
		})
	}
	assertAllowedLocalJSDoc(t, "client.ts", qgDeclarationDoc+"\n  "+qgSlash+" eslint-disable-next-line no-return-assign\n  return function read() {};")
}

func TestOrdinaryStatementsDoNotAttachJSDoc(t *testing.T) {
	const todo = "/" + "** TODO: fix later */"
	for _, next := range []string{
		"local = 1;", "obj.x += 1;", "update(obj.x = 1);", "return 1;", "return function() { return 1; }();",
		qgSlash + " ordinary comment\n  const obj = {};",
		qgSlash + " eslint-disable-next-line words of prose\n  const obj = {};",
		qgSlash + " eslint-disable-next-line prefer-const\n  update();",
	} {
		t.Run(next, func(t *testing.T) {
			assertPolicyLines(t, "typescript", config.PolicyIntent, "main.ts", "function run() {\n  "+todo+"\n  "+next+"\n}\n", []int{2})
		})
	}
}

func assertAllowedLocalJSDoc(t *testing.T, path, body string) {
	t.Helper()
	s, lm, _ := profileScanner(t, "typescript")
	s.cfg.Comment.DocComments = config.DocCommentsAllowed
	source := "function run() {\n  " + body + "\n}\n"
	for _, policy := range []string{config.PolicyIntent, config.PolicyDirectives} {
		s.cfg.Comment.Policy = policy
		got := scanCommentFixture(t, s, lm, path, source)
		if len(got.Docs) != 1 || !strings.HasPrefix(got.Docs[0].Text, "The connection stays idle") || len(Introduced(got, FileScan{})) != 0 {
			t.Errorf("%s: want the attached doc span and no refusals, got docs %v and findings %v", policy, got.Docs, got.Findings)
		}
	}
}
