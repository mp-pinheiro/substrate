package lifecycle

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/checkout"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/vcs"
)

func StateDir(metadataDir, repoRoot string) string {
	dir := sessionDir(metadataDir)
	if checkout.OwnsMetadata(metadataDir, repoRoot) {
		return dir
	}
	return filepath.Join(dir, checkout.Key(repoRoot))
}

type SessionCheckout struct {
	Root, Session, StatePath string
	OwnedPaths               []string
}

func sessionDir(metadataDir string) string {
	return filepath.Join(metadataDir, "substrate", "agent-sessions")
}

func SessionCheckouts(metadataDir, session string) ([]SessionCheckout, error) {
	if session != "" && !validSessionID(session) {
		return nil, errors.New("lifecycle: invalid session id")
	}
	dir := sessionDir(metadataDir)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lifecycle: list session checkouts: %w", err)
	}

	prefix := strings.HasSuffix(session, "-")
	var found []SessionCheckout
	var failures []error
	read := func(dir string, entry os.DirEntry) {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !entry.Type().IsRegular() || !validSessionID(id) {
			return
		}
		if session != "" && id != session && (!prefix || !strings.HasPrefix(id, session)) {
			return
		}
		path := filepath.Join(dir, entry.Name())
		state, err := readLedger(path)
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", path, err))
			return
		}
		root := objString(state, "repoRoot")
		if !filepath.IsAbs(root) {
			failures = append(failures, fmt.Errorf("lifecycle: invalid checkout path in %s", path))
			return
		}
		found = append(found, SessionCheckout{Root: root, Session: id, StatePath: path, OwnedPaths: objStringArray(state, "ownedPaths")})
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			read(dir, entry)
			continue
		}
		if !checkoutKey(entry.Name()) {
			continue
		}
		subdir := filepath.Join(dir, entry.Name())
		ledgers, err := os.ReadDir(subdir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			failures = append(failures, err)
			continue
		}
		for _, ledger := range ledgers {
			read(subdir, ledger)
		}
	}
	return found, errors.Join(failures...)
}

func checkoutKey(s string) bool {
	if len(s) != 16 {
		return false
	}
	var key [8]byte
	_, err := hex.Decode(key[:], []byte(s))
	return err == nil
}

func (e *Engine) worksElsewhere(ctx context.Context, cwd string) bool {
	if cwd == "" || !e.blockedEnabled() {
		return false
	}
	root := checkout.Canonical(e.paths.RepoRoot)
	for dir := checkout.Canonical(cwd); dir != root; dir = filepath.Dir(dir) {
		for _, name := range []string{".jj", ".git"} {
			if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
				continue
			}
			repo, err := vcs.Detect(dir)
			if err != nil {
				return true
			}
			metadata, err := repo.MetadataDir(ctx)
			return err != nil || checkout.Canonical(metadata) != checkout.Canonical(e.metadataDir)
		}
		if dir == filepath.Dir(dir) {
			return true
		}
	}
	return false
}

func (e *Engine) forCheckout(ctx context.Context, c SessionCheckout) (*Engine, error) {
	if filepath.Clean(c.StatePath) != filepath.Join(StateDir(e.metadataDir, c.Root), c.Session+".json") {
		return nil, errors.New("lifecycle: session ledger is stored under another checkout")
	}
	repo, err := vcs.Detect(c.Root)
	if err != nil {
		return nil, fmt.Errorf("lifecycle: detect checkout VCS: %w", err)
	}
	meta, err := repo.MetadataDir(ctx)
	if err != nil {
		return nil, fmt.Errorf("lifecycle: locate checkout metadata: %w", err)
	}
	if checkout.Canonical(meta) != checkout.Canonical(e.metadataDir) {
		return nil, errors.New("lifecycle: checkout belongs to another repository")
	}
	paths, err := config.DiscoverFromSubstrateDir(filepath.Join(c.Root, ".substrate"))
	if err != nil {
		return nil, fmt.Errorf("lifecycle: locate checkout configuration: %w", err)
	}
	child := New(paths, repo)
	child.SetMetadataDir(e.metadataDir)
	return child, nil
}
