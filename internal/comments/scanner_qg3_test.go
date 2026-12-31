package comments

import (
	"context"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestIntentTaggedAndMarkedRuns(t *testing.T) {
	cfg, err := config.ParseConfig("substrate.json", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ label, profile, path, source string }{
		{"safety continuation", "go", "a.go", "package a\n\nfunc f() int {\n\tx := 1\n\t" + qgSlash + " SAFETY: the buffer is pinned for the lifetime of the call;\n\t" + qgSlash + " this is why the pointer may cross the cgo boundary.\n\treturn x\n}\n"},
		{"why continuation", "python", "a.py", "def f():\n    items = []\n    while cursor:\n        # WHY: the upstream API caps pages at 100 items, so\n        # fetch them in batches until the cursor is empty.\n        fetch()\n"},
		{"marker continuation", "python", "a.py", "x = 1\n" + qgHash + " gate:allow-comment Vendor code retries on disconnect,\n" + qgHash + " then recovers the stream on the next event.\ny = 2\n"},
		{"allow-tag run boundary", "python", "a.py", "x = 1\n" + qgHash + " The connection does not survive a restart.\n" + qgHash + " WHY: the client needs the same sequence number.\n" + qgHash + " Cached entries are keyed by the old handle.\n" + qgHash + " The key stays stable across a reconnect.\ny = 2\n"},
		{"marker run boundary", "python", "a.py", "x = 1\n" + qgHash + " The connection does not survive a restart.\n" + qgHash + " gate:allow-comment\n" + qgHash + " Cached entries are keyed by the old handle.\n" + qgHash + " The key stays stable across a reconnect.\ny = 2\n"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			s, lm, _ := profileScanner(t, tc.profile)
			s.cfg = cfg
			got := scanCommentFixture(t, s, lm, tc.path, tc.source)
			if added := Introduced(got, FileScan{}); len(added) != 0 {
				t.Errorf("continuation or run boundary was not preserved: %v", added)
			}
		})
	}
}

func TestBlockDocsOutsideStatementLists(t *testing.T) {
	const doc = "/" + "** Return the cached value without a network call. */"
	const multiline = "/" + "**\n * Waits for the function to return a truthy value.\n * The interval defaults to animation frames,\n * which pause in background tabs.\n */"
	for _, tc := range []struct {
		name, profile, path, source string
		docs                        int
	}{
		{"decorated method", "typescript", "frame.ts", "export class Frame {\n  " + multiline + "\n  @throwIfDetached\n  async waitFor(): Promise<void> {}\n}\n", 1},
		{"enum and object fields", "typescript", "config.ts", "export enum Cache {\n  " + doc + "\n  Warm,\n}\nexport const options = {\n  " + multiline + "\n  timeout: 1,\n};\n", 2},
		{"class and constructor fields", "typescript", "config.ts", "abstract class Config {\n  " + doc + "\n  abstract read(): number;\n  constructor(\n    " + doc + "\n    public readonly cache: number,\n  ) {}\n}\n", 2},
		{"JavaScript fields and CommonJS exports", "typescript", "cache.js", "class Cache {\n  " + doc + "\n  value = 1;\n}\n" + multiline + "\nexports.Cache = Cache;\n", 2},
		{"macro and enumerator", "cpp", "retry.h", multiline + "\n#define RETRY_TIMEOUT 10\nenum Retry {\n  " + doc + "\n  Fast,\n  Slow, /" + "**< Longer wait for recovery. */\n};\n", 3},
		{"blank line", "typescript", "gap.ts", "const x = 1;\n" + doc + "\n\nexport const result = x;\n", 1},
		{"line mode", "sql", "query.sql", "SELECT 1;\n" + doc + "\nSELECT 2;\n", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, lm, _ := profileScanner(t, tc.profile)
			s.cfg.Comment.DocComments = config.DocCommentsAllowed
			for _, policy := range []string{config.PolicyIntent, config.PolicyDirectives} {
				s.cfg.Comment.Policy = policy
				got := scanCommentFixture(t, s, lm, tc.path, tc.source)
				if len(got.Docs) != tc.docs || len(Introduced(got, FileScan{})) != 0 {
					t.Errorf("%s: got %d doc spans and findings %v, want %d doc spans and no refusals", policy, len(got.Docs), got.Findings, tc.docs)
				}
			}
		})
	}
	assertPolicyLines(t, "typescript", config.PolicyIntent, "switch.ts", "function f(x: number) {\n  switch (x) {\n    case 0:\n      /"+"** TODO: handle missing value */\n      return 0;\n  }\n}\n", []int{4})
}

func TestKubernetesMarkersRequireKnownNamesAndSites(t *testing.T) {
	const source = "package sample\n\n" + qgSlash + " +note=\"This text isn't a registered generator marker.\"\nvar n = 1\n\nfunc f() {\n  " + qgSlash + " +kubebuilder:object:root=true\n  println(n)\n  " + qgSlash + " +Now-we-loop-over-the-items-and-return-the-first-match\n  println(n)\n}\n\nvar values = []int{\n  " + qgSlash + " +listType=map\n  1,\n}\n"
	assertPolicyLines(t, "go", config.PolicyDirectives, "markers.go", source, []int{3, 7, 9, 14})
	const valid = qgSlash + " +k8s:deepcopy-gen=package\n" + qgSlash + " +groupName=cache.example.org\n\npackage sample\n\n" + qgSlash + " +genclient\n" + qgSlash + " +operator-sdk:gen-csv:customresourcedefinitions.displayName=\"Cache App\"\n" + qgSlash + " +controllertools:marker:generateHelp:category=\"CRD processing\"\ntype Cache struct {\n  " + qgSlash + " +listType=map\n  " + qgSlash + " +listMapKey=name\n\n  " + qgSlash + " +optional\n  Entries []Entry\n}\n\ntype Entry struct{ Name string }\n"
	assertPolicyLines(t, "go", config.PolicyDirectives, "markers.go", valid, nil)
}

func TestReactCompilerAndConvexPrologues(t *testing.T) {
	const source = "'use node';\n'use memo';\nexport async function run() {\n  'use no memo';\n  return 42;\n}\nexport function other() {\n  'use no forget';\n  return 7;\n}\nexport function force() {\n  'use forget';\n  return 8;\n}\n"
	for _, policy := range []string{config.PolicyIntent, config.PolicyDirectives} {
		assertPolicyLines(t, "typescript", policy, "actions.ts", source, nil)
	}
	assertPolicyLines(t, "typescript", config.PolicyDirectives, "bad.ts", "function run() {\n  'use node';\n  return 1;\n}\nconst x = 1;\n'use no memo';\n", []int{2, 6})
}

func TestX11SupplierNotices(t *testing.T) {
	const before = "/" + "*\n * Copyright 2013 Red Hat\n * All Rights Reserved.\n *\n * Permission is hereby granted, free of charge, to any person obtaining a\n * copy of this software and associated documentation files (the \"Software\"),\n * to deal in the Software without restriction, including without limitation\n * the rights to use, copy, modify, merge, publish, distribute, sublicense,\n * and/or sell copies of the Software, and to permit persons to whom the\n * Software is furnished to do so, subject to the following conditions:\n *\n * The above copyright notice and this permission notice (including the next\n * paragraph) shall be included in all copies or substantial portions of the\n * Software.\n *\n * THE SOFTWARE IS PROVIDED \"AS IS\", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR\n * IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,\n * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT.  IN NO EVENT SHALL\n * "
	const after = " AND/OR ITS SUPPLIERS BE LIABLE FOR ANY CLAIM, DAMAGES OR\n * OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE,\n * ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR\n * OTHER DEALINGS IN THE SOFTWARE.\n */\nint x;\n"
	for _, tc := range []struct{ holder, source string }{
		{"THE AUTHORS", "libdrm/virtgpu_drm.h"},
		{"THE COPYRIGHT HOLDERS, AUTHORS", "libdrm/radeon_cs.h"},
		{"TUNGSTEN GRAPHICS", "libdrm/i915_drm.h"},
		{"PRECISION INSIGHT", "libdrm/r128_drm.h"},
		{"VA LINUX SYSTEMS", "libdrm/nouveau_drm.h"},
		{"VIA, S3 GRAPHICS,", "libdrm/via_drm.h"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			for _, warranty := range []string{before, strings.Replace(before, "NONINFRINGEMENT", "NON-INFRINGEMENT", 1)} {
				assertPolicyLines(t, "cpp", config.PolicyDirectives, "virt.h", warranty+tc.holder+after, nil)
				assertPolicyLines(t, "cpp", config.PolicyIntent, "virt.h", warranty+tc.holder+after, nil)
			}
		})
	}
	assertPolicyLines(t, "cpp", config.PolicyDirectives, "bad.h", before+"the vendor drops packets during boot"+after, []int{19})
}

func TestLuaDocsMustPrecedeTopLevelBindings(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		lines        []int
	}{
		{"local declaration", qgDash + "-Caches the default answer.\nlocal answer = 42\nreturn answer\n", nil},
		{"global declaration", qgDash + "-Caches the default answer.\nanswer = 42\n", nil},
		{"function body", "local function f()\n  local base = 40\n  " + qgDash + "-Caches the default answer.\n  local answer = base + 2\n  return answer\nend\n", []int{3}},
		{"detached before function", qgDash + "-Explains the cache here.\n\nlocal function f() return 42 end\nreturn f\n", []int{1}},
		{"expression rather than declaration", qgDash + "-Explains the cache here.\nf()\nreturn 42\n", []int{1}},
		{"code between two docs", qgDash + "-Explains the cache here.\nf()\n" + qgDash + "-Caches the default answer.\nlocal answer = 42\nreturn answer\n", []int{1}},
		{"carriage return inside the doc", qgDash + "-Explains the cache here.\r" + qgDash + "-Caches the default answer.\nlocal answer = 42\nreturn answer\n", nil},
		{"four dashes above a doc", qgDash + "--Explains the cache here.\n" + qgDash + "-Caches the default answer.\nlocal answer = 42\nreturn answer\n", []int{1}},
		{"empty statement before the declaration", qgDash + "-Explains the cache here.\n;\nlocal answer = 42\nreturn answer\n", []int{1}},
		{"after final return", "return 42\n" + qgDash + "-TODO: revise the computation.\n", []int{2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, lm, _ := profileScanner(t, "lua")
			s.cfg.Comment.Policy = config.PolicyDirectives
			s.cfg.Comment.DocComments = config.DocCommentsAllowed
			assertAuthoredLines(t, scanCommentFixture(t, s, lm, "sample.lua", tc.source), tc.lines...)
		})
	}
}

func TestGNUEnvScriptClaimsAreScoped(t *testing.T) {
	cfg, err := config.ParseConfig("substrate.json", []byte(`{"comment":{"policy":"directives"}}`))
	if err != nil {
		t.Fatal(err)
	}
	lm, err := config.ParseLangMap("langmap.json", []byte(`{"__shebang__":[{"match":["bash"],"entry":{"mode":"line","markers":["#"],"profile":"shell"}}]}`), 1)
	if err != nil {
		t.Fatal(err)
	}
	s := NewScanner(cfg)
	for _, suffix := range []string{
		"-S bash -e",
		`--split-string=-i -u TERM --chdir=/tmp "/usr/bin/bash" -e`,
		`-viS --argv0=script PATH=${PATH} bash`,
		`-S - -only=value /usr/bin/bash`,
		`-S -- - -only=value /usr/bin/bash`,
		`-S bash\_-e`,
	} {
		t.Run(suffix, func(t *testing.T) {
			src := []byte("#!/usr/bin/env " + suffix + "\n" + qgHash + " TODO: fix later\nprintf ready\n")
			s.Scoped = true
			got, err := s.Scan(context.Background(), lm, "tool", src)
			if err != nil {
				t.Fatal(err)
			}
			assertAuthoredLines(t, got, 2)
			s.Scoped = false
			got, err = s.Scan(context.Background(), lm, "tool", src)
			if err != nil || len(got.Findings) != 0 {
				t.Errorf("0.x now scans the option form: %+v, %v", got, err)
			}
		})
	}
}
