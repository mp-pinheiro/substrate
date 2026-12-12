package workspace

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mp-pinheiro/substrate/internal/checkout"
)

func TestRegistryUsesCanonicalPathAndKeepsOtherCheckoutState(t *testing.T) {
	repo := t.TempDir()
	meta := filepath.Join(repo, ".git")
	root := filepath.Join(repo, "workspace")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(repo, "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, time.May, 5, 23, 10, 0, 0, time.FixedZone("local", -3600))
	record := Record{Path: alias, Name: "lane", Bookmark: "first", Base: "base", CreatedAt: created}
	if err := Save(meta, record); err != nil {
		t.Fatal(err)
	}
	record.Bookmark = "second"
	if err := Save(meta, record); err != nil {
		t.Fatal(err)
	}
	loaded, ok, err := Load(meta, root)
	if err != nil || !ok || loaded.Path != root || loaded.Bookmark != "second" || !loaded.CreatedAt.Equal(created) || loaded.CreatedAt.Location() != time.UTC {
		t.Fatalf("Load = %+v, %t, %v", loaded, ok, err)
	}
	receipt := filepath.Join(checkout.Dir(meta, root), "gate-receipt.json")
	if err := os.WriteFile(receipt, []byte("receipt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Remove(meta, alias); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := Load(meta, root); err != nil || ok {
		t.Fatalf("after Remove, found = %t, error = %v", ok, err)
	}
	if contents, err := os.ReadFile(receipt); err != nil || string(contents) != "receipt" {
		t.Fatalf("Remove discarded the receipt: %q, %v", contents, err)
	}
}

func TestWorkspaceRootRejectsPathsThatEscape(t *testing.T) {
	repo := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(repo, "outside")); err != nil {
		t.Fatal(err)
	}
	for _, config := range []string{
		`{"workspaces":{"root":"/workspace"}}`,
		`{"workspaces":{"root":"inside/../workspace"}}`,
		`{"workspaces":{"root":"outside/workspace"}}`,
		`{"workspaces":{"root":".git/workspaces"}}`,
	} {
		if err := os.WriteFile(filepath.Join(repo, "substrate.json"), []byte(config), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, err := workspaceRoot(repo); err == nil {
			t.Errorf("workspaceRoot accepted %s as %s", config, got)
		}
	}
}
