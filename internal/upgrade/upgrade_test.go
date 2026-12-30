package upgrade

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func write(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func command(version string) string {
	return "#!/bin/sh\nif [ \"$1\" = version ]; then echo " + version + "+release; exit; fi\n" +
		"printf '%s|' \"$PWD\" \"${SUBSTRATE_KIT_ROOT-unset}\" \"$SUBSTRATE_ENGINE_CACHE\" \"$@\" > \"$CALLS\"\nexit \"${SYNC_EXIT:-0}\"\n"
}

type world struct {
	exe   string
	repo  string
	calls string
	cache string
}

func newWorld(t *testing.T, kit string) world {
	t.Helper()
	w := world{exe: filepath.Join(t.TempDir(), "substrate"), repo: t.TempDir(), calls: filepath.Join(t.TempDir(), "calls"), cache: t.TempDir()}
	write(t, w.exe, command("1.0.0"), 0o755)
	if out, err := exec.Command("git", "init", "-q", w.repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if kit != "" {
		write(t, filepath.Join(w.repo, ".substrate", "VERSION"), kit+"\n", 0o644)
	}
	write(t, filepath.Join(w.repo, "src", "keep"), "", 0o644)
	t.Setenv("CALLS", w.calls)
	t.Setenv("SUBSTRATE_KIT_ROOT", "/stale/kit")
	t.Setenv("SUBSTRATE_ENGINE_CACHE", w.cache)
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(filepath.Join(w.repo, "src")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })
	return w
}

func (w world) run(args ...string) int {
	return run(context.Background(), args, installation{path: w.exe, version: "1.0.0", published: true, install: binary(w.exe).install})
}

func (w world) synced(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(w.calls)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func publish(t *testing.T, latest string, corrupt bool, versions ...string) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/tag/v"+latest, http.StatusFound)
	})
	for _, version := range versions {
		var archive bytes.Buffer
		gz := gzip.NewWriter(&archive)
		tw := tar.NewWriter(gz)
		body := command(version)
		if err := tw.WriteHeader(&tar.Header{Name: "substrate", Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(archive.Bytes())
		digest := hex.EncodeToString(sum[:])
		if corrupt {
			digest = strings.Repeat("0", 64)
		}
		asset := fmt.Sprintf("substrate_%s_linux_%s.tar.gz", version, runtime.GOARCH)
		mux.HandleFunc("/download/v"+version+"/SHA256SUMS", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprintf(w, "%s  %s\n", digest, asset)
		})
		mux.HandleFunc("/download/v"+version+"/"+asset, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(archive.Bytes())
		})
	}
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	t.Setenv("SUBSTRATE_RELEASE_BASE_URL", server.URL+"/download")
}

func TestUpgradeReplacesTheCommandAndSyncsTheRepository(t *testing.T) {
	w := newWorld(t, "1.0.0")
	publish(t, "1.1.0", false, "1.1.0")
	if err := os.Chmod(w.exe, 0o700); err != nil {
		t.Fatal(err)
	}
	if code := w.run("--repo-only"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if read(t, w.exe) != command("1.1.0") {
		t.Fatal("the installed command was not replaced")
	}
	if info, err := os.Stat(w.exe); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("the command's mode changed: %v, %v", info.Mode(), err)
	}
	want := w.repo + "|unset|" + w.cache + "|bootstrap|--checkpoint|--message|chore(substrate): kit 1.1.0|--repo-only|"
	if got := w.synced(t); got != want {
		t.Fatalf("sync ran as %q, want %q", got, want)
	}
}

func TestUpgradeDecidesByInstalledAndVendoredVersion(t *testing.T) {
	cases := map[string]struct {
		kit      string
		latest   string
		args     []string
		code     int
		replaced bool
		synced   bool
	}{
		"nothing newer":                      {"1.0.0", "1.0.0", nil, 0, false, false},
		"check with nothing newer":           {"1.0.0", "1.0.0", []string{"--check"}, 0, false, false},
		"check changes nothing":              {"1.0.0", "1.1.0", []string{"--check"}, exitBehind, false, false},
		"check sees an old repository":       {"0.9.0", "1.0.0", []string{"--check"}, exitBehind, false, false},
		"old repository, current command":    {"1.0.0-rc.1", "1.0.0", nil, 0, false, true},
		"new command, current repository":    {"1.1.0", "1.1.0", nil, 0, true, true},
		"named version":                      {"1.0.0", "9.9.9", []string{"v1.1.0"}, 0, true, true},
		"named version older than installed": {"1.0.0", "1.1.0", []string{"0.9.0"}, exitRefused, false, false},
		"major upgrade leaves the kit":       {"0.4.7", "1.1.0", nil, exitBehind, true, false},
		"newer repository":                   {"1.2.0-nightly.20261223", "1.1.0", nil, 0, true, false},
		"no repository":                      {"", "1.1.0", nil, 0, true, false},
		"not a version":                      {"1.0.0", "1.1.0", []string{"latest"}, exitRefused, false, false},
		"unknown flag":                       {"1.0.0", "1.1.0", []string{"--force"}, exitRefused, false, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, c.kit)
			publish(t, c.latest, false, "1.1.0")
			if code := w.run(c.args...); code != c.code {
				t.Errorf("exit %d, want %d", code, c.code)
			}
			if replaced := read(t, w.exe) != command("1.0.0"); replaced != c.replaced {
				t.Errorf("command replaced = %v, want %v", replaced, c.replaced)
			}
			if synced := w.synced(t) != ""; synced != c.synced {
				t.Errorf("repository synced = %v, want %v", synced, c.synced)
			}
		})
	}
}

func TestUpgradeFromACloneFollowsTheRepositorysSource(t *testing.T) {
	cases := map[string]struct {
		source string
		assets []string
		cache  string
		code   int
		runs   string
	}{
		"release":         {"release", []string{"1.1.0"}, "", 0, "release"},
		"nightly":         {"nightly", []string{"1.1.0"}, "", 0, "release"},
		"module":          {"module", []string{"1.1.0"}, "", 0, "release"},
		"relative cache":  {"release", []string{"1.1.0"}, ".cache", 0, "release"},
		"trunk":           {"trunk", []string{"1.1.0"}, "", 0, "clone"},
		"worktree":        {"worktree", []string{"1.1.0"}, "", 0, "clone"},
		"missing release": {"release", nil, "", exitRefused, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, "1.0.0")
			publish(t, "1.1.0", false, c.assets...)
			if c.cache != "" {
				w.cache = filepath.Join(w.repo, "src", c.cache)
				t.Setenv("SUBSTRATE_ENGINE_CACHE", c.cache)
			}
			write(t, filepath.Join(w.repo, ".substrate", "vendor.json"), `{"source":"`+c.source+`","version":"1.0.0"}`, 0o644)
			write(t, w.exe, "#!/bin/sh\nprintf clone > \"$CALLS\"\n", 0o755)
			want := map[string]string{
				"clone":   "clone",
				"release": w.repo + "|unset|" + w.cache + "|bootstrap|--checkpoint|--message|chore(substrate): kit 1.1.0|",
			}[c.runs]
			code := run(context.Background(), nil, installation{path: w.exe, version: "1.1.0"})
			if got := w.synced(t); code != c.code || got != want {
				t.Fatalf("exit %d with sync %q, want %d with %q", code, got, c.code, want)
			}
		})
	}
}

func TestUpgradeLeavesTheKitRepositoryAlone(t *testing.T) {
	w := newWorld(t, "1.0.0")
	publish(t, "1.1.0", false, "1.1.0")
	write(t, filepath.Join(w.repo, "core", "vendor-source.sh"), "", 0o644)
	if code := w.run(); code != 0 || w.synced(t) != "" {
		t.Fatalf("exit %d, sync %q", code, w.synced(t))
	}
}

func TestUpgradeResumesAnInterruptedSync(t *testing.T) {
	w := newWorld(t, "1.0.0")
	publish(t, "1.0.0", false)
	write(t, filepath.Join(w.repo, ".git", "substrate", "maintenance-receipt.json"), `{"repository":{"status":"applying"}}`, 0o644)
	if code := w.run("--check"); code != exitBehind {
		t.Fatalf("check exit %d, want %d", code, exitBehind)
	}
	if code := w.run(); code != 0 || w.synced(t) == "" {
		t.Fatalf("exit %d, sync %q", code, w.synced(t))
	}
}

func TestUpgradeReportsAFailedSync(t *testing.T) {
	w := newWorld(t, "1.0.0")
	publish(t, "1.1.0", false, "1.1.0")
	t.Setenv("SYNC_EXIT", "7")
	if code := w.run(); code != 7 {
		t.Fatalf("exit %d, want the sync's 7", code)
	}
}

func TestUpgradeKeepsTheCommandWhenTheReleaseIsBad(t *testing.T) {
	cases := map[string]func(t *testing.T){
		"checksum mismatch": func(t *testing.T) { publish(t, "1.1.0", true, "1.1.0") },
		"missing archive":   func(t *testing.T) { publish(t, "1.1.0", false) },
		"no latest release": func(t *testing.T) { t.Setenv("SUBSTRATE_RELEASE_BASE_URL", "http://127.0.0.1:1/download") },
		"latest names text": func(t *testing.T) { publish(t, "ersion", false) },
	}
	for name, serve := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, "1.0.0")
			serve(t)
			if code := w.run(); code != exitRefused {
				t.Errorf("exit %d, want %d", code, exitRefused)
			}
			if read(t, w.exe) != command("1.0.0") || w.synced(t) != "" {
				t.Error("a refused upgrade changed the command or the repository")
			}
		})
	}
}
