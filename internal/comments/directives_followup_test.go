package comments

import (
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestCppcheckInlineSuppressions(t *testing.T) {
	for _, tc := range []struct {
		source string
		lines  []int
	}{
		{"int f(int *p) {\n  // cppcheck-suppress nullPointer\n  return *p;\n}\n", nil},
		{"int f(int *p) {\n  return *p; // cppcheck-suppress[nullPointer symbolName=p, unusedFunction] retained for the test\n}\n", nil},
		{"// cppcheck-suppress-file unusedFunction\n" + "// cppcheck-suppress-begin nullPointer\nint f(int *p) { return *p; }\n" + "// cppcheck-suppress-end nullPointer\n", nil},
		{"/* cppcheck-suppress unusedFunction ; kept for a linker fixture */\nint f() { return 1; }\n", nil},
		{"// cppcheck-suppress-macro nullPointer\n#define READ(p) (*(p))\n", nil},
		{"// cppcheck-suppress nullPointer is not necessary here\nint f(int *p) { return *p; }\n", []int{1}},
		{"// cppcheck-suppress [nullPointer,]\nint f(int *p) { return *p; }\n", []int{1}},
		{"/* Ordinary documentation.\n * cppcheck-suppress nullPointer\n */\nint f(int *p) { return *p; }\n", []int{1}},
	} {
		assertPolicyLines(t, "cpp", config.PolicyDirectives, "a.cpp", tc.source, tc.lines)
	}
	assertPolicyLines(t, "cpp", config.PolicyIntent, "a.cpp", "int f(int *p) {\n  // cppcheck-suppress nullPointer ; Now we dereference the pointer\n  return *p;\n}\n", []int{2})
}

func TestRenovateVersionAnnotations(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		lines        []int
	}{
		{"workflow", "env:\n  # renovate: datasource=github-releases depName=cli/cli\n  GH_VERSION: 2.40.0\n", nil},
		{"workflow-options", "env:\n  # renovate: datasource=github-releases depName=go packageName=golang/go versioning=semver extractVersion=^go(?<version>.*)$ registryUrl=https://github.com\n  GO_VERSION: '1.24.0'\n", nil},
		{"helm", "version: 1.0.3\n# renovate: image=amazon/amazon-eks-pod-identity-webhook\nappVersion: 'v0.4.0'\n", nil},
		{"not-a-value", "# renovate: datasource=github-releases depName=cli/cli\nother:\n  GH_VERSION: 2.40.0\n", []int{1}},
		{"trailing", "root: value # renovate: datasource=github-releases depName=cli/cli\nGH_VERSION: 2.40.0\n", []int{1}},
		{"not-a-version-field", "# renovate: datasource=github-releases depName=cli/cli\ndescription: cli\n", []int{1}},
		{"prose", "# renovate: datasource=github-releases depName=cli/cli This is the CLI version.\nGH_VERSION: 2.40.0\n", []int{1}},
		{"missing-package", "# renovate: datasource=github-releases\nGH_VERSION: 2.40.0\n", []int{1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertPolicyLines(t, "base", config.PolicyDirectives, "workflow.yml", tc.source, tc.lines)
		})
	}
}

func TestSQLFluffNamedSuppressions(t *testing.T) {
	for _, tc := range []struct {
		source string
		lines  []int
	}{
		{"SELECT 1; -- noqa: layout.spacing, LT02, PRS\n", nil},
		{"-- noqa: disable= layout.spacing, LT02\nSELECT 1;\n" + "-- noqa: enable=layout.spacing, LT02\nSELECT 2;\n", nil},
		{"-- noqa: disable=all\nSELECT 1;\n" + "-- noqa: enable=all\nSELECT 2;\n", nil},
		{"SELECT 1; -- noqa: layout.*, LT0?\n", nil},
		{"/* noqa: disable=layout.spacing */\nSELECT 1;\n/* noqa: enable=layout.spacing */\n", nil},
		{"SELECT 1; -- noqa: disable =layout.spacing\n", []int{1}},
		{"SELECT 1; -- noqa: enable=\n", []int{1}},
		{"SELECT 1; -- noqa: layout.spacing not checked here\n", []int{1}},
		{"SELECT 1; -- noqa: disable\n", []int{1}},
		{"SELECT 1; -- noqa: layout.spacing,\n", []int{1}},
	} {
		assertPolicyLines(t, "sql", config.PolicyDirectives, "a.sql", tc.source, tc.lines)
	}
}

func TestLegacyESLintEnvironmentControl(t *testing.T) {
	for _, tc := range []struct {
		source string
		lines  []int
	}{
		{"/* eslint-env node, mocha */\nconst value = 1;\n", nil},
		{"/* eslint-env node,\n   jest/globals */\nconst value = 1;\n", nil},
		{"// eslint-env node\nconst value = 1;\n", []int{1}},
		{"/** eslint-env node */\nconst value = 1;\n", []int{1}},
		{"/* eslint-env node because this is a script */\nconst value = 1;\n", []int{1}},
	} {
		assertPolicyLines(t, "typescript", config.PolicyDirectives, "a.js", tc.source, tc.lines)
	}
}

func TestJSDocParameterReturnAndTemplateTypes(t *testing.T) {
	for _, tc := range []struct {
		source string
		lines  []int
	}{
		{"/**\n * @template T,U\n * @param {T} item\n * @param {U=} other\n * @returns {T}\n */\nfunction echo(item, other) { return item; }\n", nil},
		{"/**\n * @template {Record<string, number>} T\n * @param {T} [opts]\n * @param {number} opts.count\n * @return {number}\n */\nfunction count(opts) { return opts.count; }\n", nil},
		{"/**\n * @template [T=object]\n * @param {string} [label=\"default label\"]\n * @param {...string} values\n */\nfunction f(label, ...values) {}\n", nil},
		{"/**\n * @param {{\n *   label: string,\n *   amount: number\n * }} config\n * @returns {number}\n */\nfunction f(config) { return config.amount; }\n", nil},
		{"/** @param {number} n - This counts retries. */\nfunction f(n) {}\n", []int{1}},
		{"/** @returns {number} Total packets. */\nfunction f() { return 1; }\n", []int{1}},
		{"/** @template T This only accepts objects. */\nfunction f() {}\n", []int{1}},
		{"/** @param {number} */\nfunction f(n) {}\n", []int{1}},
		{"/** @template {this is not a type} T */\nfunction f() {}\n", []int{1}},
		{"/** @template [T=] */\nfunction f() {}\n", []int{1}},
		{"// @param {number} n\nfunction f(n) {}\n", []int{1}},
		{"/**\n * @param {{\n *   amount: number\n * }} config\n * The vendor drops the first packet.\n */\nfunction f(config) {}\n", []int{5}},
	} {
		assertPolicyLines(t, "typescript", config.PolicyDirectives, "a.js", tc.source, tc.lines)
	}
}
