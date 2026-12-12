package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/mp-pinheiro/substrate/internal/checkout"
	"github.com/mp-pinheiro/substrate/internal/xshell"
)

type Record struct {
	Path      string    `json:"path"`
	Name      string    `json:"name"`
	Bookmark  string    `json:"bookmark"`
	Base      string    `json:"base"`
	Trunk     bool      `json:"trunk"`
	CreatedAt time.Time `json:"createdAt"`
}

func Load(meta, root string) (Record, bool, error) {
	return readRecord(filepath.Join(checkout.Dir(meta, root), "checkout.json"))
}

func Save(meta string, r Record) error {
	root, err := filepath.Abs(r.Path)
	if err != nil {
		return fmt.Errorf("resolve workspace path: %w", err)
	}
	r.Path = checkout.Canonical(root)
	r.CreatedAt = r.CreatedAt.UTC()
	dir := checkout.Dir(meta, r.Path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create workspace registry directory: %w", err)
	}
	data, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("encode workspace record: %w", err)
	}
	if err := xshell.WriteFileAtomic(filepath.Join(dir, "checkout.json"), append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("save workspace record: %w", err)
	}
	return nil
}

func Remove(meta, root string) error {
	err := os.Remove(filepath.Join(checkout.Dir(meta, root), "checkout.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove workspace record: %w", err)
	}
	return nil
}

func readRecord(path string) (Record, bool, error) {
	var r Record
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return r, false, nil
	}
	if err != nil {
		return r, false, fmt.Errorf("read workspace record: %w", err)
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return r, false, fmt.Errorf("read %s: %w", path, err)
	}
	if !filepath.IsAbs(r.Path) || checkout.Key(r.Path) != filepath.Base(filepath.Dir(path)) ||
		filepath.Clean(r.Path) != r.Path || r.Name == "" || r.Bookmark == "" || r.Base == "" {
		return r, false, fmt.Errorf("invalid workspace record at %s", path)
	}
	return r, true, nil
}

func records(meta string) ([]Record, error) {
	dir := filepath.Join(meta, "substrate", "checkouts")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read workspace registry: %w", err)
	}
	var out []Record
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		r, ok, err := readRecord(filepath.Join(dir, entry.Name(), "checkout.json"))
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
