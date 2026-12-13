package policy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

type editFields = map[string]any

func patchFields(body string) editFields {
	return editFields{"input": "*** Begin Patch\n" + body + "\n*** End Patch\n"}
}

func rebuildPayload(t *testing.T, tool, cwd, path string, fields editFields) []byte {
	t.Helper()
	input := make(editFields, len(fields)+1)
	for k, v := range fields {
		input[k] = v
	}
	if tool == "edit" || tool == "write" {
		input["path"] = path
	} else {
		input["file_path"] = path
	}
	data, err := json.Marshal(editFields{"tool_name": tool, "cwd": cwd, "tool_input": input})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestOMPAtPrefixedWindowsDrive(t *testing.T) {
	t.Setenv("WSL_DISTRO_NAME", "fixture")
	const want = "/mnt/c/substrate-path-probe/.substrate/VERSION"
	if got := ompEditTargetPath(t.TempDir(), `@C:\substrate-path-probe\unused\..\.substrate\VERSION`); got != want {
		t.Fatalf("prefixed drive target: got %q, want %q", got, want)
	}
}

func TestRebuildEdit(t *testing.T) {
	const (
		file  = "sample.yml"
		move  = "next.yml"
		base  = "alpha\nbeta\n"
		tag   = "0063"
		plain = "alpha\nbeta"
	)
	replace := func(old, next string) editFields { return editFields{"old_string": old, "new_string": next} }
	all := editFields{"old_string": "alpha", "new_string": "gamma", "replace_all": true}
	patch := func(op, diff string) editFields { return editFields{"edits": []editFields{{"op": op, "diff": diff}}} }
	hashline := func(ops string) editFields { return patchFields("[" + file + "#" + tag + "]\n" + ops) }
	for _, tc := range []struct {
		name, tool, before, target, want string
		input                            editFields
	}{
		{"Claude Write", "Write", base, file, "clear\n", editFields{"content": "clear\n"}},
		{"Claude Write new", "Write", "", file, "clear\n", editFields{"content": "clear\n"}},
		{"Claude Edit", "Edit", base, file, "gamma\nbeta\n", replace("alpha", "gamma")},
		{"Claude Edit replace all", "Edit", base + base, file, "gamma\nbeta\ngamma\nbeta\n", all},
		{"Claude Edit empty old", "Edit", "", file, "alpha\n", replace("", "alpha\n")},
		{"Claude MultiEdit", "MultiEdit", base, file, "delta\nbeta\n", editFields{"edits": []editFields{replace("alpha", "gamma"), replace("gamma", "delta")}}},
		{"omp write", "write", base, file, "clear\n", editFields{"content": "clear\n"}},
		{"omp write copies a hashline projection", "write", base, file, "alpha\nbeta\nextra\n", editFields{
			"content": "[sample.yml#0063]\n1:alpha\n2:beta\n3:extra\n", "hashline_display": true,
		}},
		{"omp write keeps a discontinuous line index", "write", base, file, "1:alpha\n42:extra\n", editFields{
			"content": "1:alpha\n42:extra\n", "hashline_display": true,
		}},
		{"omp write outside hashline mode", "write", base, file, "[sample.yml#0063]\n1:alpha\n2:extra\n", editFields{
			"content": "[sample.yml#0063]\n1:alpha\n2:extra\n",
		}},
		{"omp sloppy substring replacement", "edit", base, file, "alpha\nbetamax\n", editFields{"input": "@@:open sample.yml\n@@:find\neta\n@@:rep\netamax\n"}},
		{"omp sloppy single whole word", "edit", base, file, "alpha\ngamma\n", editFields{"input": "@@:open sample.yml\n@@:find\nbeta\n@@:repn\ngamma\n"}},
		{"omp sloppy blank row deletion", "edit", "alpha\n\nbeta\n", file, base, editFields{"input": "@@:open sample.yml\n@@:find\n\n@@:rep\n"}},
		{"omp sloppy insertion beside a substring", "edit", base, file, "alpha\nbeta\ngamma\n", editFields{"input": "@@:open sample.yml\n@@:find\neta\n@@:after\ngamma\n"}},
		{"omp unwrapped hashline", "edit", base, file, "alpha\ngamma\nbeta\n", editFields{"input": "[sample.yml#0063]\nPUT <2:\n+gamma\n"}},
		{"omp replace", "edit", plain, file, "gamma\nbeta", replace("alpha", "gamma")},
		{"omp replace all", "edit", base + base, file, "gamma\nbeta\ngamma\nbeta\n", all},
		{"omp replace batch", "edit", base, file, "delta\nbeta\n", editFields{"edits": []editFields{replace("alpha", "gamma"), replace("gamma", "delta")}}},
		{"omp JSON patch create", "edit", "", file, "gamma\n", patch("create", "gamma")},
		{"omp JSON patch create with prefixes", "edit", "", file, "gamma\ndelta\n", patch("create", "+ gamma\n+delta")},
		{"omp JSON patch update", "edit", base, file, "alpha\ngamma\n", patch("update", "@@ alpha\n alpha\n-beta\n+gamma\n")},
		{"omp JSON patch append", "edit", base, file, base + "gamma\n", patch("update", "@@\n+gamma")},
		{"omp JSON patch metadata", "edit", base, file, "alpha\ngamma\n", patch("update", "--- a/sample.yml\n+++ b/sample.yml\n@@ -2 +2 @@\n-beta\n+gamma")},
		{"omp JSON patch sequence", "edit", base, file, "delta\nbeta\n", editFields{"edits": []editFields{{"diff": "@@\n-alpha\n+gamma"}, {"diff": "@@\n-gamma\n+delta"}}}},
		{"omp JSON patch delete", "edit", base, file, "", editFields{"edits": []editFields{{"op": "delete"}}}},
		{"omp JSON patch rename source", "edit", base, file, "", editFields{"edits": []editFields{{"op": "update", "rename": move, "diff": "@@\n-alpha\n+gamma"}}}},
		{"omp JSON patch rename destination", "edit", base, move, "gamma\nbeta\n", editFields{"edits": []editFields{{"op": "update", "rename": move, "diff": "@@\n-alpha\n+gamma"}}}},
		{"omp apply patch create", "edit", "", move, "gamma\n\ndelta\n", patchFields("*** Add File: next.yml\n+gamma\n+\n+delta")},
		{"omp apply patch delete", "apply_patch", base, file, "", patchFields("*** Delete File: sample.yml")},
		{"omp apply patch update", "edit", base, file, "alpha\ngamma\n", patchFields("*** Update File: other/sample.yml\n@@\n+zeta\n*** Update File: ./sample.yml\n@@ alpha\n-beta\n+gamma")},
		{"omp apply patch matches first", "edit", base + base, file, "alpha\ngamma\n" + base, patchFields("*** Update File: sample.yml\n@@\n-beta\n+gamma")},
		{"omp apply patch end anchor", "edit", base + base, file, base + "alpha\ngamma\n", patchFields("*** Update File: sample.yml\n@@\n-beta\n+gamma\n*** End of File")},
		{"omp apply patch append", "edit", base, file, base + "gamma\n", patchFields("*** Update File: sample.yml\n@@\n+gamma")},
		{"omp apply patch no final newline", "edit", plain, file, "alpha\ngamma", patchFields("*** Update File: sample.yml\n@@ -2 +2 @@\n-beta\n+gamma")},
		{"omp apply patch move source", "edit", base, file, "", patchFields("*** Update File: sample.yml\n*** Move to: next.yml\n@@\n-alpha\n+gamma")},
		{"omp apply patch move destination", "edit", base, move, "gamma\nbeta\n", patchFields("*** Update File: sample.yml\n*** Move to: next.yml\n@@\n-alpha\n+gamma")},
		{"omp apply patch move alone", "edit", base, move, base, patchFields("*** Update File: sample.yml\n*** Move to: next.yml")},
		{"omp hashline range", "edit", base, file, "gamma\n\n+delta\n", hashline("PUT 1.=2:\n+gamma\n+\n++delta")},
		{"omp hashline gaps", "edit", base, file, "first\nalpha\nmiddle\nbeta\nlast\n", hashline("PUT >$:\n+last\nPUT <1:\n+first\nPUT >1:\n+middle")},
		{"omp hashline no final newline", "edit", plain, file, plain + "\ngamma", patchFields("[sample.yml#B07E]\nPUT >$:\n+gamma")},
		{"omp hashline alternate field", "edit", base, file, "alpha\ngamma\nbeta\n", editFields{"_input": "*** Begin Patch\n[sample.yml#0063]  \nPUT <2:\n+gamma\n*** End Patch\n"}},
		{"omp hashline cut", "edit", base, file, "beta\n", hashline("CUT 1.=1")},
		{"omp hashline paste named", "edit", base, file, "beta\nalpha\n", hashline("CUT 1.=1 @word\nPUT >2 @word")},
		{"omp hashline paste named into range", "edit", base, file, "alpha\n", hashline("CUT 1.=1 @word\nPUT 2.=2 @word")},
		{"omp hashline paste anonymous", "edit", base, file, "beta\nalpha\n", hashline("CUT 2.=2\nPUT <1")},
		{"omp hashline remove", "edit", base, file, "", hashline("REM")},
		{"omp hashline move", "edit", base, move, "gamma\nbeta\n", hashline("PUT 1.=1:\n+gamma\nMV next.yml")},
		{"omp hashline tag with whitespace", "edit", "alpha  \nbeta\t\ncharlie\n", file, "alpha  \nbeta\t\ndelta\n", patchFields("[sample.yml#5E0E]\nPUT 3.=3:\n+delta")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.before != "" {
				if err := os.WriteFile(filepath.Join(root, file), []byte(tc.before), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(root, tc.target)
			input := rebuildPayload(t, tc.tool, root, file, tc.input)
			before, after, source, certain := RebuildEdit(path, input)
			wantBefore := tc.before
			if tc.target != file && source == "" {
				wantBefore = ""
			}
			if !certain || before != wantBefore || after != tc.want {
				t.Fatalf("got before=%q after=%q certain=%v; want before=%q after=%q certain", before, after, certain, wantBefore, tc.want)
			}
		})
	}
}

func TestRebuildEditUncertain(t *testing.T) {
	root := t.TempDir()
	const base = "alpha\nbeta\n"
	for file, text := range map[string]string{"sample.yml": base, "repeat.yml": base + base, "windows.yml": "alpha\r\nbeta\r\n"} {
		if err := os.WriteFile(filepath.Join(root, file), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "directory.yml"), 0o700); err != nil {
		t.Fatal(err)
	}
	const section = "[sample.yml#0063]\n"
	for _, tc := range []struct {
		name, tool, file string
		input            editFields
	}{
		{"Claude Edit empty new string", "Edit", "sample.yml", editFields{"old_string": "alpha", "new_string": ""}},
		{"Claude Edit empty new string with newline", "Edit", "sample.yml", editFields{"old_string": "alpha\n", "new_string": ""}},
		{"Claude Edit empty new string replace all", "Edit", "repeat.yml", editFields{"old_string": "alpha", "new_string": "", "replace_all": true}},
		{"Claude MultiEdit contains a deletion", "MultiEdit", "sample.yml", editFields{"edits": []editFields{{"old_string": "alpha", "new_string": ""}, {"old_string": "beta", "new_string": "gamma"}}}},
		{"omp numbered write needs session snapshot evidence", "write", "sample.yml", editFields{"content": "1:alpha\n2:beta\n3:extra\n", "hashline_display": true}},
		{"missing old string", "Edit", "sample.yml", editFields{"old_string": "absent", "new_string": "present"}},
		{"missing old string replace all", "Edit", "sample.yml", editFields{"old_string": "absent", "new_string": "present", "replace_all": true}},
		{"ambiguous replacement", "edit", "repeat.yml", editFields{"old_string": "alpha", "new_string": "present"}},
		{"one missing MultiEdit entry", "MultiEdit", "sample.yml", editFields{"edits": []editFields{{"old_string": "alpha", "new_string": "gamma"}, {"old_string": "alpha", "new_string": "delta"}}}},
		{"CRLF replacement", "Edit", "windows.yml", editFields{"old_string": "alpha\nbeta", "new_string": "present"}},
		{"CRLF write", "Write", "windows.yml", editFields{"content": "present\n"}},
		{"CRLF move source", "edit", "next.yml", patchFields("*** Update File: windows.yml\n*** Move to: next.yml")},
		{"NotebookEdit", "NotebookEdit", "sample.yml", editFields{"content": "present\n"}},
		{"unknown tool", "unknown", "sample.yml", editFields{"content": "present\n"}},
		{"before not readable", "Write", "directory.yml", editFields{"content": "present\n"}},
		{"section missing", "edit", "sample.yml", patchFields("[other.yml#0063]\nPUT >$:\n+present")},
		{"section not unique", "edit", "sample.yml", patchFields(section + "PUT >$:\n+present\n[./sample.yml#0063]\nPUT >$:\n+again")},
		{"apply patch section not unique", "edit", "sample.yml", patchFields("*** Update File: sample.yml\n@@\n+present\n*** Update File: sample.yml\n@@\n+again")},
		{"envelope unfinished", "edit", "sample.yml", editFields{"input": "*** Begin Patch\n" + section + "PUT >$:\n+present"}},
		{"stale hash", "edit", "sample.yml", patchFields("[sample.yml#A1B2]\nPUT >$:\n+present")},
		{"hashline missing anchor", "edit", "sample.yml", patchFields(section + "PUT 4.=4:\n+present")},
		{"hashline overlapping ranges", "edit", "sample.yml", patchFields(section + "PUT 1.=2:\n+present\nCUT 2.=2")},
		{"hashline missing body", "edit", "sample.yml", patchFields(section + "PUT >$:")},
		{"hashline malformed body", "edit", "sample.yml", patchFields(section + "PUT >$:\npresent")},
		{"hashline unavailable register", "edit", "sample.yml", patchFields(section + "PUT >$ @previous")},
		{"hashline ambiguous anonymous paste", "edit", "sample.yml", patchFields(section + "CUT 1.=1\nCUT 2.=2\nPUT >$")},
		{"hashline syntax block", "edit", "sample.yml", patchFields(section + "PUT 1*:\n+present")},
		{"unmatched line diff", "edit", "sample.yml", editFields{"edits": []editFields{{"op": "update", "diff": "@@\n-absent\n+present"}}}},
		{"partially matched line diff", "edit", "sample.yml", patchFields("*** Update File: sample.yml\n@@\n-alpha\n+present\n@@\n-absent\n+again")},
		{"line diff with unmatched context", "edit", "sample.yml", patchFields("*** Update File: sample.yml\n@@ absent\n-beta\n+present")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, certain := RebuildEdit(filepath.Join(root, tc.file), rebuildPayload(t, tc.tool, root, tc.file, tc.input)); certain {
				t.Fatal("unexpected certain rebuild")
			}
		})
	}
	input := rebuildPayload(t, "write", root, "sample.yml", editFields{"content": "present\n"})
	if _, _, _, certain := RebuildEdit(filepath.Join(root, "repeat.yml"), input); certain {
		t.Fatal("write was rebuilt for a different path")
	}
}

func TestRebuildEditUsesPhysicalWorkingDirectory(t *testing.T) {
	root := t.TempDir()
	alias := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "sample.yml")
	if err := os.WriteFile(file, []byte("alpha\nbeta\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tool  string
		input editFields
	}{
		{"write", editFields{"content": "alpha\ngamma\n"}},
		{"edit", editFields{"old_string": "beta", "new_string": "gamma"}},
		{"edit", patchFields("[sample.yml#0063]\nPUT 2.=2:\n+gamma")},
	} {
		_, after, _, certain := RebuildEdit(file, rebuildPayload(t, tc.tool, alias, "sample.yml", tc.input))
		if !certain || after != "alpha\ngamma\n" {
			t.Errorf("%v via symlinked cwd: rebuilt %q, certain=%v", tc.input, after, certain)
		}
	}
}
