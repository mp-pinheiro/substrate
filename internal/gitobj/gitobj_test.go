package gitobj

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/vcs/vcstest"
)

func git(t *testing.T, dir string, args ...string) []byte {
	t.Helper()
	return vcstest.Git(t, dir, args...)
}

func clearEnv(t *testing.T) {
	t.Helper()
	for _, name := range unsupportedEnv {
		t.Setenv(name, "x")
		_ = os.Unsetenv(name)
	}
}

var deferred = map[string]bool{"dir": true, "dir/sub": true, "a.txt/x": true, "dir/b.txt/x": true}

func irregular(root, commit, path string) bool {
	out, err := exec.Command("git", "-C", root, "ls-tree", commit, "--", path).Output()
	mode, _, _ := strings.Cut(string(out), " ")
	return err == nil && mode != "100644" && mode != "100755"
}

func compare(t *testing.T, repo *Repo, root string, commit string, paths []string) int {
	t.Helper()
	found := 0
	for _, path := range paths {
		want, err := exec.Command("git", "-C", root, "cat-file", "blob", commit+":"+path).Output()
		data, status := repo.BlobAt(commit, path)
		switch {
		case status == Unsupported && (deferred[path] || irregular(root, commit, path)):
		case status == Unsupported:
			t.Errorf("%s:%s unexpectedly unsupported", commit, path)
		case status == Found && err == nil && bytes.Equal(data, want):
			found++
		case status == Absent && err != nil:
		default:
			t.Errorf("%s:%s status=%d err=%v mismatch", commit, path, status, err)
		}
	}
	return found
}

func buildHistory(t *testing.T, root string) (commits, paths []string) {
	t.Helper()
	git(t, root, "init", "-q", "-b", "main")
	body := strings.Repeat("line of shared prose that deltas well\n", 400)
	for i := 0; i < 12; i++ {
		for _, file := range []string{"a.txt", "dir/b.txt", "dir/sub/c.txt", "substrate.json", ".substrate/langmap.json"} {
			path := filepath.Join(root, file)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			content := fmt.Sprintf("%srev %d %s\n", body, i, file)
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		git(t, root, "add", "-A")
		git(t, root, "commit", "-q", "-m", fmt.Sprintf("c%d", i))
		commits = append(commits, strings.TrimSpace(string(git(t, root, "rev-parse", "HEAD"))))
	}
	return commits, []string{"a.txt", "dir/b.txt", "dir/sub/c.txt", "substrate.json", ".substrate/langmap.json", "missing.txt", "dir/missing", "dir/b.txt/x", "a.txt/x", "dir", "dir/sub"}
}

func TestBlobAtMatchesGit(t *testing.T) {
	clearEnv(t)
	root := t.TempDir()
	commits, paths := buildHistory(t, root)
	layouts := []struct {
		name  string
		setup func()
	}{
		{"loose", func() {}},
		{"gc offset deltas", func() { git(t, root, "gc", "-q", "--aggressive", "--prune=now") }},
		{"reference deltas", func() {
			git(t, root, "config", "repack.useDeltaBaseOffset", "false")
			git(t, root, "repack", "-q", "-a", "-d", "-f", "--window=50", "--depth=50")
		}},
		{"many packs", func() {
			git(t, root, "repack", "-q", "-a", "-d")
			if err := os.WriteFile(filepath.Join(root, "late.txt"), []byte("late\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			git(t, root, "add", "late.txt")
			git(t, root, "commit", "-q", "-m", "late")
			git(t, root, "repack", "-q", "-d")
		}},
	}
	for _, layout := range layouts {
		layout.setup()
		repo, ok := Open(root)
		if !ok {
			t.Fatalf("%s: repository must be supported", layout.name)
		}
		found := 0
		for _, commit := range commits {
			found += compare(t, repo, root, commit, paths)
		}
		if found != 5*len(commits) {
			t.Fatalf("%s: found %d blobs, want %d", layout.name, found, 5*len(commits))
		}
		data, status := repo.HeadBlob("substrate.json")
		want := git(t, root, "cat-file", "blob", "HEAD:substrate.json")
		if status != Found || !bytes.Equal(data, want) {
			t.Fatalf("%s: HEAD blob differs, status %d", layout.name, status)
		}
	}
	git(t, root, "pack-refs", "--all", "--prune")
	repo, _ := Open(root)
	if _, status := repo.HeadBlob("substrate.json"); status != Found {
		t.Fatalf("packed refs HEAD: status %d", status)
	}
}

func TestOpenDeclinesUnsupportedLayouts(t *testing.T) {
	clearEnv(t)
	root := t.TempDir()
	git(t, root, "init", "-q")
	if _, ok := Open(root); !ok {
		t.Fatal("a plain repository must open")
	}
	if _, ok := Open(filepath.Join(root, "absent")); ok {
		t.Fatal("a missing repository must not open")
	}
	alternates := filepath.Join(root, ".git", "objects", "info", "alternates")
	if err := os.WriteFile(alternates, []byte("/elsewhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := Open(root); ok {
		t.Fatal("alternates must defer to git")
	}
	if err := os.Remove(alternates); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".git", "refs", "replace"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, ok := Open(root); ok {
		t.Fatal("replace refs must defer to git")
	}
	packed := filepath.Join(root, ".git", "packed-refs")
	if err := os.WriteFile(packed, []byte("# pack-refs with: peeled\n"+strings.Repeat("a", 40)+" refs/replace/"+strings.Repeat("b", 40)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := Open(root); ok {
		t.Fatal("replace refs in packed-refs must defer to git")
	}
	if err := os.Remove(packed); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_DIR", filepath.Join(root, ".git"))
	if _, ok := Open(root); ok {
		t.Fatal("GIT_DIR must defer to git")
	}
}

func TestExternalRepository(t *testing.T) {
	clearEnv(t)
	root := os.Getenv("SUBSTRATE_GITOBJ_REPO")
	if root == "" {
		t.Skip("set SUBSTRATE_GITOBJ_REPO to a repository to compare against git")
	}
	repo, ok := Open(root)
	if !ok {
		t.Skip("repository layout is not supported in process")
	}
	revs := strings.Fields(string(git(t, root, "rev-list", "--max-count=40", "HEAD")))
	total := 0
	for i, commit := range revs {
		var paths []string
		for j, line := range strings.Split(strings.TrimSpace(string(git(t, root, "ls-tree", "-r", "--name-only", commit))), "\n") {
			if (j+i)%7 == 0 && line != "" {
				paths = append(paths, line)
			}
		}
		paths = append(paths, "no/such/file")
		total += compare(t, repo, root, commit, paths)
	}
	t.Logf("compared %d blobs across %d commits", total, len(revs))
}

func TestCorruptPacksDeferToGit(t *testing.T) {
	clearEnv(t)
	for _, damage := range []string{"magic", "trailer", "count", "version"} {
		root := t.TempDir()
		git(t, root, "init", "-q", "-b", "main")
		if err := os.WriteFile(filepath.Join(root, "substrate.json"), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		git(t, root, "add", "-A")
		git(t, root, "commit", "-q", "-m", "c")
		git(t, root, "repack", "-q", "-a", "-d")
		git(t, root, "prune-packed")
		packs, _ := filepath.Glob(filepath.Join(root, ".git", "objects", "pack", "*.pack"))
		if len(packs) != 1 {
			t.Fatalf("want one pack, got %v", packs)
		}
		repo, _ := Open(root)
		if _, status := repo.HeadBlob("substrate.json"); status != Found {
			t.Fatalf("%s: an intact pack must be read in process", damage)
		}
		data, err := os.ReadFile(packs[0])
		if err != nil {
			t.Fatal(err)
		}
		switch damage {
		case "magic":
			data[0] = 'K'
		case "trailer":
			data[len(data)-1] ^= 0xff
		case "count":
			data[11] ^= 0x01
		case "version":
			data[7] = 9
		}
		if err := os.Chmod(packs[0], 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(packs[0], data, 0o644); err != nil {
			t.Fatal(err)
		}
		repo, _ = Open(root)
		if _, status := repo.HeadBlob("substrate.json"); status != Unsupported {
			t.Fatalf("%s: a damaged pack must defer to git, got status %d", damage, status)
		}
	}
}

func TestTreeEntryRejectsUnsortedTrees(t *testing.T) {
	entry := func(mode, name string) []byte {
		return append([]byte(mode+" "+name+"\x00"), make([]byte, sumLen)...)
	}
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	sorted := join(entry("100644", "a.txt"), entry("100644", "ab.c"), entry("40000", "ab"), entry("100644", "substrate.json"))
	if _, _, found, ok := treeEntry(sorted, "substrate.json"); !ok || !found {
		t.Fatal("a sorted tree must resolve")
	}
	if _, _, found, ok := treeEntry(sorted, "missing"); !ok || found {
		t.Fatal("a sorted tree must report an absent name")
	}
	if _, _, _, ok := treeEntry(join(entry("100644", "zzz.txt"), entry("100644", "substrate.json")), "substrate.json"); ok {
		t.Fatal("an unsorted tree must defer to git")
	}
	if _, _, _, ok := treeEntry(join(entry("40000", "ab"), entry("100644", "ab.c")), "x"); ok {
		t.Fatal("a directory sorts as if its name ended in a slash")
	}
	if _, _, _, ok := treeEntry(join(entry("100644", "a"), entry("100644", "a")), "x"); ok {
		t.Fatal("duplicate names must defer to git")
	}
}
