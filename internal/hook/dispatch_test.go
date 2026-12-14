package hook

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/policy"
)

func TestPayloadCheckout(t *testing.T) {
	main := t.TempDir()
	workspace := filepath.Join(main, ".workspaces", "work")
	legacy := filepath.Join(main, ".workspaces", "legacy")
	outside := t.TempDir()
	for path, version := range map[string]string{main: "1.0.0", workspace: "1.0.0", legacy: "0.4.7"} {
		kit := filepath.Join(path, ".substrate")
		if err := os.MkdirAll(kit, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(kit, "VERSION"), []byte(version), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, tt := range []struct {
		name, json, root string
	}{
		{"bash workspace", fmt.Sprintf(`{"cwd":%q,"tool_input":{"command":"pwd"}}`, workspace), workspace},
		{"file over cwd", fmt.Sprintf(`{"cwd":%q,"tool_input":{"file_path":%q}}`, workspace, filepath.Join(main, "file.txt")), main},
		{"relative new file", fmt.Sprintf(`{"cwd":%q,"tool_input":{"path":"new/deep/file.txt"}}`, workspace), workspace},
		{"legacy workspace", fmt.Sprintf(`{"cwd":%q}`, legacy), ""},
		{"outside", fmt.Sprintf(`{"cwd":%q}`, outside), ""},
		{"missing cwd", `{"tool_input":{"command":"pwd"}}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			payload := []byte(tt.json)
			value, failed := decodePayload(payload)
			if got := payloadCheckout(context.Background(), "protect-command", main, hookPayload{data: payload, value: value, malformed: failed}, false); got != tt.root {
				t.Fatalf("checkout = %q, want %q", got, tt.root)
			}
		})
	}

	t.Setenv("REPO_ROOT", main)
	t.Setenv("SUBSTRATE_DIR", filepath.Join(main, ".substrate"))
	payload := []byte(fmt.Sprintf(`{"cwd":%q}`, workspace))
	value, failed := decodePayload(payload)
	if got := resolveEnv(context.Background(), "protect-command", hookPayload{data: payload, value: value, malformed: failed}); got.repoRoot != main || got.substrateDir != filepath.Join(main, ".substrate") {
		t.Fatalf("explicit root was not honored: %+v", got)
	}
}

func TestScanApprovesOnlyEditedPathsInCheckout(t *testing.T) {
	root := t.TempDir()
	data := []byte(fmt.Sprintf(`{"tool_name":"edit","tool_input":{"paths":[%q,%q,"other.md"]}}`,
		filepath.Join(root, "AGENTS.md"), filepath.Join(root, "CLAUDE.md")))
	value, failed := decodePayload(data)
	call := parseScanCall(hookPayload{data: data, value: value, malformed: failed})
	approval := approvalFor(call, nil, root)
	for _, path := range []string{"AGENTS.md", "CLAUDE.md"} {
		if !approval.covers(path, policy.LevelAsk) {
			t.Errorf("edited path %s was not approved", path)
		}
		if approval.covers(path, policy.LevelBlock) {
			t.Errorf("edit unexpectedly approved blocked path %s", path)
		}
	}
	if approval.covers("other.md", policy.LevelAsk) {
		t.Fatal("edit unexpectedly approved a relative operand")
	}
}
