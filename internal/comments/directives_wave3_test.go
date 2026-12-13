package comments

import (
	"os"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestCanonicalLicenseHeaders(t *testing.T) {
	check := func(t *testing.T, notice string, want []int) {
		t.Helper()
		notice = strings.TrimSuffix(notice, "\n")
		source := "# " + strings.ReplaceAll(notice, "\n", "\n# ") + "\n\nprintf '%s\\n' ready\n"
		assertPolicyLines(t, "shell", config.PolicyDirectives, "a.sh", source, want)
	}
	for _, name := range []string{"apache-asf", "gpl-2.0", "lgpl-2.1", "mpl-2.0", "mit-forgejo", "bsd-3-gofed", "bsd-regents"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile("testdata/license-headers/" + name + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			notice := string(data)
			check(t, notice, nil)
			switch name {
			case "gpl-2.0":
				legacy := strings.Replace(notice, "51 Franklin Street, Fifth Floor, Boston, MA 02110-1301 USA.", "59 Temple Place, Suite 330, Boston, MA 02111-1307 USA.", 1)
				check(t, legacy, nil)
			case "mit-forgejo":
				check(t, strings.Replace(notice, "MIT License", "The MIT License (MIT)\n====================", 1), nil)
			case "bsd-3-gofed":
				prose := strings.Replace(notice, "are met:", "are met:\nNow we retry twice because the vendor drops the first packet.", 1)
				check(t, prose, []int{7})
				variant := strings.NewReplacer("the copyright holder nor", "Google\nInc. nor", "THE COPYRIGHT HOLDER OR", "THE COPYRIGHT OWNER OR").Replace(notice)
				check(t, variant, nil)
				check(t, strings.Replace(notice, "the copyright holder nor", "the {organization} nor", 1), nil)
				carrier := strings.Replace(notice, "the copyright holder nor", "the vendor drops the first packet nor", 1)
				check(t, carrier, []int{15})
			}
		})
	}
	t.Run("short words without a license", func(t *testing.T) {
		check(t, "SOFTWARE.", []int{1})
	})
}

func TestDeprecatedContinuationUsesIntentRules(t *testing.T) {
	const source = "package a\n\n// Old returns one.\n//\n// Deprecated: use New instead.\n" + "// Now we parse the header before returning.\n// TODO fix the parser\nfunc Old() int { return 1 }\n\nfunc New() int { return 2 }\n"
	assertPolicyLines(t, "go", config.PolicyIntent, "a.go", source, []int{5, 7})
	assertPolicyLines(t, "go", config.PolicyDirectives, "a.go", source, []int{3})
}

func TestCopyrightHolderIsNotProse(t *testing.T) {
	blocked := []int{1}
	for _, tc := range []struct {
		notice string
		want   []int
	}{
		{"Copyright 2026 the vendor drops the first packet so we retry twice", blocked},
		{"Copyright (c) 2026 callers must hold the lock for the full operation.", blocked},
		{"SPDX-FileCopyrightText: 2026 the vendor drops the first packet", blocked},
		{"Copyright 2026 Acme Inc. The vendor drops the first packet.", blocked},
		{"Copyright 2026 The gVisor Authors. The vendor drops the first packet.", blocked},
		{"Copyright 2026 the and of", blocked},
		{"Copyright 2026", blocked},
		{"Copyright 2026 <https://example.org/project", blocked},
		{"Copyright 2026 Example <whatever>", blocked},
		{"Copyright (c) 2018, go-fed", nil},
		{"Copyright (C) 2026  Acme Corp. All rights reserved.", nil},
		{"Copyright 2026 Acme and Contributors", nil},
		{"Copyright 2026 the Example Project Authors", nil},
		{"Copyright 2026 @release-team", nil},
		{"Copyright 2026 release@example.com", nil},
		{"Copyright 2026 https://example.com/project", nil},
		{"Copyright (C) 2006 by A. Landley <landley@example.com>", nil},
		{"SPDX-FileCopyrightText: Jane Doe <mailto:jane@example.com>", nil},
		{"Copyright 2026 D. Example example@example.net", nil},
		{"SPDX-FileCopyrightText: 2026 Jane Doe <jane@example.com>", nil},
		{"SPDX-FileCopyrightText: 2023 Alice Hack and (other) contributors to Project X <https://example.com/project>", nil},
		{"Copyright 2026 gRPC authors.", nil},
		{"Copyright 2026 The gVisor Authors.", nil},
		{"Copyright 2026 The containerd Authors.", nil},
		{"Copyright 2026 The go-github AUTHORS.", nil},
		{"Copyright 2026 The oauth2 Authors", nil},
		{"Copyright 2012 Jesse van den Kieboom. All rights reserved.", nil},
		{"Copyright (c) 2023+ A. N. Example. All Rights Reserved.", nil},
		{"Copyright ©1984, ©1987, ©1995 by Stephen L. Moshier", nil},
		{"Copyright (C) 2018 G.J.R. Timmer <gjr.timmer@gmail.com>.", nil},
		{"Copyright (c) anmitsu <anmitsu.s@gmail.com>", nil},
		{"Copyright (c) 2013 Charles Iliya Krempeaux <charles@reptile.ca> :: http://changelog.ca/", nil},
		{"Portions Copyright (c) 2009 The Go Authors (license at http://golang.org) where indicated", nil},
		{"Copyright (c) 2012 Péter Surányi. Portions Copyright (c) 2009 The Go\nAuthors. All rights reserved.", nil},
	} {
		source := "# " + strings.ReplaceAll(tc.notice, "\n", "\n# ") + "\npass\n"
		assertPolicyLines(t, "python", config.PolicyDirectives, "a.py", source, tc.want)
	}
}

func TestLuaLSVersionAndOperator(t *testing.T) {
	blocked := []int{1}
	for _, tc := range []struct {
		annotation string
		want       []int
	}{
		{"version >5.2, JIT", nil},
		{"version 5.4", nil},
		{"version <5.4, > 5.1", nil},
		{"operator add(Vector): Vector", nil},
		{"operator unm:integer", nil},
		{"operator call:string", nil},
		{"operator call(): string", nil},
		{"operator add(fun(err: number): string): Vector | nil", nil},
		{"version 5.4 because the adapter requires it", blocked},
		{"version 5.4,", blocked},
		{"version >=5.2", blocked},
		{"version builds everywhere", blocked},
		{"operator add(Vector): Vector because the adapter requires it", blocked},
		{"operator add(Vector)", blocked},
		{"operator : Vector", blocked},
		{"operator add(Vector: Vector", blocked},
	} {
		assertPolicyLines(t, "lua", config.PolicyDirectives, "a.lua", "---@"+tc.annotation+"\nlocal M = {}\nreturn M\n", tc.want)
	}
}
