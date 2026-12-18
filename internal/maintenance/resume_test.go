package maintenance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestTransactionDirAcceptsOnlyTheReceiptCandidate(t *testing.T) {
	store := t.TempDir()
	txDir := filepath.Join(store, "maintenance", "update-a1")
	candidate := filepath.Join(txDir, "candidate")
	sibling := filepath.Join(store, "maintenance", "update-b2", "candidate")
	for _, dir := range []string{candidate, sibling} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got, err := transactionDir(store, "update-a1", candidate)
	if err != nil || got != txDir {
		t.Fatalf("valid candidate: got %q, %v", got, err)
	}

	linkedTx := filepath.Join(store, "maintenance", "update-link")
	if err := os.Symlink(filepath.Join(store, "maintenance", "update-b2"), linkedTx); err != nil {
		t.Fatal(err)
	}
	linkedCandidate := filepath.Join(store, "maintenance", "update-c3")
	if err := os.MkdirAll(linkedCandidate, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sibling, filepath.Join(linkedCandidate, "candidate")); err != nil {
		t.Fatal(err)
	}

	invalid := []struct{ name, id, candidate string }{
		{"sibling transaction", "update-a1", sibling},
		{"traversal id", "../maintenance/update-b2", sibling},
		{"nested id", "update-a1/candidate", filepath.Join(candidate, "candidate")},
		{"parent id", "..", filepath.Join(store, "candidate")},
		{"unclean path", "update-a1", txDir + "/./candidate"},
		{"symlinked transaction", "update-link", filepath.Join(linkedTx, "candidate")},
		{"symlinked candidate", "update-c3", filepath.Join(linkedCandidate, "candidate")},
	}
	for _, tc := range invalid {
		_, err := transactionDir(store, tc.id, tc.candidate)
		if err == nil || err.Error() != "resume: incomplete transaction candidate path is invalid" {
			t.Errorf("%s: got %v", tc.name, err)
		}
	}
	if _, err := transactionDir(store, "update-gone", filepath.Join(store, "maintenance", "update-gone", "candidate")); err == nil || err.Error() != "resume: incomplete transaction candidate is missing" {
		t.Errorf("missing transaction: got %v", err)
	}
	for _, dir := range []string{candidate, sibling} {
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("validation changed %s: %v", dir, err)
		}
	}

	linkedStore := t.TempDir()
	if err := os.Symlink(filepath.Join(store, "maintenance"), filepath.Join(linkedStore, "maintenance")); err != nil {
		t.Fatal(err)
	}
	if _, err := transactionDir(linkedStore, "update-a1", filepath.Join(linkedStore, "maintenance", "update-a1", "candidate")); err == nil || err.Error() != "resume: incomplete transaction candidate path is invalid" {
		t.Errorf("symlinked maintenance root: got %v", err)
	}
}

func TestUpdateReceiptRefusesFailedTransition(t *testing.T) {
	dir := t.TempDir()
	tx, stable := filepath.Join(dir, "tx.json"), filepath.Join(dir, "stable.json")
	want := appliedFixture(t, tx)
	for _, filter := range []string{`error("boom")`, `empty`} {
		if err := UpdateReceipt(tx, stable, filter); err == nil {
			t.Errorf("%s: failed transition was published", filter)
		}
		if _, err := os.Stat(stable); !os.IsNotExist(err) {
			t.Errorf("%s: stable receipt written: %v", filter, err)
		}
		if got := readReceipt(t, tx); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: transaction receipt changed: %+v", filter, got)
		}
	}
}

func appliedFixture(t *testing.T, path string) Receipt {
	t.Helper()
	from, candidate := "abc123", "/store/maintenance/update-a1/candidate"
	r := Receipt{
		SchemaVersion: 1,
		ID:            "update-a1",
		Operation:     OpUpdate,
		EngineVersion: "1.0.0",
		Repository: RepositorySection{
			Status:                    StatusApplying,
			VCS:                       "git",
			FromRevision:              &from,
			Units:                     []Unit{{Path: ".substrate/VERSION", Preimage: "a", Desired: "b", Applied: true}},
			PreservedDirtyFingerprint: "fingerprint",
			CandidatePath:             &candidate,
		},
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(path, string(data)); err != nil {
		t.Fatal(err)
	}
	return r
}

func readReceipt(t *testing.T, path string) Receipt {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var r Receipt
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestPublishAppliedRetiresOnlyNonCheckpointCandidates(t *testing.T) {
	dir := t.TempDir()
	tx, stable := filepath.Join(dir, "tx.json"), filepath.Join(dir, "stable.json")
	want := appliedFixture(t, tx)
	if err := publishApplied(tx, stable, false); err != nil {
		t.Fatal(err)
	}
	want.Repository.Status = StatusApplied
	want.Repository.CandidatePath = nil
	for _, path := range []string{tx, stable} {
		if got := readReceipt(t, path); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %+v, want %+v", path, got, want)
		}
	}

	checkpoint := appliedFixture(t, tx)
	if err := publishApplied(tx, tx, true); err != nil {
		t.Fatal(err)
	}
	checkpoint.Repository.Status = StatusApplied
	if got := readReceipt(t, tx); !reflect.DeepEqual(got, checkpoint) {
		t.Fatalf("checkpoint candidate changed: got %+v, want %+v", got, checkpoint)
	}
}

func TestPublishAppliedReportsStableWriteFailure(t *testing.T) {
	dir := t.TempDir()
	tx := filepath.Join(dir, "tx.json")
	appliedFixture(t, tx)
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := publishApplied(tx, filepath.Join(blocker, "stable.json"), false); err == nil {
		t.Fatal("stable write failure was not reported")
	}
}
