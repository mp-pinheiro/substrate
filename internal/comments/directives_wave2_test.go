package comments

import (
	"slices"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestLicenseHeaderRecognizesOnlyLicenseLines(t *testing.T) {
	const apache = "# Copyright 2020 Google LLC\n#\n" + "# Licensed under the Apache License, Version 2.0 (the \"License\");\n" + "# you may not use this file except in compliance with the License.\n" + "# You may obtain a copy of the License at\n#\n" + "#     http://www.apache.org/licenses/LICENSE-2.0\n#\n" + "# Unless required by applicable law or agreed to in writing, software\n" + "# distributed under the License is distributed on an \"AS IS\" BASIS,\n" + "# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.\n" + "# See the License for the specific language governing permissions and\n" + "# limitations under the License.\n"
	for _, tc := range []struct {
		name, profile, path, src string
		want                     []int
	}{
		{"Apache", "python", "a.py", apache + "import os\n", nil},
		{"prose amid Apache", "python", "a.py", strings.Replace(apache, "#\n#     http", "# This module retries requests on reconnect.\n#     http", 1) + "import os\n", []int{6}},
		{"Go BSD", "go", "a.go", "// Copyright 2009 The Go Authors. All rights reserved.\n" + "// Use of this source code is governed by a BSD-style\n" + "// license that can be found in the LICENSE file.\n\npackage a\n", nil},
		{"BSD clause", "cpp", "a.cpp", "// Redistribution and use in source and binary forms, with or without modification,\n" + "// are permitted provided that the following conditions are met:\n\n" + "// 1. Redistributions of source code must retain the above copyright notice, this\n" + "// list of conditions and the following disclaimer.\nint x;\n", nil},
		{"GPL", "cpp", "a.cpp", "// This file is part of Foo.\n\n" + "// Foo is free software: you can redistribute it and/or modify\n" + "// it under the terms of the GNU General Public License as published by\n" + "// the Free Software Foundation, either version 3 of the License, or\n" + "// (at your option) any later version.\nint x;\n", nil},
		{"LGPL", "cpp", "a.cpp", "// GNU Lesser General Public License\n" + "// This library is free software: you can redistribute it and/or modify\n" + "// it under the terms of the GNU Lesser General Public License as published by\n" + "// the Free Software Foundation, either version 3 of the License, or\n" + "// (at your option) any later version.\nint x;\n", nil},
		{"AGPL", "cpp", "a.cpp", "// GNU Affero General Public License\n" + "// This program is free software: you can redistribute it and/or modify\n" + "// it under the terms of the GNU Affero General Public License as published by\n" + "// the Free Software Foundation, either version 3 of the License, or\n" + "// (at your option) any later version.\nint x;\n", nil},
		{"MIT", "shell", "a.sh", "#!/usr/bin/env bash\n# MIT License\n#\n# Copyright (c) 2026 Acme Corp.\n#\n" + "# Permission is hereby granted, free of charge, to any person obtaining a copy\n" + "# of this software and associated documentation files (the \"Software\"), to deal\n" + "# in the Software without restriction.\ntrue\n", nil},
		{"MPL", "typescript", "a.ts", "/* This Source Code Form is subject to the terms of the Mozilla Public\n" + " * License, v. 2.0. If a copy of the MPL was not distributed with this\n" + " * file, You can obtain one at https://mozilla.org/MPL/2.0/. */\nexport const value = 1;\n", nil},
		{"ISC", "python", "a.py", "# ISC License\n# Copyright 2026 Acme, Inc.\n" + "# Permission to use, copy, modify, and/or distribute this software for any\n" + "# purpose with or without fee is hereby granted, provided that the above\n" + "# copyright notice and this permission notice appear in all copies.\npass\n", nil},
		{"preserved inline", "typescript", "a.ts", "/*! Copyright 2026 Acme Corp. Licensed under the MIT License. */\nexport const value = 1;\n", nil},
		{"preserved block", "typescript", "a.ts", "/*!\n * Copyright 2026 Acme Corp.\n * Licensed under the MIT License.\n */\nexport const value = 1;\n", nil},
		{"JSDoc license", "typescript", "a.ts", "/** @license MIT */\nexport const value = 1;\n", nil},
		{"prose directly below notice", "go", "a.go", "// Licensed under the Apache License, Version 2.0.\n" + "// The vendor drops packets, so we retry twice.\npackage a\n", []int{2}},
		{"prose on notice line", "python", "a.py", "# Licensed under the MIT License. The vendor drops packets.\npass\n", []int{1}},
		{"prose after copyright", "python", "a.py", "# Copyright 2026 Acme. The vendor drops packets.\npass\n", []int{1}},
		{"prose after company suffix", "python", "a.py", "# Copyright 2026 Acme Corp. We retry twice here.\npass\n", []int{1}},
		{"SPDX is not a prose label", "python", "a.py", "# SPDX-FileCopyrightText: The vendor drops packets.\npass\n", []int{1}},
		{"SPDX malformed expression", "python", "a.py", "# SPDX-License-Identifier: ((MIT AND Apache-2.0)\npass\n", []int{1}},
		{"SPDX and undated holder", "python", "a.py", "# SPDX-License-Identifier: (MIT OR Apache-2.0)\n" + "# SPDX-FileCopyrightText: Contributors to Example Project <https://example.com>\npass\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertPolicyLines(t, tc.profile, config.PolicyDirectives, tc.path, tc.src, tc.want)
		})
	}
}

func TestIntentClassifiesDirectiveReasons(t *testing.T) {
	for _, tc := range []struct {
		profile, path, src, rule string
		line                     int
	}{
		{"python", "a.py", "import os\nx = os.sep # type: ignore[assignment] # TODO: fix the stub properly\n", "todo-chatter", 2},
		{"python", "a.py", "import os\nx = os.sep # noqa: F401 # Now we parse the header\n", "narration", 2},
		{"python", "a.py", "import os\nx = os.sep # pyre-fixme[16]: TODO: fix the stub\n", "todo-chatter", 2},
		{"go", "a.go", "package a\n\nvar x = 1 //nolint:gosec // Now we parse the header\n", "narration", 3},
		{"shell", "a.sh", "x=1\n# shellcheck disable=SC2086 # TODO quote this later\necho $x\n", "todo-chatter", 2},
		{"typescript", "a.ts", "export const a = 1;\n// eslint-disable-next-line -- Now we parse the header\nexport const b = a;\n", "narration", 2},
		{"typescript", "a.ts", "export const a = 1;\n// oxlint-disable-next-line no-console - Now we parse the header\nexport const b = a;\n", "narration", 2},
		{"typescript", "a.ts", "export const a = 1;\n// @ts-ignore: TODO: replace this cast\nexport const b = a;\n", "todo-chatter", 2},
		{"cpp", "a.cpp", "int x;\n// NOLINT: Now we parse the header\nint y;\n", "narration", 2},
		{"cpp", "a.cpp", "void f(int x) {\n switch (x) {\n case 1:\n  x++;\n  /* fall through - Now we parse the header */\n default:\n  break;\n }\n}\n", "narration", 5},
	} {
		t.Run(tc.path+tc.rule, func(t *testing.T) {
			scanner, lm, _ := profileScanner(t, tc.profile)
			got := scanCommentFixture(t, scanner, lm, tc.path, tc.src)
			if len(got.Findings) != 1 || got.Findings[0].Line != tc.line || got.Findings[0].Rule != tc.rule || len(Introduced(got, FileScan{})) != 1 {
				t.Errorf("%s: expected blocking %s at %d, got %v", tc.src, tc.rule, tc.line, got.Findings)
			}
		})
	}
}

func TestCgoPreamblesAreSelectedByGoAttachment(t *testing.T) {
	const block = "/*\n#include <stdlib.h>\n#include <string.h>\nstatic int twice(int x) { return 2 * x; }\n*/\n"
	const line = "// #include <stdlib.h>\n// #include <string.h>\n// #cgo LDFLAGS: -lm\n"
	for _, policy := range []string{config.PolicyIntent, config.PolicyDirectives} {
		for _, source := range []string{
			"package a\n\n" + block + "import \"C\"\n\nfunc F() { C.twice(2) }\n",
			"package a\n\n" + line + "import \"C\"\n",
			"package a\n\nimport (\n" + block + "\"C\"\n\"fmt\"\n)\n",
		} {
			assertPolicyLines(t, "go", policy, "a.go", source, nil)
		}
	}
	assertPolicyLines(t, "go", config.PolicyDirectives, "a.go", "package a\n\n"+block+"\nimport \"C\"\n", []int{4})
	assertPolicyLines(t, "go", config.PolicyDirectives, "a.go", "package a\n\n"+block+"import \"fmt\"\n", []int{4})
}

func TestMoreRealDirectives(t *testing.T) {
	for _, tc := range []struct{ name, profile, path, src string }{
		{"spaced nolint", "go", "a.go", "package a\nvar x = 1 // nolint:gosec\n"},
		{"Go deprecation", "go", "a.go", "package a\n\n// Deprecated: use New instead.\nfunc Old() {}\n"},
		{"Go debug", "go", "main.go", "//go:debug panicnil=1\npackage main\nfunc main() {}\n"},
		{"Go wasm import", "go", "a.go", "package a\n\n//go:wasmimport env log\nfunc log(x int32)\n"},
		{"revive", "go", "a.go", "package a\n\n//revive:disable-next-line:exported Required by the ABI\nfunc F() {}\n"},
		{"luacheck options", "lua", "a.lua", "local function f(a) -- luacheck: no unused args, no max line length\nreturn 1\nend\nreturn f\n"},
		{"Pyre reason", "python", "a.py", "x = f() # pyre-fixme[16]: dynamic attribute\n"},
		{"Coverage rationale", "python", "a.py", "def f(): # pragma: no cover - platform specific\n    return 1\n"},
		{"Prettier YAML", "base", "a.yml", "# prettier-ignore\nkey:   value\n"},
		{"Biome file", "typescript", "a.ts", "// biome-ignore-all lint/suspicious/noExplicitAny: generated bindings\nexport const value: any = 1;\n"},
		{"Oxlint rationale", "typescript", "a.ts", "// oxlint-disable-next-line no-console - debug fixture\nconsole.log(1);\n"},
		{"Flow header", "typescript", "a.js", "// @flow\nexport const value = 1;\n"},
		{"Jest environment", "typescript", "a.test.ts", "/**\n * @jest-environment jsdom\n */\nexport const value = 1;\n"},
		{"Vitest environment", "typescript", "a.test.ts", "// @vitest-environment jsdom\nexport const value = 1;\n"},
		{"Vite import", "typescript", "a.ts", "export const p = import(/* @vite-ignore */ './fixture');\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertPolicyLines(t, tc.profile, config.PolicyDirectives, tc.path, tc.src, nil)
		})
	}
}

func TestDirectivePayloadSyntaxAndSites(t *testing.T) {
	for _, tc := range []struct {
		profile, path, src string
		want               []int
	}{
		{"typescript", "a.ts", "/** @type {The vendor drops packets, so we retry twice} */\nexport const value = 1;\n", []int{1}},
		{"typescript", "a.ts", "/** @satisfies {Record<string, readonly (number | undefined)[]>} */\nexport const value = {};\n", nil},
		{"typescript", "a.ts", "/** @type {|} */\nexport const value = 1;\n", []int{1}},
		{"lua", "a.lua", "---@type number,,integer\nlocal value = 1\nreturn value\n", []int{1}},
		{"lua", "a.lua", "---@alias Reason 'connection lost' | 'server busy'\nlocal value = 1\nreturn value\n", nil},
		{"python", "a.py", "# /// script\n# # The vendor drops packets, so we retry twice.\n# dependencies = []\n# ///\npass\n", []int{2}},
		{"python", "a.py", "# /// script\n# [tool.app]\n# note = \"That # belongs to the string\"\n# ///\npass\n", nil},
		{"python", "a.py", "import os # noqa: F401 # The vendor drops the first connection.\n", []int{1}},
		{"python", "a.py", "import os # type: ignore # noqa: F401 # The vendor drops the first connection.\n", []int{1}},
		{"python", "a.py", "import os # type: ignore # noqa: F401\n", nil},
		{"shell", "a.sh", "x=1\n# shellcheck disable=SC2086 # The vendor drops the first connection.\necho $x\n", []int{2}},
		{"typescript", "a.ts", "/* webpackChunkName: 'fixture' */\nexport const value = 1;\n", []int{1}},
		{"typescript", "a.ts", "export const p = import(\n /* webpackChunkName: 'fixture' */\n './fixture'\n);\n", nil},
		{"typescript", "a.ts", "export const p = import(\n // webpackChunkName: 'fixture'\n './fixture'\n);\n", nil},
		{"typescript", "a.ts", "export const p = import(/* webpackMode: 'lazy', webpackChunkName: 'fixture' */ './fixture');\n", nil},
		{"typescript", "a.ts", "export const p = import(/* webpackChunkName: true */ './fixture');\n", []int{1}},
		{"typescript", "a.ts", "export const p = import(/** webpackChunkName: 'fixture' */ './fixture');\n", []int{1}},
		{"typescript", "a.ts", "export const p = loader.import(/* @vite-ignore */ './fixture');\n", []int{1}},
		{"typescript", "a.ts", "export const value = 1;\n// biome-ignore-all lint/suspicious/noExplicitAny: file exemptions only\n", []int{2}},
		{"go", "a.go", "package a\nvar value = 1\n//go:debug panicnil=1\n", []int{3}},
	} {
		assertPolicyLines(t, tc.profile, config.PolicyDirectives, tc.path, tc.src, tc.want)
	}
}

func TestIntentRetainsLegacyRemovalNoteExemption(t *testing.T) {
	const source = "name: x\n# TODO: remove in v2\nother: y\n"
	assertPolicyLines(t, "base", config.PolicyIntent, "a.yml", source, nil)
	assertPolicyLines(t, "base", config.PolicyDirectives, "a.yml", source, []int{2})
	scanner, lm, _ := profileScanner(t, "base")
	scanner.Scoped = false
	if got := scanCommentFixture(t, scanner, lm, "a.yml", source); len(got.Findings) != 0 {
		t.Errorf("legacy TODO exemption changed: %v", got.Findings)
	}
}

func assertPolicyLines(t *testing.T, profile, policy, path, source string, want []int) {
	t.Helper()
	scanner, lm, _ := profileScanner(t, profile)
	scanner.cfg.Comment.Policy = policy
	got := scanCommentFixture(t, scanner, lm, path, source)
	var lines []int
	for _, f := range got.Findings {
		if f.Mode == config.ModeBlock {
			lines = append(lines, f.Line)
		}
	}
	if !slices.Equal(lines, want) {
		t.Errorf("%s (%s), %q: got %v; want blocking lines %v", path, policy, source, got.Findings, want)
	}
}
