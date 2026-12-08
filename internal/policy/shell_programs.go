package policy

import (
	"path/filepath"
	"regexp"
	"strings"
)

type wrapperSpec struct {
	valueFlags []string
	operands   int
}

var shWrappers = map[string]wrapperSpec{
	"sudo":     {valueFlags: []string{"-u", "-g", "-h", "-p", "-C", "-r", "-t", "-U"}},
	"env":      {valueFlags: []string{"-u", "-C", "-S", "--unset", "--chdir"}},
	"nohup":    {},
	"setsid":   {},
	"chronic":  {},
	"unbuffer": {},
	"builtin":  {},
	"command":  {},
	"exec":     {valueFlags: []string{"-a"}},
	"nice":     {valueFlags: []string{"-n"}},
	"ionice":   {valueFlags: []string{"-c", "-n", "-p"}},
	"stdbuf":   {valueFlags: []string{"-i", "-o", "-e"}},
	"taskset":  {valueFlags: []string{"-c"}},
	"timeout":  {valueFlags: []string{"-s", "-k"}, operands: 1},
	"flock":    {valueFlags: []string{"-w", "-E"}, operands: 1},
	"watch":    {valueFlags: []string{"-n"}},
	"time":     {valueFlags: []string{"-f", "-o"}},
}

func wordSet(words string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(words) {
		set[w] = true
	}
	return set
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
	jjGroups      = wordSet("file op operation bookmark branch tag config workspace git util sparse")
	jjValueFlags  = wordSet("-R --repository --color --at-op --at-operation --config --config-file --config-toml")
	gitValueFlags = wordSet("-C -c --git-dir --work-tree --namespace --exec-path")
	findActions   = wordSet("-delete -exec -execdir -ok -okdir -fprint -fprint0 -fprintf -fls")
	findNameTests = wordSet("-name -iname -path -ipath -wholename -iwholename -lname -ilname")
	reSedPrint    = regexp.MustCompile(`^[0-9,$ ]*[pP=]$`)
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

func unwrapCommand(argv []shArg) []shArg {
	for len(argv) > 0 {
		name := programName(argv[0].val)
		spec, ok := shWrappers[name]
		if query := len(argv) > 1 && (argv[1].val.first() == "-v" || argv[1].val.first() == "-V"); !ok || (name == "command" && query) {
			return argv
		}
		i, operands := 1, spec.operands
	scan:
		for i < len(argv) {
			arg := argv[i].val.first()
			switch {
			case containsString(spec.valueFlags, arg):
				i += 2
			case strings.HasPrefix(arg, "-") && arg != "-":
				i++
			case name == "env" && reEnvAssign.MatchString(arg):
				i++
			case operands > 0:
				operands--
				i++
			default:
				break scan
			}
		}
		if i >= len(argv) {
			if name == "env" {
				return argv[:1]
			}
			return nil
		}
		argv = argv[i:]
	}
	return argv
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
	if shReadOnly[name] || shNameProducers[name] {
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
		return len(ops) > 0 && wordSet("version list doc vet help")[ops[0]]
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

func subcommand(args []string, valueFlags, groups map[string]bool) (string, []string) {
	i := 0
	for i < len(args) {
		a := args[i]
		switch {
		case valueFlags[a]:
			i += 2
		case strings.HasPrefix(a, "-"):
			i++
		default:
			if groups[a] && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				return a + "/" + args[i+1], args[i+2:]
			}
			return a, args[i+1:]
		}
	}
	return "", nil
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
