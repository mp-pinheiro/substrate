package policy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/logx"
	"github.com/mp-pinheiro/substrate/internal/prose"
	"github.com/mp-pinheiro/substrate/internal/slop"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

var (
	reJJCommitForms = compileLocaleRegexp("(^|[;&|(`][[:space:]]*)jj[[:space:]]+(commit|describe|squash)([[:space:]]|$)")
	reMessageFlag   = compileLocaleRegexp(`(-m|--message)([[:space:]=])`)
	reConventional  = compileLocaleRegexp(`(-m|--message)[[:space:]=]+["']?(feat|fix|docs|style|refactor|perf|test|build|ci|chore|revert)(\([^)]+\))?!?:[[:space:]]`)
)

func EnforceConventionalCommits(in Input, repoRoot string) Decision {
	if !isJJRepo(repoRoot) {
		return allow()
	}
	cmd := in.Command
	if cmd == "" {
		return allow()
	}
	if !reMessageFlag.match(cmd) {
		return allow()
	}
	if reJJCommitForms.match(cmd) && !reConventional.match(cmd) {
		return block("BLOCKED: commit message must follow Conventional Commits — 'type(scope): subject'. Types: feat, fix, docs, style, refactor, perf, test, build, ci, chore, revert (append ! for breaking). Example: jj commit -m 'feat(auth): add login'.\n")
	}
	proseCheck := messageProseCheck{root: repoRoot}
	if err := proseCheck.shell(cmd); err != nil {
		return block(err.Error() + "\n")
	}
	if warning := proseCheck.warning(); warning != "" {
		return Decision{Level: LevelWarn, Message: warning}
	}
	return allow()
}

type CommitMessageProseError string

func (e CommitMessageProseError) Error() string { return string(e) }

func CheckCommitMessageProse(root, message string) error {
	check := messageProseCheck{root: root}
	err := check.message(message)
	if warning := check.warning(); err == nil && warning != "" {
		logx.Err().Warnf("%s", warning)
	}
	return err
}

type messageProseCheck struct {
	root   string
	loaded bool
	cfg    *config.Config
}

func (c *messageProseCheck) warning() string {
	if c.cfg != nil {
		if err := c.cfg.BasePolicyErr(); err != nil {
			return "substrate: " + err.Error()
		}
	}
	return ""
}

func (c *messageProseCheck) message(message string) error {
	if message == "" {
		return nil
	}
	if !c.loaded {
		cfg, err := commitMessageConfig(c.root)
		if err != nil {
			return err
		}
		c.cfg, c.loaded = cfg, true
	}
	if c.cfg == nil {
		return nil
	}
	var blocked []string
	for _, finding := range prose.CheckText("", message, prose.CommitMessage, c.cfg) {
		if finding.Mode == config.ModeBlock {
			_, detail, _ := strings.Cut(finding.String(), ": ")
			blocked = append(blocked, detail)
		}
	}
	if len(blocked) == 0 {
		return nil
	}
	if warning := c.warning(); warning != "" {
		blocked = append(blocked, warning)
	}
	return CommitMessageProseError("Rewrite the commit message in plain language.\n" + strings.Join(blocked, "\n"))
}

func commitMessageConfig(root string) (*config.Config, error) {
	read, baseErr := committedMessageFiles(root)
	if kitver.Major(root) < 1 {
		if read == nil || baseErr != nil {
			return nil, nil
		}
		version, _, err := read(".substrate/VERSION")
		if err != nil || kitver.ParseMajor(string(version)) < 1 {
			return nil, nil
		}
	}
	if baseErr != nil {
		return nil, fmt.Errorf("read committed message policy: %w", baseErr)
	}
	cfg, err := config.LoadConfig(filepath.Join(root, "substrate.json"))
	if err != nil {
		return nil, fmt.Errorf("load substrate.json: %w", err)
	}
	if err := cfg.PolicyErr(); err != nil {
		return nil, fmt.Errorf("substrate.json: %w", err)
	}
	if read == nil {
		return cfg, nil
	}
	merged, err := slop.BaseConfig(read, cfg)
	if err != nil {
		return nil, fmt.Errorf("committed substrate.json: %w", err)
	}
	return merged, nil
}

func committedMessageFiles(root string) (func(string) ([]byte, bool, error), error) {
	ctx := context.Background()
	revision := "HEAD"
	args := []string{"cat-file", "--batch=%(objecttype)"}
	_, gitErr := os.Lstat(filepath.Join(root, ".git"))
	if gitErr != nil && !errors.Is(gitErr, os.ErrNotExist) {
		return nil, fmt.Errorf("inspect the Git directory: %w", gitErr)
	}
	if isJJRepo(root) && xshell.Have("jj") {
		parents, err := xshell.RunInC(ctx, root, "jj", "--ignore-working-copy", "--no-pager", "log", "-r", "@", "--no-graph", "-T",
			`parents.map(|parent| parent.commit_id()).join("\n")`)
		if err := xshell.Check(parents, err); err != nil {
			return nil, fmt.Errorf("resolve the Jujutsu working-copy parent: %w", err)
		}
		revision, _, _ = strings.Cut(strings.TrimSpace(string(parents.Stdout)), "\n")
		if strings.Trim(revision, "0") == "" {
			return nil, nil
		}
		if gitErr != nil {
			dir, err := xshell.RunInC(ctx, root, "jj", "--ignore-working-copy", "--no-pager", "git", "root")
			if err := xshell.Check(dir, err); err != nil {
				return nil, fmt.Errorf("locate the Jujutsu Git store: %w", err)
			}
			args = append([]string{"--git-dir=" + strings.TrimRight(string(dir.Stdout), "\r\n")}, args...)
		}
	} else if gitErr != nil {
		return nil, nil
	}

	return func(path string) ([]byte, bool, error) {
		object := revision + ":" + path
		res, err := xshell.RunStdinC(ctx, root, []byte(object+"\n"), "git", args...)
		if err := xshell.Check(res, err); err != nil {
			return nil, false, fmt.Errorf("read %s: %w", object, err)
		}
		header, data, ok := bytes.Cut(res.Stdout, []byte("\n"))
		switch string(header) {
		case "blob":
			return bytes.TrimSuffix(data, []byte("\n")), true, nil
		case object + " missing":
			return nil, false, nil
		}
		if !ok {
			return nil, false, fmt.Errorf("no Git object for %q", object)
		}
		return nil, false, fmt.Errorf("unexpected Git object type for %q: %s", object, header)
	}, nil
}

func (c *messageProseCheck) shell(source string) error {
	list, ok := parseShell(source)
	if !ok {
		return nil
	}
	return c.list(list)
}

func (c *messageProseCheck) list(list *shList) error {
	for _, pipeline := range list.pipelines {
		for _, command := range pipeline.cmds {
			if command.group != nil {
				if err := c.list(command.group); err != nil {
					return err
				}
			}
			if err := c.words(command.words); err != nil {
				return err
			}
			for _, word := range command.words {
				for _, part := range word.parts {
					if part.kind == partSubst {
						if err := c.shell(part.text); err != nil {
							return err
						}
					}
				}
			}
		}
	}
	return nil
}

func (c *messageProseCheck) words(words []shWord) error {
	if len(words) < 3 {
		return nil
	}
	program, literal := messageLiteral(words[0])
	if !literal || filepath.Base(program) != "jj" {
		return nil
	}
	verb := 1
	for ; verb < len(words); verb++ {
		option, ok := messageLiteral(words[verb])
		if !ok {
			return nil
		}
		if !strings.HasPrefix(option, "-") {
			break
		}
		name, _, attached := strings.Cut(option, "=")
		if !attached && jjValueFlags[name] {
			verb++
		}
	}
	if verb >= len(words) {
		return nil
	}
	switch words[verb].literalText() {
	case "commit", "ci", "describe", "desc", "squash":
	default:
		return nil
	}
	for i := verb + 1; i < len(words); i++ {
		arg, literal := messageLiteral(words[i])
		if !literal {
			continue
		}
		if arg == "--" {
			break
		}
		flag, message, attached := strings.Cut(arg, "=")
		if flag != "-m" && flag != "--message" {
			continue
		}
		if !attached {
			i++
			if i == len(words) {
				break
			}
			message, literal = messageLiteral(words[i])
		}
		if literal {
			if err := c.message(message); err != nil {
				return err
			}
		}
	}
	return nil
}

func messageLiteral(word shWord) (string, bool) {
	for _, part := range word.parts {
		if part.kind != partLiteral || !part.quoted && strings.ContainsAny(part.text, "*?[{~") {
			return "", false
		}
	}
	return word.literalText(), true
}
