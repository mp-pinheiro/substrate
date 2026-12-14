package comments

import (
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestEstablishedDirectiveCorpus(t *testing.T) {
	const (
		goCmd   = "https://github.com/golang/go/blob/go1.25.3/src/cmd/go/alldocs.go"
		goComp  = "https://github.com/golang/go/blob/go1.25.3/src/cmd/compile/doc.go"
		mypy    = "https://github.com/python/mypy/blob/v1.18.2/mypy/fastparse.py"
		ruff    = "https://github.com/astral-sh/ruff/blob/main/docs/linter.md#full-file-suppression"
		deno    = "https://github.com/denoland/deno/blob/main/cli/tools/lint/rules.rs"
		eslint  = "https://github.com/eslint/eslint/blob/v8.57.1/docs/src/use/configure/rules.md"
		script  = "https://github.com/python/peps/blob/main/peps/pep-0723.rst"
		webpack = "https://github.com/webpack/webpack.js.org/blob/main/src/content/api/module-methods.mdx"
		luadoc  = "https://github.com/LuaLS/luals.github.io/blob/master/src/content/wiki/annotations.mdx"
		yaml    = "https://github.com/adrienverge/yamllint/blob/v1.37.1/docs/disable_with_comments.rst"
		iwyu    = "https://github.com/include-what-you-use/include-what-you-use/blob/master/docs/IWYUPragmas.md"
	)
	for _, tc := range []struct{ name, profile, path, upstream, source string }{
		{"Go build conditions and generator", "go", "file.go", goCmd, qgSlash + "go:build linux && amd64\n" + qgSlash + " +build linux,amd64\n\npackage file\n\n" + qgSlash + "go:generate stringer -type=Pill\ntype Pill int\n"},
		{"Go embed and debug", "go", "main.go", goCmd, qgSlash + "go:debug panicnil=1\n\npackage main\nimport _ \"embed\"\n" + qgSlash + "go:embed hello.txt\nvar hello string\nfunc main() {}\n"},
		{"Go compiler and line position", "go", "main.go", goComp, "package main\n" + qgSlash + "go:noinline\nfunc add(a, b int) int { return a + b }\n" + qgSlash + "line source.go:10\nvar answer = add(1, 2)\n"},
		{"Go wasm import and export", "go", "wasm.go", goComp, "package fixture\n" + qgSlash + "go:wasmimport env add\nfunc add(a, b int32) int32\n" + qgSlash + "go:wasmexport answer\nfunc answer() int32 { return add(40, 2) }\n"},
		{"Go cgo preamble and export", "go", "main.go", "https://github.com/golang/go/blob/go1.25.3/src/cmd/cgo/doc.go", "package main\n/" + "*\n#include <stdio.h>\n*/\nimport \"C\"\n\n" + qgSlash + "export Ping\nfunc Ping() {}\n"},
		{"golangci-lint", "go", "fixture.go", "https://github.com/golangci/golangci-lint/blob/main/docs/content/docs/linters/false-positives.mdx", "package fixture\nvar value = 1 //nolint:gochecknoglobals\n"},
		{"Staticcheck", "go", "fixture.go", "https://github.com/dominikh/go-tools/blob/master/website/content/docs/configuration/_index.md", "package fixture\n" + qgSlash + "lint:ignore U1000 Required by the ABI\nfunc unused() {}\n"},
		{"revive", "go", "fixture.go", "https://github.com/mgechev/revive/blob/master/README.md", "package fixture\n" + qgSlash + "revive:disable-next-line:exported ABI entry point\nfunc Exported() {}\n"},
		{"gosec", "go", "fixture.go", "https://github.com/securego/gosec/blob/master/README.md", "package fixture\nvar password = readEnv() // #nosec G101 -- provided by the caller\n"},
		{"Go mod directives", "go", "go.mod", "https://go.dev/ref/mod#go-mod-file-retract", qgSlash + " Deprecated: use example.com/m/v2 instead.\nmodule example.com/m\n\nrequire example.com/a v1.0.0 // indirect\n\nretract v0.2.0 // Published accidentally.\n"},
		{"coding and type comments", "python", "fixture.py", mypy, qgHash + " coding: latin-1\nfrom typing import List\nx = []  # type: List[int]\n"},
		{"mypy file settings", "python", "fixture.py", "https://github.com/python/mypy/blob/v1.18.2/docs/source/inline_config.rst", qgHash + " mypy: disallow-untyped-defs, warn-return-any\ndef answer() -> int:\n    return 42\n"},
		{"Pyright", "python", "fixture.py", "https://github.com/microsoft/pyright/blob/main/docs/comments.md", qgHash + " pyright: strict\nimport external\n"},
		{"Pyright level overrides", "python", "fixture.py", "https://github.com/microsoft/pyright/blob/main/docs/comments.md", qgHash + " pyright: reportPrivateUsage=warning, reportOptionalCall=error\nimport external\n"},
		{"ruff suppression", "python", "fixture.py", ruff, qgHash + " ruff: noqa: F401\nimport os  # noqa: F401\n"},
		{"Black and YAPF", "python", "fixture.py", "https://github.com/google/yapf/blob/main/README.md#example", qgHash + " fmt: off\n" + qgHash + " yapf: disable\nitems = [1,2,3]\n" + qgHash + " yapf: enable\n" + qgHash + " fmt: on\n"},
		{"Pyre suppression", "python", "fixture.py", "https://github.com/facebook/pyre-check/blob/main/documentation/website/docs/errors.md", qgHash + " pyre-strict\nvalue = obj.field  # pyre-fixme[16]: dynamic attribute\n"},
		{"Bandit suppression", "python", "fixture.py", "https://github.com/PyCQA/bandit/blob/main/doc/source/config.rst", "import pickle  # nosec B403\n"},
		{"PEP 723", "python", "fixture.py", script, qgHash + " /// script\n" + qgHash + " requires-python = \">=3.11\"\n" + qgHash + " dependencies = [\"requests\"]\n" + qgHash + " ///\nprint('ready')\n"},
		{"ShellCheck keys", "shell", "fixture.sh", "https://github.com/koalaman/shellcheck/wiki/Directive", "#!/usr/bin/env bash\n" + qgHash + " shellcheck shell=bash\n" + qgHash + " shellcheck source=/dev/null\nsource \"$HOME/lib.sh\"\n"},
		{"Vim modeline", "shell", "fixture.sh", "https://github.com/vim/vim/blob/master/runtime/doc/options.txt", "#!/usr/bin/env bash\ntrue\n" + qgHash + " vim: set ts=8 sw=4 et:\n"},
		{"ESLint control", "typescript", "fixture.js", eslint, "/" + "* eslint-env node, mocha */\n/" + "* global fetch:readonly */\n/" + "* eslint no-console: \"off\" */\n/" + "* eslint-disable no-alert */\n" + qgSlash + " eslint-disable-next-line no-console -- command output\nconsole.log('ready');\n/" + "* eslint-enable no-alert */\n"},
		{"TypeScript reference and errors", "typescript", "fixture.ts", "https://github.com/microsoft/TypeScript/blob/main/tests/cases/conformance/tripleSlashReferences/pathReference.ts", qgSlash + "/ <reference types=\"node\" />\n" + qgSlash + " @ts-expect-error: type fixture\nconsole.log(value);\n"},
		{"JSDoc type data", "typescript", "fixture.js", "https://github.com/microsoft/TypeScript-Website/blob/v2/packages/documentation/copy/en/javascript/JSDoc%20Reference.md", "/" + "** @type {number} */\nlet value = 1;\n\n/" + "** @param {number} value\n * @returns {string}\n */\nfunction text(value) { return '' + value; }\n"},
		{"Deno controls", "typescript", "fixture.ts", deno, qgSlash + " deno-fmt-ignore-file\n" + qgSlash + " deno-lint-ignore-file no-explicit-any\n" + qgSlash + " deno-lint-ignore no-unused-vars\nconst value: any = 1;\n"},
		{"Prettier ignore", "typescript", "fixture.ts", "https://github.com/prettier/prettier/blob/3.6.2/docs/ignore.md", qgSlash + " prettier-ignore\nconst matrix = [[0, 1],[0, 1]];\n"},
		{"JSX compiler pragma", "typescript", "fixture.tsx", "https://github.com/babel/babel/blob/main/packages/babel-plugin-transform-react-jsx/test/fixtures/runtime/automatic-import-source/input.js", "/" + "** @jsxImportSource preact */\nexport const element = <div />;\n"},
		{"Webpack and Vite import control", "typescript", "fixture.ts", webpack, "const chunk = import(/" + "* webpackChunkName: \"chunk\", webpackMode: \"lazy\", webpackPrefetch: true */ './chunk');\nconst dynamic = import(/" + "* @vite-ignore */ target);\n"},
		{"Source map and pure annotation", "typescript", "fixture.js", "https://github.com/webpack/webpack.js.org/blob/main/src/content/guides/tree-shaking.mdx", "var obj = /" + "*#__PURE__*/ make();\n" + qgSlash + "# sourceMappingURL=fixture.js.map\n"},
		{"VS Code folding regions", "typescript", "fixture.ts", "https://github.com/microsoft/vscode/blob/main/src/vscode-dts/vscode.d.ts", qgSlash + " #region Token helpers\nexport function name() { return 'token'; }\n" + qgSlash + " #endregion\n"},
		{"Biome and Oxlint suppression", "typescript", "fixture.ts", "https://github.com/biomejs/biome/blob/main/CONTRIBUTING.md", qgSlash + " biome-ignore-all lint/suspicious/noExplicitAny: fixture type\n" + qgSlash + " oxlint-disable-next-line no-console - command output\nconsole.log(1);\n"},
		{"Jest environment", "typescript", "test.js", "https://github.com/jestjs/jest/blob/main/docs/Configuration.md", "/" + "** @jest-environment jsdom */\nexport const value = 1;\n"},
		{"Vitest environment", "typescript", "test.ts", "https://github.com/vitest-dev/vitest/blob/main/docs/guide/environment.md", qgSlash + " @vitest-environment jsdom\nexport const value = 1;\n"},
		{"c8 coverage range", "typescript", "fixture.js", "https://github.com/bcoe/c8/blob/main/README.md#ignoring-uncovered-lines-functions-and-blocks", "/" + "* c8 ignore start */\nfunction fallback() { return 1; }\n/" + "* c8 ignore stop */\n"},
		{"clang controls", "cpp", "fixture.cc", "https://github.com/llvm/llvm-project/blob/main/clang-tools-extra/docs/clang-tidy/index.rst", qgSlash + " clang-format off\n" + qgSlash + " NOLINTNEXTLINE(readability-identifier-naming)\nint CamelCase;\n" + qgSlash + " clang-format on\n"},
		{"IWYU", "cpp", "fixture.cc", iwyu, "#include <vector>  // IWYU pragma: keep\n"},
		{"Cppcheck range", "cpp", "fixture.cc", "https://cppcheck.sourceforge.io/manual.html#inline-suppressions", qgSlash + " cppcheck-suppress-file unusedFunction\n" + qgSlash + " cppcheck-suppress-begin nullPointer\nint f(int *p) { return *p; }\n" + qgSlash + " cppcheck-suppress-end nullPointer\n"},
		{"compiler fallthrough", "cpp", "fixture.cc", "https://github.com/gcc-mirror/gcc/blob/releases/gcc-15.1.0/gcc/doc/invoke.texi", "int f(int n) {\n  switch (n) {\n  case 0:\n    n++;\n    /" + "* FALLTHROUGH */\n  default:\n    return n;\n  }\n}\n"},
		{"LuaLS declarations", "lua", "fixture.lua", luadoc, qgDash + "-@meta\n" + qgDash + "-@class Vector\n" + qgDash + "-@field x number\n" + qgDash + "-@operator add(Vector): Vector\nlocal Vector = {}\n" + qgDash + "-@param value Vector\n" + qgDash + "-@return number\nlocal function get(value) return value.x end\nreturn get\n"},
		{"LuaLS controls", "lua", "fixture.lua", luadoc, qgDash + "-@diagnostic disable-next-line: undefined-global\nlog_status()\n" + qgDash + "-@version >5.2, JIT\nlocal version = 1\nreturn version\n"},
		{"StyLua", "lua", "fixture.lua", "https://github.com/JohnnyMorganz/StyLua/blob/main/README.md", qgDash + " stylua: ignore start\nlocal array = { 1,  2,  3 }\n" + qgDash + " stylua: ignore end\nreturn array\n"},
		{"yamllint and YAML schema", "base", "fixture.yml", yaml, qgHash + " yaml-language-server: $schema=https://json.schemastore.org/github-workflow.json\n" + qgHash + " yamllint disable rule:line-length\nname: Build\n" + qgHash + " yamllint enable rule:line-length\n"},
		{"SHA-pinned action and freeze", "base", "fixture.yml", "https://github.com/pre-commit/pre-commit/blob/v4.3.0/pre_commit/commands/autoupdate.py", "uses: actions/checkout@" + strings.Repeat("ab", 20) + " # v4.2.2\nrev: " + strings.Repeat("ab", 20) + " # frozen: v4.3.0\n"},
		{"Renovate version annotation", "base", "fixture.yml", "https://github.com/renovatebot/renovate/blob/main/lib/modules/manager/custom/regex/readme.md", "env:\n  # renovate: datasource=github-releases depName=cli/cli\n  GH_VERSION: 2.40.0\n"},
		{"SQLFluff", "sql", "fixture.sql", "https://github.com/sqlfluff/sqlfluff/blob/main/docs/source/guides/disabling_rules.rst", qgDash + " sqlfluff:rules:capitalisation.keywords:capitalisation_policy:upper\nSELECT foo FROM bar; -- noqa: LT01\n"},
		{"TFLint", "terraform", "fixture.tf", "https://github.com/terraform-linters/tflint/blob/master/docs/user-guide/annotations.md", qgHash + " tflint-ignore: terraform_unused_declarations\nvariable \"x\" {}\n"},
		{"Checkov and tfsec", "terraform", "fixture.tf", "https://github.com/bridgecrewio/checkov/blob/main/docs/2.Basics/Suppressing%20and%20Skipping%20Policies.md", "resource \"aws_s3_bucket\" \"x\" {\n  #checkov:skip=CKV_AWS_18: fixture bucket\n  #tfsec:ignore:aws-s3-enable-bucket-logging\n  bucket = \"fixture\"\n}\n"},
		{"Keep-sorted", "shell", "fixture.sh", "https://github.com/google/keep-sorted/blob/main/README.md", qgHash + " keep-sorted start\nalpha=1\nbeta=2\n" + qgHash + " keep-sorted end\n"},
		{"CSpell dictionary", "typescript", "fixture.ts", "https://github.com/streetsidesoftware/cspell/blob/main/packages/cspell/README.md", qgSlash + " cspell:ignore foobar bazqux\nexport const word = 'foobar';\n"},
		{"IDE formatting controls", "typescript", "fixture.ts", "https://www.jetbrains.com/help/idea/reformat-and-rearrange-code.html#exclude_part_of_code", qgSlash + " @formatter:off\n" + qgSlash + " noinspection SpellCheckingInspection\nconst term = 'clientid';\n" + qgSlash + " @formatter:on\n"},
		{"Gitleaks and kit markers", "shell", "fixture.sh", "https://github.com/gitleaks/gitleaks/blob/master/README.md", qgHash + " substrate-managed\n" + qgHash + " gate:allow-comment\n" + qgHash + " gate:allow-local-lint\nvalue=placeholder # gitleaks:allow\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Log(tc.upstream)
			s, lm, _ := profileScanner(t, tc.profile)
			for _, policy := range []string{config.PolicyDirectives, config.PolicyIntent} {
				s.cfg.Comment.Policy = policy
				if got := scanCommentFixture(t, s, lm, tc.path, tc.source); len(got.Findings) != 0 {
					t.Errorf("%s rejected the fixture from %s: %v", policy, tc.upstream, got.Findings)
				}
			}
		})
	}
}
