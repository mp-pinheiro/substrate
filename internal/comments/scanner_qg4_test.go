package comments

import (
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

const qgNamespaceDoc = "/" + "**\n * Invoice total in cents.\n * The payment provider adds taxes after checkout,\n * so this total excludes them.\n */"

func TestTypeScriptModuleBodiesAreDeclarationBlocks(t *testing.T) {
	for _, tc := range []struct{ name, path, source string }{
		{"namespace", "billing.ts", "export namespace Billing {\n  " + qgNamespaceDoc + "\n  export function total(): number { return 0; }\n}\n"},
		{"ambient module", "billing.d.ts", "declare module 'express' {\n  " + qgNamespaceDoc + "\n  export function total(): number;\n}\n"},
		{"ambient global", "globals.d.ts", "export {};\ndeclare global {\n  " + qgNamespaceDoc + "\n  interface Window { invoice: number; }\n}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, lm, _ := profileScanner(t, "typescript")
			s.cfg.Comment.DocComments = config.DocCommentsAllowed
			for _, policy := range []string{config.PolicyIntent, config.PolicyDirectives} {
				s.cfg.Comment.Policy = policy
				got := scanCommentFixture(t, s, lm, tc.path, tc.source)
				if len(got.Docs) != 1 || len(Introduced(got, FileScan{})) != 0 {
					t.Errorf("%s: want one allowed module doc span, got docs %v and findings %v", policy, got.Docs, got.Findings)
				}
			}
		})
	}
	assertPolicyLines(t, "typescript", config.PolicyIntent, "billing.ts", "namespace Billing {\n  function total() {\n    /"+"** TODO: handle missing cents */\n    return 0;\n  }\n}\n", []int{3})
}

func TestLocalJSDocRequiresTheNextNamedDeclaration(t *testing.T) {
	const note = "/" + "** TODO: handle the fallback value */"
	for _, tc := range []struct{ path, declarations string }{
		{"component.js", "const response = 1;\nvar cache = 0;\nfunction submit() {}\nfunction* dequeue() {}\nclass Entry {}"},
		{"component.ts", "type Handler = () => void;\ninterface Entry {}\nenum Status { Ready }\nabstract class Reader {}\nfunction parse(): number;\nfunction parse() { return 1; }"},
		{"component.tsx", "const preview = <span />;"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			decls := strings.Split(tc.declarations, "\n")
			var source strings.Builder
			source.WriteString("function main() {\n")
			for _, decl := range decls {
				source.WriteString("  " + qgNamespaceDoc + "\n\n  " + decl + "\n")
			}
			source.WriteString("}\n")
			s, lm, _ := profileScanner(t, "typescript")
			s.cfg.Comment.DocComments = config.DocCommentsAllowed
			for _, policy := range []string{config.PolicyIntent, config.PolicyDirectives} {
				s.cfg.Comment.Policy = policy
				got := scanCommentFixture(t, s, lm, tc.path, source.String())
				if len(got.Docs) != len(decls) || len(Introduced(got, FileScan{})) != 0 {
					t.Errorf("%s: want %d allowed declaration doc spans, got docs %v and findings %v", policy, len(decls), got.Docs, got.Findings)
				}
			}
		})
	}
	for _, next := range []string{"return 1;", "update(1);\n  const value = 1;", ";\n  const value = 1;", qgSlash + " An intervening named comment.\n  const value = 1;"} {
		assertPolicyLines(t, "typescript", config.PolicyIntent, "main.ts", "function main() {\n  "+note+"\n  "+next+"\n}\n", []int{2})
	}
}

func TestKubebuilderScaffoldMarkersArePhysicalLines(t *testing.T) {
	const marker = "+kubebuilder:scaffold:"
	const source = "package main\nimport (\n  \"os\"\n  " + qgSlash + " " + marker + "imports\n)\n\nfunc init() {\n  " + qgSlash + marker + "scheme\n}\n\nfunc main() {\n  " + qgSlash + " " + marker + "builder\n  os.Exit(0)\n}\n"
	for _, policy := range []string{config.PolicyIntent, config.PolicyDirectives} {
		assertPolicyLines(t, "go", policy, "main.go", source, nil)
		assertPolicyLines(t, "base", policy, "kustomization.yaml", "resources:\n  - manager.yaml\n  "+qgHash+" "+marker+"crdkustomizeresource\n", nil)
	}
	const invalid = "package main\n" + qgSlash + " " + marker + "builder=\"arbitrary prose\"\nfunc main() {\n  println(1) " + qgSlash + " " + marker + "builder\n  /" + "* " + marker + "builder */\n}\n"
	assertPolicyLines(t, "go", config.PolicyDirectives, "main.go", invalid, []int{2, 4, 5})
}
