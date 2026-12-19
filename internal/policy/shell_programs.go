package policy

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

type wrapperSpec struct {
	shortValues string
	longValues  []string
	operands    int
	dirFlag     byte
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
	shReadOnly = wordSet(`cat tac head tail wc stat file diff cmp grep egrep fgrep zgrep jq less more bat nl cut tr
		column od hexdump strings sha256sum sha1sum sha512sum md5sum cksum b2sum du df test [ [[ true false :
		pwd tree date env printenv which type hash whoami id uname hostname nproc ps pgrep sleep seq expr fold
		expand paste join comm rev numfmt shellcheck actionlint yamllint tokei cloc scc delta difft zcat bzcat
		xzcat free uptime locale tty getconf nm objdump readelf ldd wait jobs set shopt unset return exit break
		continue shift getopts let alias unalias umask ulimit command help compgen mktemp lsof man`)
	shNameProducers = wordSet("echo printf ls realpath readlink basename dirname")
	shShells        = wordSet("bash sh zsh dash ksh")
	shAssignWords   = wordSet("export local declare typeset readonly")
	shFileOperands  = wordSet(`rm rmdir unlink shred mv chmod chown chgrp touch truncate mkdir mkfifo mknod tee sponge
		patch ed ex vi vim nvim nano emacs gzip gunzip bzip2 xz zstd unzip`)
	shDestinations = wordSet("cp install ln rsync scp")
	shOutputFlags  = wordSet("-o -O -out -output -outfile --output --out --outfile --out-file --output-file --dest --destination")
	shInlineCode   = map[string][]string{
		"python": {"-c"}, "python3": {"-c"}, "node": {"-e", "--eval", "-p", "--print"}, "nodejs": {"-e", "--eval", "-p", "--print"},
		"bun": {"-e", "--eval", "-p", "--print"}, "deno": {"eval"}, "perl": {"-e", "-E"}, "ruby": {"-e"}, "php": {"-r"}, "lua": {"-e"},
	}
	gitReadOnly = wordSet(`diff show log status blame annotate ls-files ls-tree ls-remote cat-file rev-parse rev-list grep
		describe shortlog merge-base name-rev for-each-ref show-ref show-branch count-objects check-ignore check-attr
		diff-tree diff-index diff-files whatchanged var version help cherry range-diff verify-commit verify-tag fsck reflog`)
	gitTreeSafe = wordSet(`add commit fetch push tag branch remote config notes gc init clone prune repack pack-refs
		update-ref symbolic-ref commit-tree write-tree hash-object update-index maintenance`)
	jjReadOnly = wordSet(`diff log show status st cat files root version help evolog obslog interdiff file/show file/list
		file/annotate op/log op/show op/diff operation/log operation/show bookmark/list branch/list tag/list config/list
		config/get config/path workspace/list workspace/root git/remote util`)
	jjTreeSafe = wordSet(`describe commit git/fetch git/push git/export git/import bookmark/set bookmark/create bookmark/move
		bookmark/delete bookmark/track bookmark/untrack file/track file/untrack split`)
	findActions   = wordSet("-delete -exec -execdir -ok -okdir -fprint -fprint0 -fprintf -fls")
	findNameTests = wordSet("-name -iname -path -ipath -wholename -iwholename -lname -ilname")
	reSedPrint    = lazyre.MustCompile(`^[0-9,$ ]*[pP=]$`)
)

func programName(v wordValue) string {
	if !v.static || len(v.values) != 1 {
		return ""
	}
	return filepath.Base(v.values[0])
}

func (v wordValue) first() string {
	if v.static && len(v.values) > 0 {
		return v.values[0]
	}
	return v.text
}

func unwrapCommand(argv []shArg, env *shEnv) ([]shArg, *shEnv) {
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
			for i < len(argv) && reEnvAssign.MatchString(argv[i].val.first()) {
				i++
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

func (s wrapperSpec) option(arg string) (value string, separate, chdir bool) {
	if strings.HasPrefix(arg, "--") {
		name, value, attached := strings.Cut(arg, "=")
		chdir = s.dirFlag != 0 && name == "--chdir"
		return value, !attached && (chdir || containsString(s.longValues, name)), chdir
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
			if a == name || strings.HasPrefix(a, name+"=") {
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
	case "sort":
		return !hasShortFlag(args, 'o') && !hasLongFlag(args, "--output")
	case "uniq":
		return len(operandsOf(args)) < 2
	case "rg", "ag":
		return !hasLongFlag(args, "--pre")
	case "xxd":
		return !hasShortFlag(args, 'r')
	case "yq":
		return !hasShortFlag(args, 'i') && !hasLongFlag(args, "--inplace", "--in-place")
	case "shfmt", "gofmt":
		return !hasShortFlag(args, 'w') && !hasLongFlag(args, "--write")
	case "go":
		ops := operandsOf(args)
		return len(ops) > 0 && wordSet("version list doc vet help")()[ops[0]]
	}
	return false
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
