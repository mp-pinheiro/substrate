package comments

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	ignoreDirective = "ast-grep-ignore"
	skippedASTBytes = 3_000_000
	skippedASTLines = 200_000
)

type astStage struct {
	files  []string
	staged map[string]stagedASTFile
	piped  map[string]bool
}

type stagedASTFile struct {
	path, original string
}

type ignoringFile struct {
	index int
	data  []byte
}

type stageDir struct {
	path string
}

func (d *stageDir) join(name string) (string, error) {
	if d.path == "" {
		path, err := os.MkdirTemp("", "substrate-comments-")
		if err != nil {
			return "", fmt.Errorf("comments: create ast-grep tmp dir: %w", err)
		}
		d.path = path
	}
	return filepath.Join(d.path, name), nil
}

func (d *stageDir) remove() {
	if d.path != "" {
		_ = os.RemoveAll(d.path)
	}
}

func (s *Scanner) stageASTFiles(ctx context.Context, tmpdir *stageDir, lang string, files []string) (astStage, error) {
	if s.Scoped {
		return s.stageScopedASTFiles(ctx, tmpdir, lang, files)
	}
	stage := astStage{files: make([]string, 0, len(files)), staged: map[string]stagedASTFile{}}
	cext := canonicalExt(lang)
	for _, f := range files {
		if strings.Contains(filepath.Base(f), ".") {
			stage.files = append(stage.files, f)
			continue
		}
		t, err := tmpdir.join(strings.ReplaceAll(f, "/", "_") + cext)
		if err != nil {
			return stage, err
		}
		if err := copyFile(f, t); err != nil {
			return stage, infraErrf("comment gate: tmp copy failed for %s: %w", f, err)
		}
		stage.staged[t] = stagedASTFile{path: f}
		stage.files = append(stage.files, t)
	}
	return stage, nil
}

func (s *Scanner) stageScopedASTFiles(ctx context.Context, tmpdir *stageDir, lang string, files []string) (astStage, error) {
	stage := astStage{files: make([]string, 0, len(files)), staged: map[string]stagedASTFile{}, piped: map[string]bool{}}
	exts := astExtensions(lang)
	if exts == "" {
		return stage, infraErrf("comment gate: no ast-grep extension for language %q", lang)
	}
	canonical, _, _ := strings.Cut(exts, " ")
	var ignoring []ignoringFile
	for i, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			return stage, infraErrf("comment gate: read AST source %s: %w", path, err)
		}
		var original string
		if !utf8.Valid(data) {
			original = string(data)
			for j := 0; j < len(data); {
				r, n := utf8.DecodeRune(data[j:])
				if r == utf8.RuneError && n == 1 {
					data[j] = 'x'
				}
				j += n
			}
		}
		source := path
		if original != "" || !astExtensionMatches(path, exts) {
			source, err = tmpdir.join(strconv.Itoa(i) + canonical)
			if err != nil {
				return stage, err
			}
			if err := os.WriteFile(source, data, 0o600); err != nil {
				return stage, infraErrf("comment gate: tmp copy failed for %s: %w", path, err)
			}
			stage.staged[source] = stagedASTFile{path: path, original: original}
		}
		if len(data) > skippedASTBytes && bytes.Count(data, []byte{'\n'}) >= skippedASTLines {
			stage.piped[source] = true
		}
		if bytes.Contains(data, []byte(ignoreDirective)) {
			ignoring = append(ignoring, ignoringFile{index: len(stage.files), data: data})
		}
		stage.files = append(stage.files, source)
	}
	if len(ignoring) != 0 {
		if err := s.disarmIgnoreComments(ctx, tmpdir, lang, canonical, ignoring, stage); err != nil {
			return stage, err
		}
	}
	return stage, nil
}

func (s *Scanner) disarmIgnoreComments(ctx context.Context, tmpdir *stageDir, lang, ext string, files []ignoringFile, stage astStage) error {
	comments := make(map[string][]sgMatch, len(files))
	marked := astStage{piped: stage.piped}
	for _, file := range files {
		source := stage.files[file.index]
		comments[source] = nil
		marked.files = append(marked.files, source)
	}
	matches, err := s.astGrep(ctx, lang, 1, []string{"run", "--config", os.DevNull, "--lang", lang, "--kind", commentKinds(lang), "--json=compact"}, marked)
	if err != nil {
		return err
	}
	for _, match := range matches {
		if _, ok := comments[match.File]; !ok {
			return infraErrf("comment gate: ast-grep reported a file it was not given: %s", match.File)
		}
		comments[match.File] = append(comments[match.File], match)
	}
	for _, file := range files {
		source := stage.files[file.index]
		original := string(file.data)
		if err := validateASTSource(source, original, comments[source]); err != nil {
			return err
		}
		if !disarmDirectives(file.data, comments[source]) {
			continue
		}
		dest, err := tmpdir.join("ignore-" + strconv.Itoa(file.index) + ext)
		if err != nil {
			return err
		}
		if err := os.WriteFile(dest, file.data, 0o600); err != nil {
			return infraErrf("comment gate: tmp copy failed for %s: %w", source, err)
		}
		entry, ok := stage.staged[source]
		if !ok {
			entry.path = source
		}
		if entry.original == "" {
			entry.original = original
		}
		stage.staged[dest] = entry
		stage.files[file.index] = dest
		if stage.piped[source] {
			stage.piped[dest] = true
		}
	}
	return nil
}

func disarmDirectives(data []byte, comments []sgMatch) bool {
	disarmed := false
	for _, comment := range comments {
		text := data[comment.Range.Bytes.Start:comment.Range.Bytes.End]
		for {
			_, rest, found := bytes.Cut(text, []byte(ignoreDirective))
			if !found {
				break
			}
			text[len(text)-len(rest)-1] = 'x'
			text = rest
			disarmed = true
		}
	}
	return disarmed
}

func commentKinds(lang string) string {
	switch strings.ToLower(lang) {
	case "javascript", "js", "jsx", "typescript", "ts", "tsx":
		return "comment, html_comment"
	case "css":
		return "comment, js_comment"
	case "dart", "scala":
		return "comment, block_comment"
	case "swift":
		return "comment, multiline_comment"
	default:
		return "comment"
	}
}

func canonicalExt(lang string) string {
	switch lang {
	case "bash":
		return ".sh"
	case "typescript":
		return ".ts"
	case "javascript":
		return ".js"
	case "go":
		return ".go"
	case "lua":
		return ".lua"
	case "python":
		return ".py"
	case "cpp":
		return ".cpp"
	case "yaml":
		return ".yml"
	default:
		return ".txt"
	}
}

func astExtensionMatches(path, exts string) bool {
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	if ext == "" || ext == base {
		return false
	}
	for exts != "" {
		var match string
		match, exts, _ = strings.Cut(exts, " ")
		if ext == match {
			return true
		}
	}
	return false
}

func astExtensions(lang string) string {
	switch strings.ToLower(lang) {
	case "bash":
		return ".sh .bash .bats .cgi .command .env .fcgi .ksh .tmux .tool .zsh"
	case "c":
		return ".c .h"
	case "cc", "c++", "cpp", "cxx":
		return ".cpp .cc .hpp .c++ .hh .cxx .cu .ino"
	case "cs", "csharp":
		return ".cs"
	case "css":
		return ".css .scss"
	case "dart":
		return ".dart"
	case "ex", "elixir":
		return ".ex .exs"
	case "go", "golang":
		return ".go"
	case "hs", "haskell":
		return ".hs"
	case "hcl":
		return ".hcl"
	case "html":
		return ".html .htm .xhtml"
	case "java":
		return ".java"
	case "javascript", "js", "jsx":
		return ".js .cjs .mjs .jsx"
	case "json":
		return ".json"
	case "kotlin", "kt":
		return ".kt .ktm .kts"
	case "lua":
		return ".lua"
	case "markdown", "md":
		return ".md .markdown"
	case "nix":
		return ".nix"
	case "php":
		return ".php"
	case "py", "python":
		return ".py .py3 .pyi .bzl"
	case "rb", "ruby":
		return ".rb .rbw .gemspec"
	case "rs", "rust":
		return ".rs"
	case "scala":
		return ".scala .sc .sbt"
	case "sol", "solidity":
		return ".sol"
	case "swift":
		return ".swift"
	case "ts", "typescript":
		return ".ts .cts .mts"
	case "tsx":
		return ".tsx"
	case "yaml", "yml":
		return ".yml .yaml"
	default:
		return ""
	}
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("comments: read %s: %w", src, err)
	}
	mode := fs.FileMode(0o644)
	if info, statErr := os.Stat(src); statErr == nil {
		mode = info.Mode().Perm()
	}
	if err := os.WriteFile(dst, data, mode); err != nil {
		return fmt.Errorf("comments: write %s: %w", dst, err)
	}
	return nil
}
