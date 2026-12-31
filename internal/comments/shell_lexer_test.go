package comments

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestHeredocsHideNoLaterComments(t *testing.T) {
	note := fixtureHash + " The registry owns the value.\n"
	body := fixtureHash + " Body text, isn't a comment\n"
	nested := "y=\"$(echo \"it's\")\"\n"
	type sample struct {
		name, source string
		want         []int
	}
	for files, samples := range map[string][]sample{
		"sample.sh sample.zsh": {
			{"redirect", "cat <<EOF>out\n" + body + "EOF\n" + note, []int{4}},
			{"semicolon", "cat <<EOF; true\n" + body + "EOF\n" + note, []int{4}},
			{"pipe", "cat <<EOF|cat\n" + body + "EOF\n" + note, []int{4}},
			{"pipe into a loop", "cat <<EOF | while read -r x; do\n" + body + "EOF\n:\ndone\n" + note, []int{6}},
			{"pipe at the end of the line", "cat <<EOF |\n" + body + "EOF\ncat\n" + note, []int{5}},
			{"and", "cat <<EOF&&true\n" + body + "EOF\n" + note, []int{4}},
			{"parenthesis", "(cat <<EOF)\n" + body + "EOF\n" + note, []int{4}},
			{"two on one line", "cat <<A<<B\n" + body + "A\n" + body + "B\n" + note, []int{6}},
			{"two with a space", "cat <<A <<B\n" + body + "A\n" + body + "B\n" + note, []int{6}},
			{"quotes at the end", "cat <<E\"OF\"\n" + body + "EOF\n" + note, []int{4}},
			{"quotes at the start", "cat <<'E'OF\nEarly text\n" + body + "EOF\n" + note, []int{5}},
			{"two quoted parts", "cat <<'E'\"O\"F>out\n" + body + "EOF\n" + note, []int{4}},
			{"dollar quotes", "cat <<$'EOF'\n" + body + "EOF\n" + note, []int{4}},
			{"escape in dollar quotes", "cat <<$'E\\x4fF'\n" + body + "EOF\n" + note, []int{4}},
			{"backslash in quotes", "cat <<'E\\OF'\n" + body + "E\\OF\n" + note, []int{4}},
			{"escaped quote", "cat <<\"E\\\"F\">out\n" + body + "E\"F\n" + note, []int{4}},
			{"continued delimiter", "cat <<EO\\\nF\n" + body + "EOF\n" + note, []int{5}},
			{"letters outside ASCII", "cat <<'F\u00cdM'\n" + body + "F\u00cdM\n" + note, []int{4}},
			{"long delimiter", "cat <<" + strings.Repeat("E", 1100) + "\n" + body + strings.Repeat("E", 1100) + "\n" + note, []int{4}},
			{"empty delimiter", "cat <<''\n" + body + "\n" + note, []int{4}},
			{"tabs", "cat <<-EOF>out\n\t" + body + "\tEOF\n" + note, []int{4}},
			{"carriage returns", "cat <<EOF;\r\n" + strings.TrimSuffix(body, "\n") + "\r\nEOF\r\n" + note, []int{4}},
			{"longer word in the body", "cat <<END\nENDPOINT=x\n" + body + "END\n" + note, []int{5}},
			{"spaces before the delimiter", "cat <<END\n  END\n" + body + "END\n" + note, []int{5}},
			{"spaces with a dash", "cat <<-END\n  END\n" + body + "\tEND\n" + note, []int{5}},
			{"text after the delimiter", "cat <<END\nEND of it\n" + body + "END\n" + note, []int{5}},
			{"parenthesis after the delimiter", "cat <<END;\nEND)\n" + body + "END\n" + note, []int{5}},
			{"backslash alone in the body", "cat <<'EOF'\n\\\n" + body + "EOF\n" + note, []int{5}},
			{"backslash before the delimiter", "cat <<'EOF'\n" + body + "x \\\nEOF\n" + note, []int{5}},
			{"continued body line", "cat <<EOF\nx \\\nEOF\n" + body + "EOF\n" + note, []int{6}},
			{"closed before a backquote", "x=`cat <<EOF;\n" + body + "EOF` " + note + note, []int{3, 4}},
			{"comment in backquotes", "cat <<EOF;\nEOF\nx=`true \\$y \\$y\n" + note + "`\n" + note, []int{4, 6}},
			{"quotes in backquotes", "cat <<EOF;\nEOF\nx=\"`sed \\\"s/ #.*//\\\" f`\"\n" + note, []int{4}},
			{"comment in the body", "cat <<EOF\n$(true " + note + ")\nEOF\n" + note, []int{2, 5}},
			{"quoted body", "cat <<'EOF'\n$(true " + note + ")\nEOF\n" + note, []int{5}},
			{"mentioned in a comment", fixtureHash + " cat <<EOF; is misread\ncat <<EOF\n" + body + "EOF\n" + nested + note, []int{1, 6}},
			{"mentioned in a string", "echo 'cat <<EOF;'\ncat <<EOF\n" + body + "EOF\n" + nested + note, []int{6}},
			{"plain", "cat <<EOF >out\n" + body + "EOF\n" + note, []int{4}},
			{"here-string", "cat <<<EOF;\n" + note + "EOF\n" + note, []int{2, 4}},
			{"shift", "echo $((1<<2))\n" + note + "2\n" + note, []int{2, 4}},
			{"case in a substitution", "cat <<EOF;\nEOF\nx=\"$(case a in a) echo \"it's\";; esac " + note + ")\"\n" + note, []int{3, 5}},
			{"empty case in a substitution", "cat <<EOF;\nEOF\nx=\"$(case a in esac) \"\n" + note, []int{4}},
			{"ignore comment", fixtureHash + " " + ignoreDirective + "\n\ncat <<EOF;\n" + body + "EOF\n" + note, []int{1, 6}},
		},
		"sample.sh": {
			{"dollar double quotes", "cat <<$\"EOF\"\n" + body + "EOF\n" + note, []int{4}},
			{"closed before a parenthesis", "x=$(cat <<EOF;\n" + body + "EOF) " + note + note, []int{3, 4}},
			{"substitution as the delimiter", "cat <<$(a b)\n" + body + "$(a b)\n" + note, []int{4}},
			{"regular expression", "cat <<EOF;\nEOF\n[[ $x =~ ^(#|a)# ]] " + note, []int{3}},
			{"extended pattern", "shopt -s extglob\ncat <<EOF>out\n" + body + "EOF\necho +(#|a)\n" + note, []int{6}},
			{"function name with a plus", "log+() { :; }\ncat <<EOF>out\n" + body + "EOF\n" + note, []int{5}},
			{"shift in an array subscript", "x=([1<<0]=a [1<<1]=b)\n" + note, []int{2}},
			{"space in an array subscript", "cat <<EOF;\nEOF\nx=([a #b]=c)\n" + note, []int{4}},
			{"brackets in an array", "cat <<EOF;\nEOF\nx=([a #b]* " + note + ")\n" + note, []int{3, 5}},
		},
		"sample.zsh .zprofile": {
			{"glob flags", "cat <<EOF;\nEOF\nprint (#i)a*\n" + note, []int{4}},
			{"apostrophe in a default", "echo \"${1:-don't know}, can't\"\n" + note, []int{2}},
		},
	} {
		for _, tc := range samples {
			t.Run(tc.name, func(t *testing.T) {
				scanner, lm, root := profileScanner(t, "shell")
				scanner.cfg.Comment.Policy = config.PolicyDirectives
				for _, file := range strings.Fields(files) {
					got := scanCommentFixture(t, scanner, lm, file, tc.source)
					if got.Malformed {
						t.Errorf("%s was marked malformed", file)
					}
					assertAuthoredLines(t, got, tc.want...)
					path := filepath.Join(root, file)
					if err := os.WriteFile(path, []byte(tc.source), 0o600); err != nil {
						t.Fatal(err)
					}
					findings, err := scanner.ScanFiles(context.Background(), lm, []string{path})
					if err != nil {
						t.Fatal(err)
					}
					assertAuthoredLines(t, FileScan{Findings: findings}, tc.want...)
				}
			})
		}
	}
}

func TestShellLexerStaysFastOnUnclosedConstructs(t *testing.T) {
	source := "cat <<EOF\nEOF\n" + strings.Repeat("(("+fixtureHash+"${\n))\n", 30000)
	start := time.Now()
	lexShellComments("sample.sh", source, config.LangEntry{Mode: "ast", ASTLang: "bash"})
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("%d KB took %s", len(source)/1024, elapsed)
	}
}

func TestShellSyntaxErrorsStayMalformed(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "shell")
	for _, source := range []string{
		"cat <<EOF;\nnever closed\n",
		"cat <<EOF;\nEOF\nif (\n",
		"cat <<EOF;\nEOF\necho \"open\n",
		"cat <<EOF;\nEOF\necho `open\n",
		"cat <<EOF;\nEOF\necho `echo \"open " + fixtureHash + "`\n",
		"cat <<EOF\nEOF\nif true; then\n  echo a\n",
		"cat <<EOF\nEOF\nwhile true; do\n  echo a\n",
		"cat <<EOF\nEOF\ncase a in\n",
	} {
		if got := scanCommentFixture(t, scanner, lm, "sample.sh", source); !got.Malformed {
			t.Errorf("%q was not marked malformed", source)
		}
	}
}

func TestScanReadsFilesTheDetectorSkips(t *testing.T) {
	scanner, lm, root := profileScanner(t, "typescript")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	ignore, note := fixtureSlash+"/ "+ignoreDirective+"\n\n", fixtureSlash+"/ The registry owns the value."
	source := ignore + strings.Repeat("v = 1 + 1 + 1 + 1;\n", skippedASTLines-2) + note
	want := []int{1, skippedASTLines + 1}
	if len(source) <= skippedASTBytes {
		t.Fatalf("the fixture has %d bytes, which ast-grep does not skip", len(source))
	}
	small, large := filepath.Join(root, "small.ts"), filepath.Join(root, "large.ts")
	for path, text := range map[string]string{small: note, large: source} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	findings, err := scanner.ScanFiles(context.Background(), lm, []string{small, large})
	if err != nil {
		t.Fatal(err)
	}
	lines := map[string][]int{}
	for _, f := range findings {
		lines[f.Name] = append(lines[f.Name], f.Line)
	}
	if !slices.Equal(lines[small], []int{1}) || !slices.Equal(lines[large], want) {
		t.Errorf("findings by file = %v", lines)
	}
}
