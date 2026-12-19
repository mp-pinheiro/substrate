package policy

import (
	"path/filepath"
	"strings"
)

var gitCommitValueFlags = wordSet("--author --cleanup --date --file --fixup --pathspec-from-file --reedit-message --reuse-message --squash --template --trailer")
var gitMergeValueFlags = wordSet("--cleanup --file --into-name --strategy --strategy-option")
var jjCommitValueFlags = wordSet("--tool --revision --onto --destination --insert-after --after --insert-before --before --from --into --to --name --sparse-patterns --author --author-timestamp")

func LiteralCommitMessages(command string) []string {
	return appendShellMessages(nil, command)
}

func appendShellMessages(messages []string, source string) []string {
	list, ok := parseShell(source)
	if !ok {
		return messages
	}
	return appendListMessages(messages, list)
}

func appendListMessages(messages []string, list *shList) []string {
	for _, pipeline := range list.pipelines {
		for _, command := range pipeline.cmds {
			if command.group != nil {
				messages = appendListMessages(messages, command.group)
			}
			messages = appendArgvMessages(messages, command.words)
			for _, word := range command.words {
				for _, part := range word.parts {
					if part.kind == partSubst {
						messages = appendShellMessages(messages, part.text)
					}
				}
			}
		}
	}
	return messages
}

func appendArgvMessages(messages []string, words []shWord) []string {
	if len(words) < 3 {
		return messages
	}
	program, literal := commitWordPrefix(words[0])
	if !literal {
		return messages
	}
	return appendVCSMessages(messages, filepath.Base(program), len(words)-1, func(i int) shWord { return words[i+1] })
}

func appendVCSMessages(messages []string, program string, n int, word func(int) shWord) []string {
	globalValues, longValues := gitValueFlags(), gitCommitValueFlags()
	isJJ := program == "jj"
	if isJJ {
		globalValues, longValues = jjValueFlags(), jjCommitValueFlags()
	} else if program != "git" {
		return messages
	}

	verb, i := nextMessageVerb(0, n, word, globalValues)

	shortValues, shortOptional, shortBooleans := "mFCct", "Su", "aepiosnvqzh"
	longMessage := true
	if isJJ {
		shortValues, shortOptional, shortBooleans = "mR", "", "ih"
		switch verb {
		case "commit", "ci":
		case "describe", "desc", "metaedit":
			shortValues += "r"
		case "new":
			shortValues += "orAB"
		case "workspace":
			var subcommand string
			subcommand, i = nextMessageVerb(i+1, n, word, globalValues)
			if subcommand != "add" {
				return messages
			}
			shortValues += "r"
		case "split":
			shortValues += "rodAB"
			shortBooleans += "p"
		case "squash":
			shortValues += "rftodAB"
			shortBooleans += "uk"
		default:
			return messages
		}
	} else {
		switch verb {
		case "commit":
		case "merge":
			longValues = gitMergeValueFlags()
			shortValues, shortOptional, shortBooleans = "mFsX", "S", "enqvh"
		case "commit-tree":
			longValues, longMessage = nil, false
			shortValues, shortOptional, shortBooleans = "mpF", "S", ""
		default:
			return messages
		}
	}

	for i++; i < n; i++ {
		arg, literal := commitWordPrefix(word(i))
		if literal && arg == "--" {
			break
		}
		var value string
		var message, valueOption, attached bool
		switch {
		case strings.HasPrefix(arg, "--"):
			var name string
			name, value, attached = strings.Cut(arg, "=")
			message = longMessage && (name == "--message" || !isJJ && len(name) >= 3 && strings.HasPrefix("--message", name))
			valueOption = message || longValues[name] || isJJ && globalValues[name]
		case strings.HasPrefix(arg, "-"):
			for j := 1; j < len(arg); j++ {
				flag := arg[j]
				if strings.IndexByte(shortValues, flag) >= 0 {
					message, valueOption, attached = flag == 'm', true, j+1 < len(arg)
					value = arg[j+1:]
					if isJJ {
						value = strings.TrimPrefix(value, "=")
					}
					break
				}
				if strings.IndexByte(shortOptional, flag) >= 0 || strings.IndexByte(shortBooleans, flag) < 0 {
					break
				}
			}
		}
		if !valueOption || !literal {
			continue
		}
		if !attached {
			i++
			if i == n {
				break
			}
			value, literal = commitWordPrefix(word(i))
		}
		if message && literal {
			messages = append(messages, value)
		}
	}
	return messages
}

func nextMessageVerb(i, n int, word func(int) shWord, valueFlags map[string]bool) (string, int) {
	for ; i < n; i++ {
		arg, literal := commitWordPrefix(word(i))
		if literal && (arg == "--" || arg == "-") {
			break
		}
		if !strings.HasPrefix(arg, "-") {
			if literal {
				return arg, i
			}
			break
		}
		name, _, attached := strings.Cut(arg, "=")
		if !attached && literal && valueFlags[name] {
			i++
		}
	}
	return "", n
}

func commitWordPrefix(word shWord) (string, bool) {
	var prefix strings.Builder
	for i, part := range word.parts {
		if part.kind != partLiteral {
			return prefix.String(), false
		}
		if !part.quoted {
			if i == 0 && strings.HasPrefix(part.text, "~") {
				return "", false
			}
			if end := strings.IndexAny(part.text, "*?[{"); end >= 0 {
				if i == 0 {
					return part.text[:end], false
				}
				prefix.WriteString(part.text[:end])
				return prefix.String(), false
			}
		}
		if len(word.parts) == 1 {
			return part.text, true
		}
		prefix.WriteString(part.text)
	}
	return prefix.String(), true
}
