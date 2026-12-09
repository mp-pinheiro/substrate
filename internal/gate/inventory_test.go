package gate

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInventorySymlinkContainment(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind string
	}{
		{name: "tracked leaf", kind: "leaf"},
		{name: "tracked ancestor", kind: "ancestor"},
		{name: "scoped leaf", kind: "scoped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			repo := filepath.Join(base, "repo")
			vendor := filepath.Join(repo, ".substrate")
			writeInventoryFixture(t, filepath.Join(base, "outside", "target.md"), "host content\n")
			writeInventoryFixture(t, filepath.Join(repo, "inside.md"), "repo content\n")
			initInventoryRepo(t, repo)
			inventoryGit(t, repo, "add", "inside.md")
			tracked := "external.md"
			var list string
			switch tc.kind {
			case "ancestor":
				tracked = "nested/target.md"
				writeInventoryFixture(t, filepath.Join(repo, tracked), "original tracked file\n")
				inventoryGit(t, repo, "add", tracked)
				if err := os.RemoveAll(filepath.Join(repo, "nested")); err != nil {
					t.Fatal(err)
				}
				inventorySymlink(t, "../outside", filepath.Join(repo, "nested"))
			case "scoped":
				inventorySymlink(t, filepath.Join(base, "outside", "target.md"), filepath.Join(repo, tracked))
				list = filepath.Join(base, "scope")
				writeInventoryFixture(t, list, tracked+"\n")
			default:
				inventorySymlink(t, "../outside/target.md", filepath.Join(repo, tracked))
				inventoryGit(t, repo, "add", tracked)
			}

			writeInventoryFixture(t, filepath.Join(vendor, "VERSION"), "0.4.7\n")
			legacy, err := inspectInventoryFixture(repo, vendor, list)
			if err != nil || !strings.Contains(legacy, tracked+"\n") {
				t.Fatalf("legacy inventory = %q, %v; want tracked link", legacy, err)
			}
			writeInventoryFixture(t, filepath.Join(vendor, "VERSION"), "1.0.0\n")
			got, err := inspectInventoryFixture(repo, vendor, list)
			if err == nil || !strings.Contains(err.Error(), `inspect tracked path "`+tracked+`"`) || got != "" {
				t.Fatalf("1.x inventory = %q, %v; want reject %s without returning an inventory", got, err, tracked)
			}
		})
	}
}

func TestInventoryPreservesDanglingMarkdownAndInternalLinks(t *testing.T) {
	repo := t.TempDir()
	vendor := filepath.Join(repo, ".substrate")
	writeInventoryFixture(t, filepath.Join(repo, "target.md"), "# target\n")
	writeInventoryFixture(t, filepath.Join(repo, "deleted.md"), "# deleted\n")
	writeInventoryFixture(t, filepath.Join(repo, "removed-dir", "deleted.md"), "# deleted\n")
	inventorySymlink(t, "target.md", filepath.Join(repo, "internal.md"))
	canonical, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	inventorySymlink(t, filepath.Join(canonical, "target.md"), filepath.Join(repo, "internal-abs.md"))
	inventorySymlink(t, "not-created.md", filepath.Join(repo, "dangling.md"))
	inventorySymlink(t, "not-created.sh", filepath.Join(repo, "dangling.sh"))
	initInventoryRepo(t, repo)
	inventoryGit(t, repo, "add", "target.md", "deleted.md", "removed-dir/deleted.md", "internal.md", "internal-abs.md", "dangling.md", "dangling.sh")
	inventoryGit(t, repo, "update-index", "--add", "--cacheinfo", "160000,1111111111111111111111111111111111111111,submodule")
	if err := os.Mkdir(filepath.Join(repo, "submodule"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(repo, "deleted.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(repo, "removed-dir")); err != nil {
		t.Fatal(err)
	}
	writeInventoryFixture(t, filepath.Join(repo, "removed-dir"), "replacement file\n")

	for _, tc := range []struct{ version, want string }{
		{"0.4.7", "internal-abs.md\ninternal.md\ntarget.md\n"},
		{"1.0.0", "dangling.md\ninternal-abs.md\ninternal.md\ntarget.md\n"},
	} {
		writeInventoryFixture(t, filepath.Join(vendor, "VERSION"), tc.version+"\n")
		got, err := inspectInventoryFixture(repo, vendor, "")
		if err != nil || got != tc.want {
			t.Errorf("%s inventory = %q, %v; want %q", tc.version, got, err, tc.want)
		}
	}
}

func TestInventoryRejectsUnrepresentableTrackedPath(t *testing.T) {
	repo := t.TempDir()
	vendor := filepath.Join(repo, ".substrate")
	writeInventoryFixture(t, filepath.Join(vendor, "VERSION"), "1.0.0\n")
	initInventoryRepo(t, repo)
	for _, path := range []string{"a\nother.md", "a.md\r"} {
		writeInventoryFixture(t, filepath.Join(repo, path), "content\n")
		inventoryGit(t, repo, "add", "--", path)
		got, err := inspectInventoryFixture(repo, vendor, "")
		if err == nil || !strings.Contains(err.Error(), "not a representable repository-relative inventory path") || got != "" {
			t.Fatalf("inventory = %q, %v; must not reinterpret tracked path %q", got, err, path)
		}
		inventoryGit(t, repo, "rm", "-fq", "--", path)
	}
}

func writeInventoryFixture(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
		t.Fatal(err)
	}
}

func initInventoryRepo(t *testing.T, repo string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_DIR", filepath.Join(repo, ".git"))
	t.Setenv("GIT_WORK_TREE", repo)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(repo, ".git", "index"))
	inventoryGit(t, repo, "init", "-q", "--object-format=sha1")
}

func inventoryGit(t *testing.T, repo string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func inventorySymlink(t *testing.T, dest, path string) {
	t.Helper()
	if err := os.Symlink(dest, path); err != nil {
		t.Fatal(err)
	}
}

func inspectInventoryFixture(repo, vendor, list string) (string, error) {
	path, err := BuildInventory(repo, vendor, list)
	if err != nil {
		return "", err
	}
	defer os.Remove(path)
	data, err := os.ReadFile(path)
	return string(data), err
}
