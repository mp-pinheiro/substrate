package policy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitMessageProseEnvironment(t *testing.T) {
	root := messagePolicyRepo(t, "1.0.0", "{}")
	for _, key := range []string{"CI", "GITHUB_EVENT_NAME", "GITHUB_EVENT_PATH"} {
		t.Setenv(key, "")
	}
	for _, name := range []string{"CI", "GitHub event"} {
		t.Run(name, func(t *testing.T) {
			if name == "CI" {
				t.Setenv("CI", "true")
			} else {
				t.Setenv("GITHUB_EVENT_NAME", "push")
				t.Setenv("GITHUB_EVENT_PATH", filepath.Join(root, "event.json"))
			}
			assertMessageRefused(t, root, "fix(api): Great question! I hope this helps", "prose/chatbot-voice: praise")
		})
	}
}

func TestCommitMessageProseUsesCommittedPolicy(t *testing.T) {
	for _, name := range []string{"CI", "GITHUB_EVENT_NAME", "GITHUB_EVENT_PATH"} {
		t.Setenv(name, "")
	}
	cases := []struct{ name, base, candidate, message, detail string }{
		{"keep strict preset", `{"prose":{"preset":"strict"}}`, `{}`, "fix(api): leverage the cache for retries", "prose/vocabulary: ai-word"},
		{"keep blocked pack", `{"prose":{"block":["typography"]}}`, `{}`, "fix(api): retry once — not twice", "prose/typography: em-dash"},
		{"keep placeholder", `{"prose":{"placeholders":["TBD_CONFIG"]}}`, `{}`, "fix(api): read TBD_CONFIG", "prose/artifacts: placeholder"},
		{"apply new preset", `{}`, `{"prose":{"preset":"strict"}}`, "fix(api): leverage the cache for retries", "prose/vocabulary: ai-word"},
		{"repair invalid committed JSON", `{`, `{"prose":{"preset":"strict"}}`, "fix(api): leverage the cache for retries", "prose/vocabulary: ai-word"},
		{"repair invalid committed policy", `{"prose":{"preset":"invalid"}}`, `{}`, "fix(api): Great question!", "prose/chatbot-voice: praise"},
		{"reject invalid candidate", `{}`, `{"prose":{"preset":"invalid"}}`, "fix(api): retry once", "prose.preset"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := messagePolicyRepo(t, "1.0.0", tc.base)
			writeMessagePolicyFile(t, root, "substrate.json", tc.candidate)
			assertMessageRefused(t, root, tc.message, tc.detail)
		})
	}
}

func TestCommitMessageProseUsesCommittedKitMajor(t *testing.T) {
	root := messagePolicyRepo(t, "1.0.0", "{}")
	writeMessagePolicyFile(t, root, ".substrate/VERSION", "0.4.7\n")
	assertMessageRefused(t, root, "fix(api): Great question!", "prose/chatbot-voice: praise")
}

func TestCommitMessageProseUsesJJParent(t *testing.T) {
	jj, err := exec.LookPath("jj")
	if err != nil {
		t.Skip("jj not installed")
	}
	t.Setenv("JJ_CONFIG", os.DevNull)
	t.Setenv("JJ_USER", "Test")
	t.Setenv("JJ_EMAIL", "test@example.com")
	for _, topology := range []string{"--colocate", "--no-colocate"} {
		t.Run(topology, func(t *testing.T) {
			root := t.TempDir()
			run := func(args ...string) {
				t.Helper()
				cmd := exec.Command(jj, args...)
				cmd.Dir = root
				if data, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("jj %v: %v: %s", args, err, data)
				}
			}
			run("git", "init", topology)
			if err := os.Mkdir(filepath.Join(root, ".substrate"), 0700); err != nil {
				t.Fatal(err)
			}
			writeMessagePolicyFile(t, root, ".substrate/VERSION", "1.0.0\n")
			writeMessagePolicyFile(t, root, "substrate.json", `{"prose":{"preset":"strict"}}`)
			run("describe", "-m", "test fixture")
			run("new")
			writeMessagePolicyFile(t, root, "substrate.json", "{}")
			assertMessageRefused(t, root, "fix(api): leverage the cache for retries", "prose/vocabulary: ai-word")
		})
	}
}

func TestLegacyCommitMessagesIgnoreProse(t *testing.T) {
	root := messagePolicyRepo(t, "0.4.7", "{")
	if err := CheckCommitMessageProse(root, "fix(api): Great question!"); err != nil {
		t.Fatalf("legacy repository checked message prose: %v", err)
	}
}

func assertMessageRefused(t *testing.T, root, message, detail string) {
	t.Helper()
	if err := CheckCommitMessageProse(root, message); err == nil || !strings.Contains(err.Error(), detail) {
		t.Fatalf("%q: want %q in refusal, got %v", message, detail, err)
	}
}

func messagePolicyRepo(t *testing.T, version, config string) string {
	t.Helper()
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Test", "-c", "user.email=test@example.com"}, args...)...)
		data, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, data)
		}
		return strings.TrimSpace(string(data))
	}
	git("init", "-q")
	if err := os.Mkdir(filepath.Join(root, ".substrate"), 0700); err != nil {
		t.Fatal(err)
	}
	writeMessagePolicyFile(t, root, ".substrate/VERSION", version+"\n")
	writeMessagePolicyFile(t, root, "substrate.json", config)
	git("add", "-f", ".substrate/VERSION", "substrate.json")
	tree := git("write-tree")
	git("update-ref", "HEAD", git("commit-tree", tree, "-m", "test fixture"))
	return root
}

func writeMessagePolicyFile(t *testing.T, root, path, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, path), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}
