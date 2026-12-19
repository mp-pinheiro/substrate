package policy

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var (
	jjValueFlags  = wordSet("-R --repository --color --at-op --at-operation --config --config-file --config-toml")
	gitValueFlags = wordSet("-C -c --git-dir --work-tree --namespace --config-env --exec-path")
	jjGroups      = wordSet("file op operation bookmark branch tag config workspace git util sparse")
	jjBuiltins    = wordSet(`abandon absorb arrange bisect bookmark commit config converge describe diff diffedit duplicate edit
		evolution-log evolog file fix gerrit git help interdiff log metaedit new next op operation parallelize prev rebase redo
		resolve restore revert root run show sign simplify-parents sparse split squash status tag undo unsign util version workspace`)
	gitBuiltins = wordSet(`am apply bisect checkout cherry-pick clean merge mv pull rebase reset restore rm stash switch worktree`)
	jjDefaults  = map[string]string{"b": "bookmark", "ci": "commit", "desc": "describe", "st": "status"}
)

type vcsInvocation struct {
	program, cwd, target, verb string
	subcommand                 string
	args                       []string
	verbIndex, subIndex        int
	execCwd, gitDir, workTree  string
	options                    []string
	explicitTarget             bool
}

func readVCSArgv(program string, args []shArg, flat []string, cwd string) vcsInvocation {
	v := vcsInvocation{program: program, execCwd: cwd, verbIndex: -1, subIndex: -1}
	valueFlags := gitValueFlags()
	if program == "jj" {
		valueFlags = jjValueFlags()
	}
	var repo, gitDir, workTree string
	var gitDirSet, workTreeSet bool
	for i := 0; i < len(flat); i++ {
		arg := flat[i]
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			if v.verbIndex < 0 {
				v.verbIndex, v.verb, v.args = i, arg, flat[i+1:]
				if program == "git" {
					break
				}
			} else if v.subIndex < 0 && jjGroups()[v.verb] {
				v.subcommand, v.subIndex = arg, i
			}
			continue
		}
		if arg == "--" {
			if v.verbIndex < 0 && i+1 < len(flat) {
				v.verbIndex, v.verb, v.args = i+1, flat[i+1], flat[i+2:]
			}
			break
		}
		name, value, attached := strings.Cut(arg, "=")
		if program == "jj" && strings.HasPrefix(name, "-R") && name != "-R" {
			name, value, attached = "-R", arg[2:], true
		}
		if !valueFlags[name] {
			continue
		}
		if !attached {
			if i+1 == len(flat) {
				break
			}
			i++
			value = flat[i]
		}
		literal := args[i].val.static && !args[i].val.glob && len(args[i].val.values) == 1
		switch name {
		case "-R", "--repository":
			v.explicitTarget = true
			repo = literalVCSPath(value, v.execCwd, literal)
		case "-C":
			if value != "" || !literal {
				v.explicitTarget = true
				v.execCwd = literalVCSPath(value, v.execCwd, literal)
			}
		case "--git-dir":
			v.explicitTarget, gitDirSet = true, true
			if literal {
				gitDir = value
			} else {
				gitDir = ""
			}
		case "--work-tree":
			v.explicitTarget, workTreeSet = true, true
			if literal {
				workTree = value
			} else {
				workTree = ""
			}
		case "-c":
			v.options = append(v.options, name, value)
		case "--config", "--config-file", "--config-toml", "--config-env":
			v.options = append(v.options, name+"="+value)
		}
	}
	v.cwd, v.target = v.execCwd, v.execCwd
	if program == "jj" && v.explicitTarget {
		v.cwd, v.target = repo, repo
	}
	if gitDirSet {
		v.gitDir = resolveVCSPath(gitDir, v.execCwd)
		v.target = v.gitDir
	}
	if workTreeSet {
		v.workTree = resolveVCSPath(workTree, v.execCwd)
		v.target = v.workTree
	}
	return v
}

func literalVCSPath(value, cwd string, literal bool) string {
	if !literal || value == "" {
		return ""
	}
	return resolveVCSPath(value, cwd)
}

func resolveVCSPath(value, cwd string) string {
	if value == "" {
		return ""
	}
	if !filepath.IsAbs(value) {
		if cwd == "" {
			return ""
		}
		value = cwd + "/" + value
	}
	if path, err := filepath.EvalSymlinks(value); err == nil {
		return path
	}
	return filepath.Clean(value)
}

func (v vcsInvocation) commitForm() bool {
	if v.program == "git" {
		return v.verb == "commit"
	}
	switch v.verb {
	case "commit", "describe", "squash", "split", "metaedit":
		return true
	}
	return false
}

func (v vcsInvocation) alias() (words []string, script string) {
	if v.program == "jj" {
		if jjBuiltins()[v.verb] {
			return nil, ""
		}
		query := []string{"--ignore-working-copy", "--no-pager", "--color=never"}
		if v.explicitTarget && v.cwd != "" {
			query = append(query, "--repository", v.cwd)
		}
		query = append(query, v.options...)
		query = append(query, "config", "list", "--include-defaults", "-T", "json(value.as_string_list())", "aliases."+strconv.Quote(v.verb))
		if out := v.configOutput(query); json.Unmarshal(out, &words) == nil {
			return words, ""
		}
		if builtin := jjDefaults[v.verb]; builtin != "" {
			return []string{builtin}, ""
		}
		return nil, ""
	}
	if gitBuiltins()[v.verb] || gitReadOnly()[v.verb] || gitTreeSafe()[v.verb] {
		return nil, ""
	}
	query := []string{"--no-pager"}
	if v.gitDir != "" {
		query = append(query, "--git-dir="+v.gitDir)
	}
	if v.workTree != "" {
		query = append(query, "--work-tree="+v.workTree)
	}
	query = append(query, v.options...)
	query = append(query, "config", "--null", "--get", "alias."+v.verb)
	value := strings.TrimSuffix(string(v.configOutput(query)), "\x00")
	if script, ok := strings.CutPrefix(value, "!"); ok {
		return nil, script
	}
	return gitAliasWords(value), ""
}

func (v vcsInvocation) configOutput(argv []string) []byte {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, v.program, argv...)
	cmd.Dir = v.execCwd
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return out
}

func gitAliasWords(value string) []string {
	var words []string
	var word strings.Builder
	var quote byte
	inWord := false
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c == '\\' && quote != '\'':
			if i+1 == len(value) {
				return nil
			}
			word.WriteByte(value[i+1])
			i++
		case c == quote:
			quote = 0
		case quote != 0:
			word.WriteByte(c)
		case c == '\'' || c == '"':
			quote = c
		case strings.IndexByte(" \t\n\r\v\f", c) >= 0:
			if inWord {
				words = append(words, word.String())
				word.Reset()
			}
			inWord = false
			continue
		default:
			word.WriteByte(c)
		}
		inWord = true
	}
	if quote != 0 {
		return nil
	}
	if inWord {
		words = append(words, word.String())
	}
	return words
}

func literalVCSArgs(args []shArg, values []string) []shArg {
	for _, value := range values {
		args = append(args, shArg{word: literalWord(value), val: wordValue{static: true, values: []string{value}, text: value}})
	}
	return args
}

func aliasShellCommand(script string, args []string) string {
	if len(args) == 0 {
		return script
	}
	var command strings.Builder
	command.WriteString(script)
	for _, arg := range args {
		command.WriteString(" '")
		command.WriteString(strings.ReplaceAll(arg, "'", "'\\''"))
		command.WriteByte('\'')
	}
	return command.String()
}

func vcsRoot(dir, marker string) string {
	if !filepath.IsAbs(dir) {
		return ""
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
