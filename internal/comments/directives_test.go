package comments

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func commentConfig(t *testing.T, source string) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "substrate.json")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestMachineDirectives(t *testing.T) {
	for _, p := range []struct {
		profile, name, separator, code string
		directives                     []string
	}{
		{"go", "sample.go", "", "package sample\n\n//export OpenHandle\nfunc OpenHandle() {}\n", []string{
			"//go:build linux", "// +build linux", "", "//nolint:gosec", "//lint:ignore U1000 called by assembly",
		}},
		{"python", "sample.py", "# ", "pass\n", []string{
			"coding: utf-8", "type: ignore[assignment]", "noqa: F401", "pyright: strict", "mypy: ignore-errors",
			"ruff: noqa", "pylint: disable=unused-import", "pragma: no cover", "fmt: off", "fmt: on", "fmt: skip",
			"isort: skip_file", "nosec B101", "/// script", "requires-python = '>=3.11'", "dependencies = []", "///",
		}},
		{"shell", "sample.sh", "", "true\n", []string{
			"#!/usr/bin/env bash", "# -*- mode: sh -*-", "# shellcheck shell=bash", "# @formatter:off", "# @formatter:on", "# vim: set ft=sh:",
		}},
		{"typescript", "sample.ts", "", "const x = /* #__PURE__ */ factory();\nconst y = /* @__PURE__ */ factory();\nimport(/* webpackChunkName: 'test' */ './test');\n", []string{
			"/// <reference types=\"node\" />", "/* @jsx h */", "/* eslint-disable no-unused-vars */", "// prettier-ignore",
			"// @ts-ignore", "// @ts-expect-error", "// @ts-nocheck", "// @ts-check", "// biome-ignore lint/suspicious/noAny: Library types",
			"// oxlint-disable-next-line unicorn/prefer-node-protocol", "// deno-lint-ignore no-explicit-any", "// deno-fmt-ignore",
			"/* istanbul ignore next */", "/* c8 ignore next */", "/* v8 ignore next */", "//#region owned", "//#endregion",
		}},
		{"cpp", "sample.cpp", "// ", "int x;\n", []string{
			"NOLINT(readability-function-size)", "NOLINTNEXTLINE(misc-include-cleaner)", "clang-format off", "clang-format on", "IWYU pragma: export",
		}},
		{"lua", "sample.lua", "", "local function f(x) return x end\n", []string{
			"-- luacheck: globals vim", "---@param x string",
		}},
		{"terraform", "sample.tf", "# ", "locals {}\n", []string{
			"tflint-ignore: terraform_unused_declarations", "checkov:skip=CKV_AWS_7", "trivy:ignore:AVD-AWS-001", "tfsec:ignore:aws-ecs-no-plaintext-secrets",
		}},
		{"sql", "sample.sql", "-- ", "SELECT 1;\n", []string{
			"sqlfluff:rules:L010:capitalisation_policy:upper", "noqa: PRS",
		}},
		{"base", "sample.yml", "# ", "name: sample\n", []string{
			"SPDX-License-Identifier: MIT", "@generated", "substrate-managed", "substrate-repo-owned", "substrate:profile-toolchain",
			"yaml-language-server: $schema=/schema.json", "keep-sorted start", "keep-sorted end", "gitleaks:allow", "cspell:ignore awords",
		}},
	} {
		t.Run(p.profile, func(t *testing.T) {
			scanner, lm, _ := profileScanner(t, p.profile)
			scanner.cfg.Comment.Policy = config.PolicyDirectives
			var source strings.Builder
			for _, body := range p.directives {
				source.WriteString(p.separator)
				source.WriteString(body + "\n")
			}
			source.WriteString(p.code)
			got := scanCommentFixture(t, scanner, lm, p.name, source.String())
			if len(got.Findings) != 0 || len(got.Spans) == 0 {
				t.Errorf("directive fixture: %+v", got)
			}
			for _, body := range p.directives {
				if body == "" {
					continue
				}
				spotted := false
				for _, span := range got.Spans {
					for _, line := range span.Lines {
						spotted = spotted || strings.Contains(line, body)
					}
				}
				if !spotted {
					t.Errorf("not extracted: %q", body)
				}
			}
		})
	}
}

func TestDirectivesRejectAuthoredSpans(t *testing.T) {
	_, lm, _ := profileScanner(t, "base")
	scanner := NewScanner(commentConfig(t, `{"comment":{"policy":"directives","allow_tags":["WHY:"]}}`))
	scanner.Scoped = true
	pin := strings.Repeat("ab", 20)
	source := strings.Join([]string{
		"# Copyright (c) 2026 Sample owners", "# Licensed under the MIT License.", "",
		"name: sample", "# WHY: kept for downstream", "# Second line in the same run", "",
		"# substrate-repo-owned", "# First authored line after a directive", "",
		"# gate:allow-skip", "", "# Explain selection gate:allow-skip", "",
		"# Explain selection", "# gate:allow-comment", "",
		"uses: " + "vendor/action@" + pin + " # v4.2.3", "uses: vendor/action@v4 # v4.2.3", "",
		"# An explanation mentions a license after code", "",
		"# Substrate: use the documented transport", "",
		"uses: " + "vendor/action@" + pin + " # v4", "",
		"uses: " + "vendor/action@" + pin + " # 0.20.0", "",
		"uses: " + "vendor/action@" + pin + " # v4 for the release", "",
	}, "\n")
	got := scanCommentFixture(t, scanner, lm, "sample.yml", source)
	want := []int{5, 9, 13, 15, 19, 21, 23, 29}
	if len(got.Findings) != len(want) {
		t.Fatalf("got %v, want one authored finding each at %v", got.Findings, want)
	}
	for i, f := range got.Findings {
		if f.Line != want[i] || f.Rule != config.RuleAuthored || f.Mode != config.ModeBlock {
			t.Errorf("got %v mode %v, want authored block on %d", f, f.Mode, want[i])
		}
	}
	if len(got.Markers) != 1 || got.Markers[0].Line != 16 {
		t.Errorf("marker uses: %v", got.Markers)
	}
}

func TestDirectiveBlockAndDocPolicy(t *testing.T) {
	for _, p := range []struct{ profile, name, source string }{
		{"typescript", "sample.ts", "/*\n * eslint-disable no-console\n */\n/** Describes the result. */\nfunction result() {}\n"},
		{"python", "sample.py", "def result():\n    'Describes the result.'\n    return 1\n"},
	} {
		t.Run(p.profile, func(t *testing.T) {
			scanner, lm, _ := profileScanner(t, p.profile)
			scanner.cfg.Comment.Policy = config.PolicyDirectives
			scanner.DocCheck = func(DocSpan) []Finding {
				t.Fatal("doc pack called for a refused doc comment")
				return nil
			}
			got := scanCommentFixture(t, scanner, lm, p.name, p.source)
			if len(got.Docs) != 1 || len(got.Findings) != 1 || got.Findings[0].Rule != config.RuleAuthored || got.Findings[0].Line != got.Docs[0].Start || got.Findings[0].Mode != config.ModeBlock {
				t.Fatalf("doc comments refused: %+v", got)
			}
			scanner.cfg.Comment.DocComments = config.DocCommentsAllowed
			scanner.DocCheck = func(DocSpan) []Finding { return nil }
			got = scanCommentFixture(t, scanner, lm, p.name, p.source)
			if len(got.Docs) != 1 || len(got.Findings) != 0 {
				t.Fatalf("doc comments allowed: %+v", got)
			}
		})
	}

	py, lm, _ := profileScanner(t, "python")
	py.cfg.Comment.Policy = config.PolicyDirectives
	got := scanCommentFixture(t, py, lm, "sample.py", "# /// script\n"+"# allowed-looking payload\npass\n")
	if len(got.Findings) != 1 || got.Findings[0].Line != 1 {
		t.Errorf("unterminated script metadata exempted: %+v", got)
	}

	got = scanCommentFixture(t, py, lm, "sample.py", "def marked():\n    'gate:allow-comment'\ndef joined():\n    'gate:allow-' 'comment'\n")
	if len(got.Markers) != 1 || got.Markers[0].Line != 2 || len(got.Findings) != 1 || got.Findings[0].Line != 4 || got.Findings[0].Rule != config.RuleAuthored {
		t.Errorf("only a literal marker may exempt a docstring: %+v", got)
	}
}

func TestDirectivesAllowTypeOnlyJSDoc(t *testing.T) {
	scanner, lm, _ := profileScanner(t, "typescript")
	scanner.cfg.Comment.Policy = config.PolicyDirectives
	source := strings.Join([]string{
		"/** @type {import('x').Config} */", "export const a = {};", "",
		"/**", " * @import {Pet} from \"./types\"", " */", "",
		"/** @satisfies {Pet} */", "export const b = {};", "",
		"/** @typedef {import('x').Pet} Owned */", "",
		"/** @type {Pet} The pet the user owns. */", "export const c = {};", "",
	}, "\n")
	got := scanCommentFixture(t, scanner, lm, "sample.ts", source)
	if len(got.Findings) != 1 || got.Findings[0].Line != 13 || got.Findings[0].Rule != config.RuleAuthored {
		t.Errorf("type-only JSDoc must pass and a described one must not: %+v", got.Findings)
	}
}

func TestTaskFormatAndLegacyPolicies(t *testing.T) {
	_, lm, _ := profileScanner(t, "base")
	scanner := NewScanner(commentConfig(t, `{"comment":{"task_format":"^TODO\\(#\\d+\\)"}}`))
	source := "name: sample\n" + "# TODO(#42) retire the proxy\n" + "# TODO retire the proxy\n"
	legacy := scanCommentFixture(t, scanner, lm, "sample.yml", source)
	if len(legacy.Spans) != 0 || len(legacy.Findings) != 2 || legacy.Findings[0].String() != "sample.yml:2: todo-chatter: # TODO(#42) retire the proxy" {
		t.Fatalf("legacy scan changed: %+v", legacy)
	}
	scanner.Scoped = true
	got := scanCommentFixture(t, scanner, lm, "sample.yml", source)
	if len(got.Findings) != 1 || got.Findings[0].Line != 3 || got.Findings[0].Rule != "todo-chatter" || got.Findings[0].Mode != config.ModeBlock {
		t.Errorf("task format findings: %v", got.Findings)
	}
}

func TestRatchetCountsOnlyBlockingFindings(t *testing.T) {
	scanner, lm, root := profileScanner(t, "base")
	const name = "sample.yml"
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, []byte("name: sample\n"+"# -----\n\n"+"# Updated the name.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	baseline := &config.Baseline{Metrics: map[string]json.RawMessage{"comments:" + name: json.RawMessage("1")}}
	run := func() RatchetResult {
		t.Helper()
		result, err := Ratchet(context.Background(), scanner, lm, baseline, root, path)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	result := run()
	if result.Blocked || result.Count != 1 || len(result.Findings) != 1 || result.Findings[0].Rule != "banner" || result.Findings[0].Mode != config.ModeBlock ||
		len(result.Advisory) != 1 || result.Advisory[0].Rule != "change-note" || result.Advisory[0].Name != name || result.Advisory[0].Mode != config.ModeAdvisory {
		t.Fatalf("advisory affected ratchet: %+v", result)
	}
	scanner.cfg.Comment.Block = []string{"change-note"}
	result = run()
	if !result.Blocked || result.Count != 2 || len(result.Findings) != 2 || len(result.Advisory) != 0 || result.Findings[1].Rule != "change-note" || result.Findings[1].Mode != config.ModeBlock {
		t.Fatalf("promotion not enforced: %+v", result)
	}
	scanner.Scoped = false
	result = run()
	if result.Blocked || result.Count != 1 || len(result.Findings) != 1 || len(result.Advisory) != 0 || result.Findings[0].String() != "sample.yml:2: banner: # -----" {
		t.Errorf("legacy ratchet changed: %+v", result)
	}
}

func TestInvalidPolicyFailsClosedOnOneKit(t *testing.T) {
	_, lm, _ := profileScanner(t, "base")
	scanner := NewScanner(commentConfig(t, `{"comment":{"block":["not-a-rule"]}}`))
	source := []byte("name: sample\n")
	if _, err := scanner.Scan(context.Background(), lm, "sample.yml", source); err != nil {
		t.Fatalf("legacy scan rejected new policy setting: %v", err)
	}
	scanner.Scoped = true
	var infrastructure *InfrastructureError
	if _, err := scanner.Scan(context.Background(), lm, "sample.yml", source); !errors.As(err, &infrastructure) {
		t.Errorf("expected infrastructure failure, got %v", err)
	}
}
