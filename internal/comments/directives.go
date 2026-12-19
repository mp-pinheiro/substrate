package comments

import (
	"go/build/constraint"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

const (
	identifier  = `[\pL_][\pL\pN_]*`
	jsName      = `[\pL_$][\pL\pN_$]*`
	lintName    = `[a-zA-Z0-9_@][a-zA-Z0-9_@/.-]*`
	lintNames   = lintName + `(?:[ \t]*,[ \t]*` + lintName + `)*`
	pyLintCodes = `[A-Z][A-Z0-9]*[0-9]+(?:[ \t,]+[A-Z][A-Z0-9]*[0-9]+)*`
)

var (
	shebang = lazyre.MustCompile(`^#![ \t]*/[^ \t]+(?:[ \t]+.+)?$`)
	codingCookie = lazyre.MustCompile(`^(?:coding[:=][ \t]*[-a-zA-Z0-9_.]+|-\*-[ \t]*coding:[ \t]*[-a-zA-Z0-9_.]+[ \t]*;?[ \t]*-\*-)$`)
	emacsModeline = lazyre.MustCompile(`^-\*-[ \t]*(?:[a-zA-Z0-9_+-]+|[a-zA-Z0-9_-]+:[ \t]*[^;]+(?:;[ \t]*[a-zA-Z0-9_-]+:[ \t]*[^;]+)*;?)[ \t]*-\*-$`)
	vimModeline = lazyre.MustCompile(`^(vi|ex|[vV]im(?:[<>=]?[0-9]+)?):[ \t]*(.+)$`)
	vimOption = lazyre.MustCompile(`^(?:[A-Za-z][0-9A-Za-z]*=[^\t ]+|(?:no|inv)?(?:et|expandtab|ai|autoindent|si|smartindent|ci|cindent|wrap|list|nu|number|rnu|relativenumber|spell|fen|foldenable|bomb|bin|binary|eol|endofline|fixeol|fixendofline|sta|smarttab|ml|modeline))$`)
	versionPin = lazyre.MustCompile(`(?i)^v?[0-9]+(?:\.[0-9]+){0,2}(?:[-+][-.0-9a-z]+)*$`)
	gitSHA = lazyre.MustCompile(`^(?:[a-fA-F0-9]{40}|[a-fA-F0-9]{64})$`)
	frozenTag = lazyre.MustCompile(`^frozen: [^\s~^:?*\[\\]+$`)
	goRequiredVersion = lazyre.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9a-zA-Z.-]+)*$`)
	goIndirect = lazyre.MustCompile(`^indirect(?:;[ \t]+\S.*)?$`)
	goPragma = lazyre.MustCompile(`^(?:go:(?:noescape|norace|nosplit|noinline|nocheckptr|systemstack|nowritebarrier(?:rec)?|yeswritebarrierrec|cgo_unsafe_args|uintptrkeepalive|uintptrescapes|registerparams|nointerface)|go:linkname[ \t]+` + identifier + `(?:[ \t]+[^ \t]+)?|line[ \t]+[^\n]+:[1-9][0-9]*(?::[1-9][0-9]*)?)$`)
	goNolint = lazyre.MustCompile(`^nolint(?::[a-z][a-z0-9-]*(?:,[a-z][a-z0-9-]*)*)?(?:[ \t]+//[ \t]*.*)?$`)
	goLinter = lazyre.MustCompile(`^(?:lint:(?:file-)?ignore[ \t]+[A-Z]+[0-9]+(?:,[A-Z]+[0-9]+)*[ \t]+\S.*|revive:(?:enable|disable(?:-line|-next-line)?)(?::[a-z][a-z0-9-]*)?(?:[ \t]+\S.*)?)$`)
	goDebug = lazyre.MustCompile(`^go:debug[ \t]+[a-z][a-z0-9]*=[^ \t]*$`)
	goWasm = lazyre.MustCompile(`^go:(?:wasmimport[ \t]+\S+[ \t]+\S+|wasmexport[ \t]+\S+)$`)
	goMain = lazyre.MustCompile(`^[ \t]*package[ \t]+main(?:[ \t;]|$)`)
	cgoExport = lazyre.MustCompile(`^export[ \t]+(` + identifier + `)$`)
	goSec = lazyre.MustCompile(`^(?:#nosec|gosec:disable)(?:[ \t]+G[0-9]{3}(?:[ \t,]+G[0-9]{3})*)?(?:[ \t]+--[ \t]+\S.*)?$`)
	shellCheckPair = lazyre.MustCompile(`^([a-z-]+)=(?:"([^"\n]*)"|'([^'\n]*)'|([^ \t#]+))(?:[ \t]+|$)`)
	shellCheckCodes = lazyre.MustCompile(`^(?:all|(?:SC)?[0-9]+(?:-(?:SC)?[0-9]+)?)(?:,(?:all|(?:SC)?[0-9]+(?:-(?:SC)?[0-9]+)?))*$`)
	noqa = `(?i:noqa)(?:[ \t]*:[ \t]*` + pyLintCodes + `)?(?:[ \t]+#.*)?`
	pythonControl = lazyre.MustCompile(`^(?:` + noqa +
		`|(?:ruff|flake8):[ \t]*` + noqa + `|ruff:[ \t]*ignore\[[ \t]*` + pyLintCodes + `[ \t]*\](?:[ \t]+#.*)?` +
		`|pyright:[ \t]*(?:strict|basic|standard|ignore(?:\[[a-zA-Z0-9_, \t]+\])?|report[A-Za-z]+[ \t]*=[ \t]*(?:none|information|warning|error|true|false)(?:[ \t]*,[ \t]*report[A-Za-z]+[ \t]*=[ \t]*(?:none|information|warning|error|true|false))*)` +
		`|mypy:[ \t]*(?:[a-z][a-z0-9_-]*(?:[ \t]*=[ \t]*(?:"[^"]*"|[^ \t,]+))?)(?:[ \t]*,[ \t]*(?:[a-z][a-z0-9_-]*(?:[ \t]*=[ \t]*(?:"[^"]*"|[^ \t,]+))?))*` +
		`|pylint:[ \t]*(?:(?:disable(?:-next)?|enable)[ \t]*=[ \t]*` + lintNames + `|skip-file)(?:[ \t]*#.*)?` +
		`|fmt:[ \t]*(?:off|on|skip)|yapf:[ \t]*(?:enable|disable)` +
		`|(?:ruff:[ \t]*)?isort:[ \t]*(?:skip(?:_file)?|off|on|split)|isort:[ \t]*dont-add-imports|nosec(?:[ \t]+B[0-9]{3}(?:[ \t,]+B[0-9]{3})*)?` +
		`|pyre-(?:ignore|fixme)(?:\[[0-9]+(?:,[ \t]*[0-9]+)*\])?(?:(?:[ \t]*:[ \t]*|[ \t]+#[ \t]*)\S.*)?)$`)
	pythonTypeIgnore = lazyre.MustCompile(`^type:[ \t]*ignore(?:[ \t]*\[[ \t]*[a-z0-9_-]+(?:[ \t]*,[ \t]*[a-z0-9_-]+)*[ \t]*\])?(?:[ \t]+#.*)?$`)
	pythonTypeSite = lazyre.MustCompile(`(?:^\s*(?:(?:async\s+)?(?:def|for|with)\b)|(?:^|[^!=:<>])=(?:[^=]|$)|[,()\[\]][ \t]*:?[ \t]*$)`)
	eslintLine = lazyre.MustCompile(`^eslint-disable-(?:next-line|line)(?:[ \t]+` + lintNames + `)?(?:[ \t]+--+[ \t]+\S.*)?$`)
	eslintBlock = lazyre.MustCompile(`^(?:eslint-(?:disable|enable)(?:[ \t]+` + lintNames + `)?|globals?[ \t]+` + jsName +
		`(?::(?:readonly|readable|writable|writeable|off|true|false))?(?:(?:[ \t]*,[ \t]*|[ \t]+)` + jsName + `(?::(?:readonly|readable|writable|writeable|off|true|false))?)*` +
		`|eslint[ \t]+(?:["']?` + lintName + `["']?[ \t]*:[ \t]*(?:[012]|"(?:off|warn|error)"|'(?:off|warn|error)'|\[[^\n]+\]))(?:[ \t]*,[ \t]*(?:["']?` + lintName + `["']?[ \t]*:[ \t]*(?:[012]|"(?:off|warn|error)"|'(?:off|warn|error)'|\[[^\n]+\])))*)(?:[ \t]+--+[ \t]+\S.*)?$`)
	jsControl = lazyre.MustCompile(`^(?:prettier-ignore|@ts-(?:ignore|expect-error)(?:(?:[ \t]+|[ \t]*:[ \t]*)\S.*)?` +
		`|biome-ignore(?:-start|-end)?[ \t]+[a-z]+(?:/[a-zA-Z0-9_-]+)*(?:[ \t]*\([^()]+\))?[ \t]*:[ \t]+\S.*` +
		`|oxlint-(?:disable|enable|disable-line|disable-next-line)(?:[ \t]+` + lintNames + `)?(?:[ \t]+-+[ \t]+\S.*)?` +
		`|deno-lint-ignore(?:[ \t]+` + lintName + `)*|deno-fmt-ignore|(?:c8|v8)[ \t]+ignore[ \t]+(?:next(?:[ \t]+[0-9]+)?|start|stop|if|else|file))$`)
	biomeFile = lazyre.MustCompile(`^biome-ignore-all[ \t]+[a-z]+(?:/[a-zA-Z0-9_-]+)*(?:[ \t]*\([^()]+\))?[ \t]*:[ \t]+\S.*$`)
	jsTestEnvironment = lazyre.MustCompile(`^@(jest|vitest)-environment[ \t]+[^ \t]+$`)
	tsReference = lazyre.MustCompile(`^///[ \t]*<(?:reference[ \t]+(?:path|types|lib|no-default-lib)=["'][^"']+["'](?:[ \t]+(?:preserve|resolution-mode)=["'][^"']+["'])*|amd-module(?:[ \t]+name=["'][^"']+["'])?|amd-dependency[ \t]+path=["'][^"']+["'](?:[ \t]+name=["'][^"']+["'])?)[ \t]*/>[ \t]*$`)
	jsxPragma = lazyre.MustCompile(`^@jsx(?:[ \t]+` + jsName + `(?:\.` + jsName + `)*|Frag[ \t]+` + jsName + `(?:\.` + jsName + `)*|Runtime[ \t]+(?:classic|automatic)|ImportSource[ \t]+\S+)$`)
	jsSourceMap = lazyre.MustCompile(`^[@#][ \t]*source(?:Mapping)?URL=\S+$`)
	region = lazyre.MustCompile(`^//[ \t]*#(?:end)?region(?:[ \t]+\S.*)?$`)
	cppControl = lazyre.MustCompile(`^(?:NOLINT(?:NEXTLINE|BEGIN|END)?(?:\([ \t]*[-a-zA-Z0-9_.*?]+(?:[ \t]*,[ \t]*[-a-zA-Z0-9_.*?]+)*[ \t]*\))?(?:[ \t]*:[ \t]*\S.*)?|clang-format[ \t]+(?:off|on)(?:[ \t]*:[ \t]*\S.*)?|IWYU[ \t]+pragma:[ \t]*(?:export|keep|associated|always_keep|begin_exports|end_exports|begin_keep|end_keep|private(?:,[ \t]+include[ \t]+(?:<[^>]+>|"[^"]+"))?|no_(?:include|forward-declare)[ \t]+\S+))$`)
	cppFallthrough = lazyre.MustCompile(`^(?:-fallthrough|@fallthrough@|lint -fallthrough|[.! \t]*(?:(?:ELSE,?|INTENTIONAL(?:LY)?) )?FALL(?:S | |-)?THR(?:OUGH|U)[.! \t]*(?:-.*)?|[.! \t]*(?:(?:[Ee]lse,?|[Ii]ntentional(?:ly)?) )?(?:[Ff]all(?:s | |-)?[Tt]hr(?:ough|u))[.! \t]*(?:-.*)?)$`)
	cppFallthroughTarget = lazyre.MustCompile(`^(?:case\b|default[ \t]*:)`)
	styluaControl = lazyre.MustCompile(`^stylua:[ \t]*ignore(?:[ \t]+(?:start|end))?$`)
	luaCheckOption = lazyre.MustCompile(`^(?:(?:no[ \t]+)?(?:global|unused(?: args| secondaries)?|redefined|self|compat|module|allow defined(?: top)?)|no max (?:(?:code|string|comment) )?line length|max (?:(?:code|string|comment) )?line length[ \t]+[0-9]+|std[ \t]+[a-z0-9_+.-]+|(?:new read globals|new globals|read globals|not globals|globals|ignore)(?:[ \t]+[A-Za-z0-9_.*:-]+)*|(?:enable|only)(?:[ \t]+[A-Za-z0-9_.*:-]+)+)$`)
	yamlControl = lazyre.MustCompile(`^(?:yamllint[ \t]+(?:disable(?:-line)?|enable)(?:[ \t]+rule:[a-z][a-z0-9-]*)*|yaml-language-server:[ \t]+\$schema=\S+)$`)
	hclControl = lazyre.MustCompile(`^(?:tflint-ignore(?:-file)?[ \t]*:[ \t]*` + lintNames +
		`|checkov:skip=[A-Z0-9_]+(?::[ \t]*\S.*)?|(?:trivy|tfsec):ignore:[A-Za-z0-9][A-Za-z0-9_-]*(?:\[[^\]]+\])?(?::[a-z]+:[^ \t]+)*)$`)
	sqlControl = lazyre.MustCompile(`^sqlfluff:(?:[a-z][a-z0-9_.-]*:)+[^ \t]+$`)
	commonControl = lazyre.MustCompile(`^(?:keep-sorted[ \t]+(?:end|start(?:[ \t]+[a-z_]+=[^ \t]+)*)|gitleaks:allow|@formatter:[ \t]*(?:off|on)|noinspection[ \t]+[A-Z][a-zA-Z0-9_]*(?:[ \t]*,[ \t]*[A-Z][a-zA-Z0-9_]*)*|` +
		`(?i:(?:cspell|spell-checker|spellchecker):[ \t]*(?:disable(?:-line|-next-line)?|enable|(?:ignore|words|dictionaries)(?:[ \t,]+[\pL\pN_.-]+)+|(?:disable|enable)CompoundWords|(?:ignore|include)RegExp[ \t]+\S.*)))$`)
	jsImportTag = lazyre.MustCompile(`^(?:\{[ \t]*` + jsName + `(?:[ \t]+as[ \t]+` + jsName + `)?(?:[ \t]*,[ \t]*` + jsName + `(?:[ \t]+as[ \t]+` + jsName + `)?)*[ \t]*,?[ \t]*\}|\*[ \t]+as[ \t]+` + jsName + `)[ \t]+from[ \t]+(?:"[^"\n]+"|'[^'\n]+')$`)
	jsTypedefName = lazyre.MustCompile(`^` + jsName + `$`)
)

type directiveScan struct {
	name, lang  string
	lines, code []string
	firstCode   int
	scriptLine  int
	moduleLines []moduleDirective
	goKinds     []goCommentKind
	cppGuard    string
	cppGuardEnd int
}

func newDirectiveScan(name string, entry config.LangEntry, source string, lines, code []string, spans []sourceComment, allowDocs bool) directiveScan {
	d := directiveScan{name: filepath.Base(name), lang: entry.ASTLang, lines: lines, code: code, firstCode: len(code) + 1}
	switch filepath.Ext(name) {
	case ".go":
		d.lang = "go"
	case ".yaml", ".yml", ".clang-format":
		d.lang = "yaml"
	case ".hcl", ".tf", ".tfvars":
		d.lang = "hcl"
	case ".sql":
		d.lang = "sql"
	case ".py":
		d.lang = "python"
	case ".luacheckrc":
		d.lang = "lua"
	}
	if shellSourceFile(name, entry) {
		d.lang = "bash"
	}
	for i, code := range d.code {
		if i == 0 && d.javascript() && shebang.MatchString(strings.TrimSuffix(d.lines[i], "\r")) {
			continue
		}
		if hasNonSpace(strings.TrimPrefix(code, "\ufeff")) {
			d.firstCode = i + 1
			break
		}
	}
	if d.name == "go.mod" {
		d.moduleLines = goModuleLines(code)
	}
	if d.lang == "python" {
		d.scriptLine = scriptMetadataStart(lines, spans)
	}
	switch d.lang {
	case "go":
		d.goKinds = goCommentKinds(name, source, len(lines), allowDocs, possibleKubeMarkers(spans))
	case "cpp", "c":
		d.cppGuard, d.cppGuardEnd = cppHeaderGuard(name, code, d.firstCode-1)
	}
	return d
}

func (d directiveScan) exemptions(span sourceComment, directivesOnly bool) []bool {
	exempt := licenseHeaderLines(span, d.firstCode)
	lineCount := len(span.lines)
	js := d.javascript()
	if js && eslintEnvBlock(span) {
		return markDirectiveLines(exempt, lineCount, 0, lineCount-1)
	}
	for i := 0; i < lineCount; i++ {
		line := span.lines[i]
		n := span.start + i
		if scopedMarkerExempts(line) {
			exempt = markDirectiveLines(exempt, lineCount, i, i)
			continue
		}
		if span.pythonDoc || span.bareString {
			continue
		}
		goKind := d.goKind(n)
		if goKind&(goCgoPreamble|goExampleOutput) != 0 {
			exempt = markDirectiveLines(exempt, lineCount, i, i)
			continue
		}
		if line.body == "" {
			continue
		}
		if js && span.starDocBlock() {
			if end := jsDocTypeEnd(span.lines, i); end >= 0 {
				exempt = markDirectiveLines(exempt, lineCount, i, end)
				i = end
				continue
			}
		}
		if module := d.moduleDirectiveAt(span, i); module == moduleRetract {
			exempt = markDirectiveLines(exempt, lineCount, i, i)
			continue
		} else if (module == moduleName || goKind&goDocComment != 0) && (i == 0 || span.lines[i-1].body == "") && strings.HasPrefix(line.body, "Deprecated:") {
			end := i
			if directivesOnly {
				for end+1 < lineCount && span.lines[end+1].body != "" {
					end++
				}
			}
			exempt = markDirectiveLines(exempt, lineCount, i, end)
			i = end
			continue
		}
		if n == d.scriptLine {
			if end, authored := scriptMetadataEnd(d.lines[n-1 : span.end()]); end > 0 {
				exempt = markDirectiveLines(exempt, lineCount, i, i+end)
				for _, row := range authored {
					exempt[i+row] = false
				}
				i += end
				continue
			}
		}
		if d.machineLine(span, i) && (!directivesOnly || !d.hasDetachedProse(line.body)) {
			exempt = markDirectiveLines(exempt, lineCount, i, i)
		}
	}
	return exempt
}

func markDirectiveLines(exempt []bool, lineCount, first, last int) []bool {
	if exempt == nil {
		exempt = make([]bool, lineCount)
	}
	for i := first; i <= last; i++ {
		exempt[i] = true
	}
	return exempt
}

func (d directiveScan) machineLine(span sourceComment, row int) bool {
	line := span.lines[row]
	n := span.start + row
	body, raw := line.body, line.raw
	header := n < d.firstCode && line.full
	js := d.javascript()
	if n == 1 && (d.lang == "bash" || d.lang == "python" || d.lang == "lua" || js) && shebang.MatchString(strings.TrimSuffix(d.lines[0], "\r")) {
		return true
	}
	if name, ok := strings.CutPrefix(body, kubeScaffoldPrefix); ok {
		return kubebuilderScaffoldMarker(d.name, d.lines[n-1], raw, name)
	}
	if n == 1 || n == 2 && shebang.MatchString(strings.TrimSuffix(d.lines[0], "\r")) {
		if emacsModeline.MatchString(body) {
			return true
		}
	}
	if (n <= 5 || n > len(d.lines)-5) && isVimModeline(raw, body) {
		return true
	}
	if raw == "# "+body {
		switch body {
		case "substrate-managed", "substrate-repo-owned", "substrate:profile-toolchain":
			return line.full
		}
	}
	if commonControl.MatchString(body) {
		return true
	}
	if d.moduleLines != nil && d.moduleLines[n-1] == moduleRequire && goIndirect.MatchString(body) {
		return true
	}
	if js {
		return d.jsDirective(span, row, header)
	}
	switch d.lang {
	case "go":
		return d.goDirective(span, row, header)
	case "bash":
		return validShellCheck(body)
	case "python":
		return d.pythonDirective(span, row, header)
	case "cpp", "c":
		if cppControl.MatchString(body) || cppcheckAt(span, row) || d.cppClosingComment(span, row) {
			return true
		}
		if cppFallthrough.MatchString(body) {
			return cppFallthroughTarget.MatchString(d.followingCode(span, n))
		}
	case "lua":
		return styluaControl.MatchString(body) || luaCheckDirective(body) || luaAnnotation(raw, body)
	case "yaml":
		if !strings.HasPrefix(raw, "#") {
			return false
		}
		if body == "prettier-ignore" && line.full && n < len(d.code) {
			return hasNonSpace(d.code[n])
		}
		if yamlControl.MatchString(body) && (!strings.HasPrefix(body, "yaml-language-server:") || header) || n == 1 && body == "yamllint disable-file" {
			return true
		}
		return d.pinnedVersion(body, n) || d.renovateDirective(line, n)
	case "hcl":
		return hclControl.MatchString(body)
	case "sql":
		if strings.HasPrefix(raw, "--") {
			return sqlControl.MatchString(body) || sqlNoqaDirective(body) || sqlToolAnnotation(d.lines[n-1])
		}
		return span.block && !span.starDocBlock() && row == 0 && sqlNoqaDirective(body)
	}
	return false
}

func (d directiveScan) goDirective(span sourceComment, row int, header bool) bool {
	line := span.lines[row]
	if header && (constraint.IsGoBuild(line.raw) || constraint.IsPlusBuild(line.raw)) {
		_, err := constraint.Parse(line.raw)
		return err == nil
	}
	if line.full && strings.HasPrefix(line.raw, "//") && kubernetesMarker(line.body, d.goKind(span.start+row)) {
		return true
	}
	if strings.HasPrefix(line.raw, "//") && goNolint.MatchString(line.body) {
		return true
	}
	if line.raw == "//"+line.body {
		if goLinter.MatchString(line.body) || goPragma.MatchString(line.body) {
			return true
		}
		n := span.start + row
		if header && goDebug.MatchString(line.body) && (strings.HasSuffix(d.name, "_test.go") || d.firstCode <= len(d.code) && goMain.MatchString(d.code[d.firstCode-1])) {
			return true
		}
		if goWasm.MatchString(line.body) || line.body == "go:fix inline" {
			next := d.followingCode(span, n)
			return line.full && (strings.HasPrefix(next, "func ") || strings.HasPrefix(next, "func\t"))
		}
		if pattern, ok := strings.CutPrefix(line.body, "go:embed"); ok && len(pattern) > 0 && isSpaceByte(pattern[0]) {
			next := d.followingCode(span, n)
			return line.full && hasNonSpace(pattern) && (strings.HasPrefix(next, "var ") || strings.HasPrefix(next, "var\t"))
		}
		if strings.HasPrefix(d.lines[n-1], "//go:generate ") || strings.HasPrefix(d.lines[n-1], "//go:generate\t") {
			return strings.TrimSpace(strings.TrimPrefix(line.body, "go:generate")) != ""
		}
		if m := cgoExport.FindStringSubmatch(line.body); m != nil {
			next := d.followingCode(span, n)
			return strings.HasPrefix(next, "func "+m[1]+"(") || strings.HasPrefix(next, "func "+m[1]+" (")
		}
	}
	return (strings.HasPrefix(line.body, "#nosec") || line.raw == "//"+line.body) && goSec.MatchString(line.body) ||
		span.block && strings.HasPrefix(line.raw, "/*line ") && goPragma.MatchString(line.body)
}

func (d directiveScan) pythonDirective(span sourceComment, row int, header bool) bool {
	line := span.lines[row]
	n := span.start + row
	if line.full && n <= 2 && (n == 1 || d.firstCode > 1) && codingCookie.MatchString(line.body) {
		return true
	}
	if header && (line.body == "pyre-strict" || line.body == "pyre-unsafe" || line.body == "pyre-ignore-all-errors") {
		return true
	}
	if pythonControl.MatchString(line.body) || pythonTypeIgnore.MatchString(line.body) || pythonCoveragePragma.MatchString(line.body) {
		return true
	}
	if t, ok := strings.CutPrefix(line.body, "type:"); ok {
		code := d.code[n-1]
		if line.full && n > 1 {
			code = d.code[n-2]
		}
		t = strings.TrimSpace(t)
		if value, tail, ok := strings.Cut(t, " #"); ok && tail != "" {
			t = strings.TrimSpace(value)
		}
		return pythonTypeSite.MatchString(code) && typeExpression(t, false)
	}
	return false
}

func (d directiveScan) jsDirective(span sourceComment, row int, header bool) bool {
	line := span.lines[row]
	body := line.body
	if header {
		if tsReference.MatchString(line.raw) || body == "@ts-check" || body == "@ts-nocheck" || body == "deno-fmt-ignore-file" || body == "prettier-ignore-file" ||
			body == "deno-lint-ignore-file" || strings.HasPrefix(body, "deno-lint-ignore-file ") && jsControl.MatchString("deno-lint-ignore"+strings.TrimPrefix(body, "deno-lint-ignore-file")) {
			return true
		}
		if span.block && jsxPragma.MatchString(body) {
			return true
		}
		if biomeFile.MatchString(body) || flowPragma.MatchString(body) || span.block && (body == "@format" || body == "@prettier") && d.isFirstDocblock(span, true) {
			return true
		}
		if env := jsTestEnvironment.FindStringSubmatch(body); env != nil && (env[1] == "vitest" || d.isFirstDocblock(span, false)) {
			return true
		}
	}
	if span.block && (eslintBlock.MatchString(body) || body == "#__PURE__" || body == "@__PURE__") {
		return true
	}
	if span.dynamicImport && !span.starDocBlock() && (span.block && body == "@vite-ignore" || strings.HasPrefix(body, "webpack") && webpackMagicComment(body)) {
		return true
	}
	if jsSourceMap.MatchString(body) || jsControl.MatchString(body) || istanbulPragma.MatchString(body) || eslintLine.MatchString(body) || line.full && region.MatchString(line.raw) {
		return true
	}
	return false
}

func luaCheckDirective(body string) bool {
	text, ok := strings.CutPrefix(body, "luacheck:")
	if !ok {
		return false
	}
	text = strings.TrimSpace(text)
	word, rest, _ := cutFirstWord(text)
	if word == "push" {
		if rest == "" {
			return true
		}
		text = rest
	} else if text == "pop" {
		return true
	}
	for _, part := range strings.Split(text, ",") {
		if !luaCheckOption.MatchString(normalizeCommentText(part)) {
			return false
		}
	}
	return true
}

func (d directiveScan) followingCode(span sourceComment, n int) string {
	if n == span.end() && hasNonSpace(span.after) {
		return strings.TrimSpace(span.after)
	}
	for _, code := range d.code[n:] {
		if hasNonSpace(code) {
			return strings.TrimSpace(code)
		}
	}
	return ""
}

func (d directiveScan) pinnedVersion(body string, n int) bool {
	code := strings.TrimSpace(d.code[n-1])
	if tail, ok := strings.CutPrefix(code, "-"); ok && len(tail) > 0 && isSpaceByte(tail[0]) {
		code = strings.TrimSpace(tail)
	}
	key, value, ok := strings.Cut(code, ":")
	if !ok {
		return false
	}
	value = strings.TrimSpace(value)
	if len(value) >= 2 && (value[0] == '\'' || value[0] == '"') && value[0] == value[len(value)-1] {
		value = value[1 : len(value)-1]
	}
	switch key {
	case "uses":
		action, sha, ok := strings.Cut(value, "@")
		return ok && action != "" && !strings.ContainsAny(action, " \t'\"#") && gitSHA.MatchString(sha) && versionPin.MatchString(body)
	case "rev":
		return gitSHA.MatchString(value) && frozenTag.MatchString(body)
	}
	return false
}

type moduleDirective uint8

const (
	moduleOther moduleDirective = iota + 1
	moduleName
	moduleRequire
	moduleRetract
)

func (d directiveScan) moduleDirectiveAt(span sourceComment, row int) moduleDirective {
	if d.moduleLines == nil {
		return 0
	}
	n := span.start + row
	if !span.lines[row].full {
		return d.moduleLines[n-1]
	}
	if span.end() < len(d.moduleLines) {
		return d.moduleLines[span.end()]
	}
	return 0
}

func goModuleLines(code []string) []moduleDirective {
	found := make([]moduleDirective, len(code))
	var group moduleDirective
	for i, line := range code {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if fields[0] == ")" {
			group = 0
			continue
		}
		kind := group
		openingGroup := false
		if group == 0 {
			switch fields[0] {
			case "module":
				kind = moduleName
			case "require":
				kind = moduleRequire
			case "retract":
				kind = moduleRetract
			default:
				kind = moduleOther
			}
			fields = fields[1:]
			if len(fields) == 1 && fields[0] == "(" {
				group, openingGroup = kind, true
			}
		}
		switch kind {
		case moduleName:
			if len(fields) == 1 {
				found[i] = kind
			}
		case moduleRequire:
			if len(fields) == 2 && goRequiredVersion.MatchString(strings.Trim(fields[1], "\"`")) {
				found[i] = kind
			}
		case moduleRetract:
			if openingGroup || validRetraction(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "retract"))) {
				found[i] = kind
			}
		}
	}
	return found
}

func validRetraction(text string) bool {
	if strings.HasPrefix(text, "[") && strings.HasSuffix(text, "]") {
		lo, hi, ok := strings.Cut(text[1:len(text)-1], ",")
		return ok && goRequiredVersion.MatchString(strings.Trim(strings.TrimSpace(lo), "\"`")) &&
			goRequiredVersion.MatchString(strings.Trim(strings.TrimSpace(hi), "\"`"))
	}
	return goRequiredVersion.MatchString(strings.Trim(text, "\"`"))
}


func scriptMetadataStart(lines []string, spans []sourceComment) int {
	start := 0
	for _, span := range spans {
		if span.doc {
			continue
		}
		for i := range span.lines {
			n := span.start + i
			if strings.TrimSuffix(lines[n-1], "\r") == "# /// script" {
				if start != 0 {
					return 0
				}
				start = n
			}
		}
	}
	return start
}


func validShellCheck(body string) bool {
	tail, ok := strings.CutPrefix(body, "shellcheck")
	if !ok || len(tail) == 0 || !isSpaceByte(tail[0]) {
		return false
	}
	tail = strings.TrimLeft(tail, " \t")
	for count := 0; ; count++ {
		if tail == "" || tail[0] == '#' {
			return count > 0
		}
		m := shellCheckPair.FindStringSubmatch(tail)
		if m == nil {
			return false
		}
		value := m[2] + m[3] + m[4]
		switch m[1] {
		case "disable":
			if !shellCheckCodes.MatchString(value) {
				return false
			}
		case "shell":
			switch value {
			case "sh", "bash", "dash", "ksh", "busybox":
			default:
				return false
			}
		case "extended-analysis", "external-sources":
			if value != "true" && value != "false" {
				return false
			}
		case "enable", "source", "source-path":
			if value == "" {
				return false
			}
		default:
			return false
		}
		tail = tail[len(m[0]):]
	}
}

func isVimModeline(raw, body string) bool {
	start := strings.Index(raw, body)
	if start < 1 || !isSpaceByte(raw[start-1]) {
		return false
	}
	m := vimModeline.FindStringSubmatch(body)
	if m == nil {
		return false
	}
	word, tail, _ := cutFirstWord(m[2])
	var options []string
	switch {
	case word == "set" || word == "se" && m[1][0] != 'V':
		if !strings.HasSuffix(tail, ":") {
			return false
		}
		options = strings.Fields(strings.TrimSuffix(tail, ":"))
	case m[1][0] == 'V' || strings.HasPrefix(raw, "/*"):
		return false
	default:
		options = strings.FieldsFunc(m[2], func(r rune) bool { return r == ' ' || r == '\t' || r == ':' })
	}
	for _, opt := range options {
		if !vimOption.MatchString(opt) {
			return false
		}
	}
	return len(options) > 0
}

var (
	luaNamedType = lazyre.MustCompile(`^(?:` + identifier + `|\.\.\.)\??$`)
	luaDiagnostics = lazyre.MustCompile(`^(?:disable(?:-line|-next-line)?|enable)(?:[ \t]*:[ \t]*[a-z][a-z0-9-]*(?:[ \t]*,[ \t]*[a-z][a-z0-9-]*)*)?$`)
	luaLiteral = lazyre.MustCompile(`^(?:'[^'\n]*'|"[^"\n]*"|` + identifier + `(?:\.` + identifier + `)*)$`)
)

func luaAnnotation(raw, body string) bool {
	if strings.HasPrefix(raw, "---|") {
		return typeExpression(strings.TrimSpace(raw[len("---|"):]), true)
	}
	if strings.HasPrefix(raw, "--[") && strings.HasPrefix(body, "@as ") {
		return typeExpression(strings.TrimSpace(body[len("@as "):]), true)
	}
	tag, value, ok := cutFirstWord(strings.TrimSpace(strings.TrimPrefix(raw, "---")))
	if !strings.HasPrefix(raw, "---") {
		return false
	}
	switch tag {
	case "@param", "@field", "@alias", "@cast":
		name, typ, named := cutFirstWord(value)
		if tag == "@field" {
			switch name {
			case "public", "private", "protected", "package":
				name, typ, named = cutFirstWord(typ)
			}
		}
		if !luaNamedType.MatchString(name) && (tag != "@field" || !strings.HasPrefix(name, "[") || !typeExpression(name, true)) {
			return false
		}
		return named && typeExpression(typ, true) || tag == "@alias" && !named
	case "@return":
		if typeExpression(value, true) {
			return true
		}
		if i := strings.LastIndexAny(value, " \t"); i >= 0 && luaNamedType.MatchString(value[i+1:]) {
			return typeExpression(value[:i], true)
		}
	case "@type", "@vararg", "@generic":
		return typeExpression(value, true)
	case "@overload":
		return (strings.HasPrefix(value, "fun(") || strings.HasPrefix(value, "fun<")) && typeExpression(value, true)
	case "@class":
		return typeExpression(strings.TrimSpace(strings.TrimPrefix(value, "(exact) ")), true)
	case "@enum":
		return luaNamedType.MatchString(strings.TrimSpace(strings.TrimPrefix(value, "(key) ")))
	case "@diagnostic":
		return luaDiagnostics.MatchString(value)
	case "@version":
		return luaLSVersion.MatchString(value)
	case "@operator":
		return luaLSOperator(value)
	case "@meta":
		return !ok || luaLiteral.MatchString(value)
	case "@module":
		return luaLiteral.MatchString(value)
	case "@async", "@nodiscard", "@package", "@private", "@protected", "@public", "@deprecated":
		return !ok
	}
	return false
}

func cutFirstWord(text string) (string, string, bool) {
	if i := strings.IndexAny(text, " \t"); i >= 0 {
		return text[:i], strings.TrimSpace(text[i+1:]), true
	}
	return text, "", false
}
