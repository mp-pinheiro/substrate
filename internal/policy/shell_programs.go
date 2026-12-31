package policy

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

type wrapperSpec struct {
	shortValues string
	longValues  []string
	operands    int
	dirFlag     byte
	verb        string
}

var shWrappers = map[string]wrapperSpec{
	"sudo": {
		shortValues: "aCghpRrtTUu",
		longValues:  strings.Fields("--auth-type --chroot --close-from --command-timeout --group --host --other-user --prompt --role --type --user"),
		dirFlag:     'D',
	},
	"env":      {shortValues: "aSu", longValues: []string{"--argv0", "--split-string", "--unset"}, dirFlag: 'C'},
	"nohup":    {},
	"setsid":   {},
	"chronic":  {},
	"unbuffer": {},
	"builtin":  {},
	"command":  {},
	"exec":     {shortValues: "a"},
	"nice":     {shortValues: "n"},
	"ionice":   {shortValues: "cnp"},
	"stdbuf":   {shortValues: "ioe"},
	"taskset":  {shortValues: "c"},
	"timeout":  {shortValues: "sk", operands: 1},
	"flock":    {shortValues: "wE", operands: 1},
	"watch":    {shortValues: "n"},
	"time":     {shortValues: "fo"},
	"uv":       {shortValues: "p", longValues: strings.Fields("--python --project --with --with-editable --with-requirements --env-file --directory"), verb: "run"},
	"poetry":   {verb: "run"},
	"npx":      {shortValues: "pc", longValues: []string{"--package", "--call"}},
}

func wordSet(words string) func() map[string]bool {
	return sync.OnceValue(func() map[string]bool {
		set := map[string]bool{}
		for _, w := range strings.Fields(words) {
			set[w] = true
		}
		return set
	})
}

var (
	shReadOnly = wordSet(`cat tac head tail wc stat file diff cmp grep egrep fgrep zgrep jq more nl cut tr
		column od hexdump strings sha256sum sha1sum sha512sum md5sum cksum b2sum du df test [ [[ true false :
		pwd date env printenv which type hash whoami id uname hostname nproc ps pgrep sleep seq expr fold
		expand paste join comm rev numfmt shellcheck actionlint yamllint tokei difft zcat bzcat
		xzcat free uptime locale tty getconf nm objdump readelf ldd wait jobs set shopt unset return exit break
		continue shift getopts let alias unalias umask ulimit command help compgen mktemp lsof`)
	shNameProducers = wordSet("echo printf ls realpath readlink basename dirname")
	shShells        = wordSet("bash sh zsh dash ksh")
	shAssignWords   = wordSet("export local declare typeset readonly")
	shFileOperands  = wordSet(`rm rmdir unlink shred chmod chown chgrp touch truncate mkdir mkfifo mknod tee sponge
		patch ed ex vi vim nvim nano emacs gzip gunzip bzip2 xz zstd unzip`)
	shDestinations = wordSet("cp install ln rsync scp mv")
	shOutputFlags  = wordSet("-o -O -out -output -outfile --output --out --outfile --out-file --output-file --report-file --dest --destination")
	shInlineCode   = map[string][]string{
		"python": {"-c"}, "node": {"-e", "--eval", "-p", "--print"}, "nodejs": {"-e", "--eval", "-p", "--print"},
		"bun": {"-e", "--eval", "-p", "--print"}, "deno": {"eval"}, "perl": {"-e", "-E"}, "ruby": {"-e"}, "php": {"-r"}, "lua": {"-e"},
	}
	gitReadOnly = wordSet(`diff show log status blame annotate ls-files ls-tree ls-remote cat-file rev-parse rev-list grep archive
		describe shortlog merge-base name-rev for-each-ref show-ref show-branch count-objects check-ignore check-attr
		diff-tree diff-index diff-files whatchanged var version help cherry range-diff verify-commit verify-tag fsck reflog`)
	gitTreeSafe = wordSet(`add commit fetch push tag branch remote config notes gc init clone prune repack pack-refs
		update-ref symbolic-ref commit-tree write-tree hash-object update-index maintenance`)
	jjReadOnly = wordSet(`diff log show status st cat files root version help evolog obslog interdiff file/show file/list
		file/annotate op/log op/show op/diff operation/log operation/show bookmark/list branch/list tag/list config/list
		config/get config/path workspace/list workspace/root git/remote util`)
	jjTreeSafe = wordSet(`describe commit git/fetch git/push git/export git/import bookmark/set bookmark/create bookmark/move
		bookmark/delete bookmark/track bookmark/untrack file/track file/untrack split`)
	shOutputOperandFlags = map[string]func() map[string]bool{
		"uniq": wordSet("-f -s -w --skip-fields --skip-chars --check-chars"),
		"xxd":  wordSet("-c -cols -g -groupsize -l -len -n -name -o -offset -R -s -seek"),
	}
	findNameTests = wordSet("-name -iname -path -ipath -wholename -iwholename -lname -ilname")
	reSedPrint    = lazyre.MustCompile(`^[0-9,$ ]*[pP=]$`)
)

func programName(v wordValue) string {
	if !v.static || len(v.values) != 1 {
		return ""
	}
	return filepath.Base(v.values[0])
}

func interpreterName(name string) string {
	if suffix, ok := strings.CutPrefix(name, "python"); ok && suffix != "" {
		version := suffix[0] >= '0' && suffix[0] <= '9'
		for i := range suffix {
			version = version && (suffix[i] == '.' || suffix[i] >= '0' && suffix[i] <= '9')
		}
		if version {
			return "python"
		}
	}
	if shInlineCode[name] != nil {
		return name
	}
	return ""
}

func (v wordValue) first() string {
	if v.static && len(v.values) > 0 {
		return v.values[0]
	}
	return v.text
}

func (j *judge) unwrapCommand(argv []shArg, env *shEnv) ([]shArg, *shEnv) {
	scope := env
	for len(argv) > 0 {
		name := programName(argv[0].val)
		spec, ok := shWrappers[name]
		if query := len(argv) > 1 && (argv[1].val.first() == "-v" || argv[1].val.first() == "-V"); !ok || (name == "command" && query) {
			break
		}
		i, operands := 1, spec.operands
		var dir string
		var dirArg *wordValue
	scan:
		for i < len(argv) {
			val := &argv[i].val
			arg := val.first()
			switch {
			case len(arg) > 1 && arg[0] == '-':
				if arg == "--" {
					i += 1 + operands
					break scan
				}
				value, separate, chdir := spec.option(arg)
				if separate {
					i++
					if i >= len(argv) {
						break scan
					}
					val = &argv[i].val
					value = val.first()
				}
				if name == "env" && envSplitsString(arg) {
					return envSplitCommand(value, argv[i+1:]), scope
				}
				if chdir {
					dir, dirArg = value, val
				}
				i++
			case name == "env" && arg == "-":
				i++
			case operands > 0:
				operands--
				i++
			default:
				break scan
			}
		}
		if name == "env" || name == "sudo" {
			for ; i < len(argv) && reEnvAssign.MatchString(argv[i].val.first()); i++ {
				parts := argv[i].word.parts
				if len(parts) > 0 && parts[0].kind == partLiteral && strings.HasPrefix(parts[0].text, "HOME=") {
					home := append([]wordPart{}, parts...)
					home[0].text = home[0].text[len("HOME="):]
					scope = scope.clone()
					j.assign(shAssign{name: "HOME", value: shWord{parts: home}}, scope)
				}
			}
		}
		if spec.verb != "" {
			if i == len(argv) || argv[i].val.first() != spec.verb {
				break
			}
			i++
			for i < len(argv) && strings.HasPrefix(argv[i].val.first(), "-") {
				arg := argv[i].val.first()
				i++
				if arg == "--" {
					break
				}
				if _, separate, _ := spec.option(arg); separate {
					i++
				}
			}
		}
		if i >= len(argv) {
			if name == "env" {
				return argv[:1], scope
			}
			return nil, scope
		}
		if dirArg != nil {
			if scope == env {
				scope = env.clone()
			}
			applyWrapperDirectory(scope, dir, dirArg)
		}
		argv = argv[i:]
	}
	return argv, scope
}

func longFlagMatches(arg, flag string) bool {
	return arg == flag || len(arg) > 2 && strings.HasPrefix(flag, arg)
}

func envSplitsString(arg string) bool {
	if strings.HasPrefix(arg, "--") {
		name, _, _ := strings.Cut(arg, "=")
		return longFlagMatches(name, "--split-string")
	}
	first := strings.IndexAny(arg, "aCSu")
	return first > 0 && arg[first] == 'S'
}

func envSplitCommand(script string, rest []shArg) []shArg {
	var command strings.Builder
	command.WriteString(script)
	for _, a := range rest {
		command.WriteByte(' ')
		if word := a.val.first(); a.val.static {
			command.WriteString("'" + strings.ReplaceAll(word, "'", `'\''`) + "'")
		} else {
			command.WriteString(word)
		}
	}
	literal := func(value string) shArg {
		return shArg{val: wordValue{values: []string{value}, text: value, static: true}}
	}
	return []shArg{literal("sh"), literal("-c"), literal(command.String())}
}

func (s wrapperSpec) option(arg string) (value string, separate, chdir bool) {
	if strings.HasPrefix(arg, "--") {
		name, value, attached := strings.Cut(arg, "=")
		chdir = s.dirFlag != 0 && longFlagMatches(name, "--chdir")
		return value, !attached && (chdir || slices.ContainsFunc(s.longValues, func(flag string) bool { return longFlagMatches(name, flag) })), chdir
	}
	for i := 1; i < len(arg); i++ {
		chdir = arg[i] == s.dirFlag
		if chdir || strings.IndexByte(s.shortValues, arg[i]) >= 0 {
			return arg[i+1:], i+1 == len(arg), chdir
		}
	}
	return "", false, false
}

func applyWrapperDirectory(env *shEnv, dir string, arg *wordValue) {
	cwd, known := env.cwd, env.state == cwdKnown
	env.cwd, env.state = "", cwdUnknown
	if dir == "" || !arg.static || arg.glob || len(arg.values) != 1 {
		return
	}
	if !filepath.IsAbs(dir) {
		if !known {
			return
		}
		dir = cwd + "/" + dir
	}
	path, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return
	}
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		env.cwd, env.state = path, cwdKnown
	}
}

func containsString(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

func hasShortFlag(args []string, letter byte) bool {
	for _, a := range args {
		if len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.IndexByte(a, letter) > 0 {
			return true
		}
	}
	return false
}

func hasLongFlag(args []string, names ...string) bool {
	for _, a := range args {
		for _, name := range names {
			if flag, _, _ := strings.Cut(a, "="); longFlagMatches(flag, name) {
				return true
			}
		}
	}
	return false
}

func allStatic(args []shArg) bool {
	for _, a := range args {
		if !a.val.static {
			return false
		}
	}
	return true
}

func operandsOf(args []string) []string {
	var out []string
	for _, a := range args {
		if a == "" || a[0] != '-' || a == "-" {
			out = append(out, a)
		}
	}
	return out
}

func readOnlyProgram(name string, args []string) bool {
	if shReadOnly()[name] || shNameProducers()[name] {
		return true
	}
	switch name {
	case "sort", "scc":
		return !hasShortFlag(args, 'o') && !hasLongFlag(args, "--output")
	case "tree":
		return !hasShortFlag(args, 'o')
	case "cloc":
		return !hasLongFlag(args, "--out", "--report-file")
	case "less":
		return !hasShortFlag(args, 'o') && !hasShortFlag(args, 'O') && !hasLongFlag(args, "--log-file", "--LOG-FILE")
	case "man", "bat", "delta":
		return len(pagerCommands(name, args)) == 0
	case "uniq":
		return outputOperand(name, args) < 0
	case "rg", "ag":
		return !hasLongFlag(args, "--pre")
	case "xxd":
		return !hasShortFlag(args, 'r') && outputOperand(name, args) < 0
	case "yq":
		return !hasShortFlag(args, 'i') && !hasLongFlag(args, "--inplace", "--in-place")
	case "gzip", "gunzip", "bzip2", "xz", "zstd":
		return hasShortFlag(args, 'c') || hasLongFlag(args, "--stdout", "--to-stdout")
	case "unzip":
		return hasShortFlag(args, 'p') || hasShortFlag(args, 'l') || hasShortFlag(args, 't')
	case "shfmt", "gofmt":
		return !hasShortFlag(args, 'w') && !hasLongFlag(args, "--write")
	case "go":
		ops := operandsOf(args)
		return len(ops) > 0 && wordSet("version list doc vet help")()[ops[0]]
	}
	return false
}

func pagerCommands(name string, args []string) []string {
	var pagers []string
	for i, a := range args {
		flag, value, attached := strings.Cut(a, "=")
		switch {
		case attached && len(flag) > 2 && longFlagMatches(flag, "--pager"):
			pagers = append(pagers, value)
		case (name == "man" && a == "-P" || len(a) > 2 && longFlagMatches(a, "--pager")) && i+1 < len(args):
			pagers = append(pagers, args[i+1])
		case name == "man" && len(a) > 2 && strings.HasPrefix(a, "-P"):
			pagers = append(pagers, a[2:])
		}
	}
	return pagers
}

func outputOperand(name string, args []string) int {
	valueFlags := shOutputOperandFlags[name]
	if valueFlags == nil {
		return -1
	}
	seen := false
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case valueFlags()[a]:
			i++
		case a == "-" || !strings.HasPrefix(a, "-"):
			if seen {
				return i
			}
			seen = true
		}
	}
	return -1
}

func sedInPlace(args []string) bool {
	if hasLongFlag(args, "--in-place") {
		return true
	}
	for _, a := range args {
		if len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.IndexByte(a, 'i') > 0 && !strings.ContainsAny(a, "ef") {
			return true
		}
		if strings.HasPrefix(a, "-i") {
			return true
		}
	}
	return false
}

func sedFileOperands(args []shArg) []shArg {
	scriptGiven := false
	for _, a := range args {
		if s := a.val.first(); s == "-e" || s == "-f" || strings.HasPrefix(s, "--expression") || strings.HasPrefix(s, "--file") {
			scriptGiven = true
		}
	}
	var files []shArg
	skip := false
	for _, a := range args {
		s := a.val.first()
		switch {
		case skip:
			skip = false
		case s == "-e" || s == "-f":
			skip = true
		case strings.HasPrefix(s, "-") && s != "-":
		case !scriptGiven:
			scriptGiven = true
		default:
			files = append(files, a)
		}
	}
	return files
}

func flagValue(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
		if strings.HasPrefix(a, flag+"=") {
			return a[len(flag)+1:]
		}
	}
	return ""
}

func pathShaped(value string) bool {
	if value == "" {
		return false
	}
	for i := range len(value) {
		c := value[i]
		if !isNameChar(c) && strings.IndexByte("./~+@%-*?[]", c) < 0 {
			return false
		}
	}
	return true
}

func pathCandidates(value string) []string {
	if strings.HasPrefix(value, "-") {
		eq := strings.IndexByte(value, '=')
		if eq < 0 {
			return nil
		}
		value = value[eq+1:]
	}
	candidates := []string{value}
	for _, sep := range [...]string{"=", ",", ":"} {
		if strings.Contains(value, sep) {
			candidates = append(candidates, strings.Split(value, sep)...)
		}
	}
	return candidates
}
