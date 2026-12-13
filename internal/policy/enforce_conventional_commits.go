package policy

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/kitver"
	"github.com/mp-pinheiro/substrate/internal/prose"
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
	if kitver.Major(repoRoot) >= 1 && !commitMessageCI() {
		if err := checkShellMessages(repoRoot, cmd); err != nil {
			return block(err.Error() + "\n")
		}
	}
	return allow()
}

func CheckCommitMessageProse(root, message string) error {
	if message == "" || commitMessageCI() || kitver.Major(root) < 1 {
		return nil
	}
	cfg, err := config.LoadConfig(filepath.Join(root, "substrate.json"))
	if err != nil {
		return fmt.Errorf("load substrate.json: %w", err)
	}
	if err := cfg.PolicyErr(); err != nil {
		return fmt.Errorf("substrate.json: %w", err)
	}
	var blocked []string
	for _, finding := range prose.CheckText("", message, prose.CommitMessage, cfg) {
		if finding.Mode == config.ModeBlock {
			_, detail, _ := strings.Cut(finding.String(), ": ")
			blocked = append(blocked, detail)
		}
	}
	if len(blocked) == 0 {
		return nil
	}
	return errors.New("Rewrite the commit message in plain language.\n" + strings.Join(blocked, "\n"))
}

func commitMessageCI() bool {
	return os.Getenv("CI") != "" || os.Getenv("GITHUB_EVENT_NAME") != "" && os.Getenv("GITHUB_EVENT_PATH") != ""
}

func checkShellMessages(root, source string) error {
	list, ok := parseShell(source)
	if !ok {
		return nil
	}
	return checkMessageList(root, list)
}

func checkMessageList(root string, list *shList) error {
	for _, pipeline := range list.pipelines {
		for _, command := range pipeline.cmds {
			if command.group != nil {
				if err := checkMessageList(root, command.group); err != nil {
					return err
				}
			}
			if err := checkMessageWords(root, command.words); err != nil {
				return err
			}
			for _, word := range command.words {
				for _, part := range word.parts {
					if part.kind == partSubst {
						if err := checkShellMessages(root, part.text); err != nil {
							return err
						}
					}
				}
			}
		}
	}
	return nil
}

func checkMessageWords(root string, words []shWord) error {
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
			if err := CheckCommitMessageProse(root, message); err != nil {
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
