package completion

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func source(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func matches(t *testing.T, text, expr string) []string {
	t.Helper()
	var found []string
	for _, match := range regexp.MustCompile(expr).FindAllStringSubmatch(text, -1) {
		found = append(found, strings.Split(match[1], "|")...)
	}
	if len(found) == 0 {
		t.Fatalf("%s matches nothing; the parser it reads has changed shape", expr)
	}
	slices.Sort(found)
	return slices.Compact(found)
}

func TestCommandsMatchTheDispatch(t *testing.T) {
	_, dispatch, found := strings.Cut(source(t, "../../bin/substrate"), "\ncase \"${1:-}\" in\n")
	if !found {
		t.Fatal("bin/substrate has no command dispatch")
	}
	want := slices.DeleteFunc(matches(t, dispatch, `(?m)^    ([a-z_|]+)\)`), func(name string) bool { return name == "__complete" })
	var got []string
	for _, c := range commands {
		got = append(got, c.name)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("completion offers %v\nbin/substrate runs %v", got, want)
	}
}

func TestFlagsMatchTheParsers(t *testing.T) {
	const literal = `(?:case |== |!= |HasPrefix\([a-z]+(?:\[[a-z0-9]+\])?, )"(--[a-z0-9-]+=?)"`
	cases := []struct {
		command   string
		parser    string
		unoffered []string
		elsewhere []string
	}{
		{"bootstrap", "../maintenance/args.go", []string{"--accept-regression", "--apply", "--json"}, nil},
		{"init", "../maintenance/args.go", []string{"--accept-regression", "--apply", "--json"}, nil},
		{"update", "../maintenance/args.go", []string{"--accept-regression", "--json", "--profile", "--vcs"}, nil},
		{"upgrade", "../upgrade/upgrade.go", nil, nil},
		{"checkpoint", "../transaction/checkpoint.go", []string{"--accept-regression"}, nil},
		{"restructure", "../transaction/restructure.go", nil, nil},
		{"gate", "../gate/preflight.go", []string{"--list-checks"}, nil},
		{"blocked", "../lifecycle/blocked.go", nil, []string{"--session"}},
		{"comments", "../debt/debt.go", nil, nil},
	}
	for _, c := range cases {
		want := slices.DeleteFunc(matches(t, source(t, c.parser), literal), func(name string) bool { return slices.Contains(c.unoffered, name) })
		want = append(want, c.elsewhere...)
		slices.Sort(want)
		node, _ := command{commands: commands}.command(c.command)
		var got []string
		for _, f := range node.flags {
			got = append(got, f.name)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("substrate %s completes %v\n%s takes %v", c.command, got, c.parser, want)
		}
	}
}

func TestWorkspaceFlagsMatchTheParser(t *testing.T) {
	node, _ := command{commands: commands}.command("workspace")
	var got []string
	for _, sub := range node.commands {
		for _, f := range sub.flags {
			got = append(got, strings.TrimPrefix(f.name, "--"))
		}
	}
	slices.Sort(got)
	got = slices.Compact(got)
	want := matches(t, source(t, "../workspace/command.go"), `flags\.(?:String|Bool)Var\([^,]+, "([a-z]+)"`)
	if !slices.Equal(got, want) {
		t.Errorf("substrate workspace completes %v, its parser takes %v", got, want)
	}
}

func TestSuggest(t *testing.T) {
	p := place{repo: t.TempDir(), kit: t.TempDir()}
	for _, name := range []string{"go", "shell"} {
		dir := filepath.Join(p.kit, "profiles", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "profile.json"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(p.repo, "substrate-baseline.json"), []byte(`{"metrics":{"dup_pct":1.5,"prose:a.md":2}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		line  string
		want  string
		files bool
	}{
		{"init --profile ", "go shell", false},
		{"init --profile go,", "go,shell", false},
		{"checkpoint --accept-regression=dup_pct", "--accept-regression=dup_pct --accept-regression=prose:a.md", false},
		{"checkpoint --accept-regression=dup_pct,", "--accept-regression=dup_pct,prose:a.md", false},
		{"checkpoint --message ", "", false},
		{"checkpoint --path ", "", true},
		{"checkpoint --path a --path b --json --message x --session y --accept-regression=dup_pct --reason z -", "--path", false},
		{"gate --deep ", "--no-cache --print-key", false},
		{"gate --json --deep", "--deep --tighten --update-baseline --accept-regression --accept-regression= --reason=", false},
		{"baseline ", "resolve --update --accept-regression --accept-regression= --reason", false},
		{"baseline r", "resolve", false},
		{"workspace new ", "", false},
		{"workspace new x ", "--from --bookmark --json", false},
		{"comments ", "", true},
		{"comments a.md ", "", true},
		{"comments -", "--summary", false},
		{"completion ", "bash zsh fish", false},
		{"upgrade 1.2.3 --ch", "--check --repo-only --accept-baseline --accept-regression= --reason", false},
		{"doctor ", "", false},
		{"nosuch ", "", false},
		{"nosuch gate ", "", false},
	}
	for _, c := range cases {
		words := strings.Split(c.line, " ")
		items, files := suggest(p, words[:len(words)-1], words[len(words)-1])
		var got []string
		for _, it := range items {
			got = append(got, it.value)
		}
		if strings.Join(got, " ") != c.want || files != c.files {
			t.Errorf("%q suggests %q (files %v), want %q (files %v)", c.line, got, files, c.want, c.files)
		}
	}
}
