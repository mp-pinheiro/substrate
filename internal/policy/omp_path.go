package policy

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

var (
	ompWriteURI      = lazyre.MustCompile(`(?i)^[a-z][a-z0-9+.-]*:/`)
	ompReadURI       = lazyre.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://`)
	ompScheme        = lazyre.MustCompile(`(?i)^[a-z][a-z0-9+.-]*:`)
	ompRegistered    = lazyre.MustCompile(`(?i)^(?:(?:skill|rule|memory|out|agent|history|session|proc|cfg|ssh|security|vault|issue|pr|mr|git|mcp|omp|help|attachment|conflict)://|local:/)`)
	ompEmbedded      = lazyre.MustCompile(`(?i)[/\\]local://(?:[^/]|$)`)
	windowsDrive     = lazyre.MustCompile(`^[A-Za-z]:[/\\]`)
	ompColonAlias    = lazyre.MustCompile(`^(?:[/\\~]|\.\.?[/\\]|[A-Za-z]:)`)
	ompOperandHeader = lazyre.MustCompile(`(?s)^\[(?:(.+)#[[:xdigit:]]{4}|([^#]+))\]$`)
)

func windowsAbsolute(path string) bool {
	return strings.HasPrefix(path, "/") || strings.HasPrefix(path, `\`) || windowsDrive.MatchString(path)
}

func ompRegisteredOperand(path string) bool {
	return ompRegistered.MatchString(path) || (!ompScheme.MatchString(path) || windowsDrive.MatchString(path)) && ompEmbedded.MatchString(path)
}

func isFileURL(path string) bool {
	return len(path) >= len("file://") && strings.EqualFold(path[:len("file://")], "file://")
}

func ompFileURLPath(name string) string {
	name = strings.TrimRightFunc(name, func(r rune) bool { return r <= ' ' })
	name = strings.Map(func(r rune) rune {
		switch r {
		case '\\':
			return '/'
		case '\t', '\r', '\n':
			return -1
		}
		return r
	}, name)
	path := FileURLPath(name)
	if !strings.Contains(path, "/.") {
		return path
	}
	parts := strings.Split(path, "/")
	resolved := parts[:1]
	for i, part := range parts[1:] {
		switch part {
		case "..":
			if len(resolved) > 1 {
				resolved = resolved[:len(resolved)-1]
			}
		case ".":
		default:
			resolved = append(resolved, part)
			continue
		}
		if i == len(parts)-2 {
			resolved = append(resolved, "")
		}
	}
	return strings.Join(resolved, "/")
}

func OMPLocalOperand(name string, write bool) string {
	if write {
		if header := ompOperandHeader.FindStringSubmatch(strings.TrimRightFunc(name, unicode.IsSpace)); header != nil {
			name = header[1] + header[2]
		}
		if trimmed := strings.TrimSpace(name); ompWriteURI.MatchString(trimmed) && !windowsAbsolute(trimmed) && !isFileURL(trimmed) {
			return ""
		}
	}
	if path, ok := strings.CutPrefix(name, ":"); ok && ompColonAlias.MatchString(path) {
		name = path
	}
	if path, ok := strings.CutPrefix(name, "@"); ok && (windowsAbsolute(path) || path == "~" || strings.HasPrefix(path, "~/") || ompRegisteredOperand(path)) {
		name = path
	}
	name = strings.Map(func(ch rune) rune {
		if ch == '\u00a0' || ch >= '\u2000' && ch <= '\u200a' || ch == '\u202f' || ch == '\u205f' || ch == '\u3000' {
			return ' '
		}
		return ch
	}, name)
	if isFileURL(name) {
		name = ompFileURLPath(name)
	} else if ompRegisteredOperand(name) || !write && ompReadURI.MatchString(name) && !windowsAbsolute(name) {
		return ""
	}
	if strings.HasPrefix(name, "~") {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		if strings.HasPrefix(name, "~/") || strings.HasPrefix(name, `~\`) {
			name = home + name[1:]
		} else {
			name = filepath.Join(home, name[1:])
		}
	}
	if os.Getenv("WSL_INTEROP") != "" || os.Getenv("WSL_DISTRO_NAME") != "" {
		drive := strings.TrimSpace(name)
		if windowsDrive.MatchString(drive) {
			tail := filepath.Clean("/" + strings.ReplaceAll(drive[3:], "\\", "/"))
			name = filepath.Join("/mnt", strings.ToLower(drive[:1]), tail)
		}
	}
	return name
}

func ompEditTargetPath(cwd, name string) string {
	path, _ := readlinkF(ResolveOMPWritePath(cwd, OMPLocalOperand(name, true)))
	return path
}

func ResolveOMPWritePath(cwd, name string) string {
	if filepath.IsAbs(name) && strings.Contains(name, "/../") {
		if cut := strings.LastIndexByte(name, '/'); cut > 0 {
			if parent, ok := readlinkF(name[:cut]); ok {
				return filepath.Join(parent, name[cut+1:])
			}
		}
	}
	return resolveRebuildPath(cwd, name)
}
