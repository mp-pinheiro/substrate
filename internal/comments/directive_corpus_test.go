package comments

import (
	"strings"
	"testing"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestDirectiveCorpus(t *testing.T) {
	const (
		gooselib = "https://github.com/pressly/goose/blob/v3.26.0/internal/sqlparser/parser.go"
		dbm = "https://github.com/amacneil/dbmate/blob/v2.27.0/pkg/dbmate/migration.go"
		sqlc = "https://github.com/sqlc-dev/sqlc/blob/v1.30.0/internal/metadata/meta.go"
		kubebuilder = "https://github.com/kubernetes-sigs/kubebuilder/blob/v4.9.0/docs/book/src/cronjob-tutorial/controller-implementation.md"
		cpp = "https://github.com/cpplint/cpplint/blob/2.0.2/cpplint.py"
		flow = "https://github.com/facebook/flow/blob/main/website/docs/strict.md"
		cover = "https://github.com/coveragepy/coveragepy/blob/main/coverage/config.py"
		goPb = "https://github.com/protocolbuffers/protobuf-go/blob/v1.36.0/cmd/protoc-gen-go/internal_gengo/main.go"
		grpcGo = "https://github.com/grpc/grpc-go/blob/v1.74.3/health/grpc_health_v1/health_grpc.pb.go"
		protoCpp = "https://github.com/protocolbuffers/protobuf/blob/v29.3/src/google/protobuf/compiler/cpp/file.cc"
		protoPy = "https://github.com/protocolbuffers/protobuf/blob/v29.3/src/google/protobuf/compiler/python/generator.cc"
		prettier = "https://github.com/prettier/prettier/blob/3.6.2/src/language-js/pragma.js"
		istanbul = "https://github.com/istanbuljs/istanbuljs/blob/master/packages/istanbul-lib-instrument/src/visitor.js"
		ruff = "https://github.com/astral-sh/ruff/blob/main/docs/linter.md#isort-action-comments"
		licenseExample = qgSlash + " Copyright 2014 The Gogs Authors. All rights reserved.\n" + qgSlash + " Copyright 2019 The Gitea Authors. All rights reserved.\n"
	)
	cases := []struct{ name, profile, path, upstream, source string }{
		{"goose", "sql", "001_init.sql", gooselib, qgDash + " +goose NO TRANSACTION\n" + qgDash + " +goose Up\n" + qgDash + " +goose ENVSUB ON\n" + qgDash + " +goose StatementBegin\nCREATE TABLE t (id int);\n" + qgDash + " +goose StatementEnd\n" + qgDash + " +goose ENVSUB OFF\n" + qgDash + " +goose Down\nDROP TABLE t;\n"},
		{"dbmate", "sql", "001_init.sql", dbm, qgDash + " migrate:up transaction:false\nCREATE TABLE users (id serial);\n\n" + qgDash + " migrate:down transaction:true\nDROP TABLE users;\n"},
		{"single query", "sql", "authors.sql", "https://github.com/sqlc-dev/sqlc/blob/v1.30.0/docs/tutorials/getting-started-postgresql.md", qgDash + " name: GetAuthor :one\nSELECT * FROM authors WHERE id = $1 LIMIT 1;\n"},
		{"Go example output", "go", "example_test.go", "https://github.com/golang/go/blob/go1.22.12/src/fmt/example_test.go", "package fmt_test\nimport \"fmt\"\nfunc ExamplePrintln() {\n\tfmt.Println(\"Kim\", 22)\n\t" + qgSlash + " Output: Kim 22\n}\n"},
		{"use strict", "typescript", "strict.js", "https://github.com/tc39/ecma262/blob/main/spec.html", "'use strict';\nvar answer = 42;\n"},
		{"use asm", "typescript", "asm.js", "https://github.com/v8/v8/blob/7777aa42769208746611bab69b78e9cba884b76c/test/mjsunit/asm/asm-validation.js", "function Module() {\n  'use asm';\n  function f() { return 7 | 0; }\n  return f;\n}\n"},
		{"use client", "typescript", "counter.tsx", "https://github.com/reactjs/react.dev/blob/main/src/content/reference/rsc/use-client.md", "'use client';\nimport {useState} from 'react';\nexport default function Counter() { return useState(0)[0]; }\n"},
		{"use server", "typescript", "actions.ts", "https://github.com/vercel/next.js/blob/v15.5.0/crates/next-custom-transforms/src/transforms/server_actions.rs", "export async function create() {\n  'use server';\n  return 1;\n}\n"},
		{"use cache", "typescript", "queries.ts", "https://github.com/vercel/next.js/blob/canary/docs/01-app/03-api-reference/01-directives/use-cache.mdx", "'use cache';\nexport async function fetchData() { return 1; }\n"},
		{"use cache remote", "typescript", "remote.ts", "https://github.com/vercel/next.js/blob/canary/docs/01-app/03-api-reference/01-directives/use-cache-remote.mdx", "export async function getData() {\n  'use cache: remote';\n  return 1;\n}\n"},
		{"use cache private", "typescript", "private.ts", "https://github.com/vercel/next.js/blob/canary/docs/01-app/03-api-reference/01-directives/use-cache-private.mdx", "export async function getRecommendations() {\n  'use cache: private';\n  return 1;\n}\n"},
		{"pylint", "python", "config.py", cover, qgHash + " pylint: disable=too-many-instance-attributes\nclass CoverageConfig: ...\n"},
		{"prettier format", "typescript", "format.ts", prettier, "/" + "** @format */\n\nexport const value = 1;\n"},
		{"prettier with hashbang", "typescript", "bin.js", prettier, "#!/usr/bin/env node\n/" + "** @prettier */\n\nconsole.log('ready');\n"},
		{"flow strict", "typescript", "strict.js", flow, qgSlash + " @flow strict\nlet n: number = 1;\n"},
		{"flow strict-local", "typescript", "local.js", flow, qgSlash + " @flow strict-local\nlet n: number = 1;\n"},
		{"emacs C++ mode", "cpp", "numerics.h", "https://github.com/gcc-mirror/gcc/blob/releases/gcc-15.1.0/libstdc++-v3/include/bits/c++config", qgSlash + " -*- C++ -*-\nint version();\n"},
		{"shellcheck reason", "shell", "shell.sh", "https://github.com/koalaman/shellcheck/wiki/Directive#documenting-directive-use", "#!/usr/bin/env bash\n" + qgHash + " shellcheck disable=SC1091 # sourced at runtime\nsource ./lib.sh\n"},
		{"coverage no space", "python", "coverage.py", cover, "if platform:  # pragma: nocover\n    visit()\n"},
		{"coverage parenthetical", "python", "coverage.py", cover, "if platform:  # pragma: no cover (py38+)\n    visit()\n"},
		{"mypy whitespace", "python", "mypy.py", "https://github.com/python/mypy/blob/v1.18.2/mypy/fastparse.py", "value = obj.field  # type: ignore [attr-defined]\n"},
		{"luacheck stack", "lua", "stack.lua", "https://github.com/lunarmodules/luacheck/blob/v1.2.0/docsrc/inline.rst", qgDash + " luacheck: push ignore foo\nfoo()\n" + qgDash + " luacheck: pop\nfoo()\n"},
		{"istanbul reason", "typescript", "branch.js", istanbul, "export const value = source || /" + "* istanbul ignore next: paranoid check */ '';\n"},
		{"istanbul file", "typescript", "skip.js", istanbul, "/" + "* istanbul ignore file -- test fixture */\nexport const value = 1;\n"},
		{"ruff isort", "python", "imports.py", ruff, qgHash + " ruff: isort: skip_file\nimport os\n"},
		{"namespace closers", "cpp", "foo/bar.h", cpp, "namespace foo {\nint version();\n};  " + qgSlash + " namespace foo\n\nnamespace {\nint hidden();\n}  " + qgSlash + " anonymous namespace\n\nnamespace {\nint impl();\n}  " + qgSlash + " end of namespace.\n"},
		{"header guard", "cpp", "foo/bar.h", cpp, "#ifndef FOO_BAR_H_\n#define FOO_BAR_H_\nint version();\n#endif  " + qgSlash + " FOO_BAR_H_\n"},
		{"controller-gen", "go", "api/types.go", kubebuilder, "package api\n\n" + qgSlash + " +kubebuilder:object:root=true\n" + qgSlash + " +kubebuilder:subresource:status\n" + qgSlash + " +kubebuilder:printcolumn:name=\"Age, seconds\",type=string,JSONPath=\".status.age\"\ntype Example struct {\n\t" + qgSlash + " +optional\n\tStatus string\n}\n"},
		{"Kubernetes generator", "go", "api/doc.go", "https://github.com/kubernetes/code-generator/blob/v0.34.0/examples/crd/apis/example/v1/doc.go", qgSlash + " +k8s:deepcopy-gen=package\n" + qgSlash + " +groupName=example.crd.code-generator.k8s.io\npackage v1\n"},
		{"OpenAPI model package", "go", "api/doc.go", "https://github.com/kubernetes/api/blob/v0.36.0/apps/v1/doc.go", qgSlash + " +k8s:deepcopy-gen=package\n" + qgSlash + " +k8s:protobuf-gen=package\n" + qgSlash + " +k8s:openapi-gen=true\n" + qgSlash + " +k8s:prerelease-lifecycle-gen=true\n" + qgSlash + " +k8s:openapi-model-package=io.k8s.api.apps.v1\n\npackage v1\n"},
		{"OpenAPI patch markers", "go", "api/status.go", "https://github.com/kubernetes/apimachinery/blob/v0.36.0/pkg/apis/meta/v1/types.go#L1612-L1613", "package v1\n\nimport metav1 \"k8s.io/apimachinery/pkg/apis/meta/v1\"\n\ntype FooStatus struct {\n  " + qgSlash + " +patchMergeKey=type\n  " + qgSlash + " +patchStrategy=merge\n  " + qgSlash + " +listType=map\n  " + qgSlash + " +listMapKey=type\n  " + qgSlash + " +optional\n  Conditions []metav1.Condition `json:\"conditions,omitempty\" patchStrategy:\"merge\" patchMergeKey:\"type\"`\n}\n"},
		{"client-gen verbs", "go", "api/types.go", "https://github.com/kubernetes/code-generator/blob/4a392fa69ee7fb05952f38f8bff8bf68dd44d3cc/cmd/client-gen/generators/util/tags.go#L163-L164", "package v1\n\n" + qgSlash + " +genclient:onlyVerbs=create,delete\ntype Widget struct{}\n"},
		{"deepcopy interface list", "go", "api/types.go", "https://github.com/kubernetes/code-generator/blob/4a392fa69ee7fb05952f38f8bff8bf68dd44d3cc/cmd/deepcopy-gen/main.go#L58", "package v1\n\n" + qgSlash + " +k8s:deepcopy-gen:interfaces=k8s.io/kubernetes/runtime.Object,k8s.io/kubernetes/runtime.List\ntype Widget struct{}\n"},
		{"lifecycle replacement", "go", "api/types.go", "https://github.com/kubernetes/code-generator/blob/4a392fa69ee7fb05952f38f8bff8bf68dd44d3cc/cmd/prerelease-lifecycle-gen/main.go#L31", "package v1\n\n" + qgSlash + " +k8s:prerelease-lifecycle-gen:replacement=wardle.example.com,v1,Flunder\ntype Flunder struct{}\n"},
		{"validation-gen nested tag", "go", "api/types.go", "https://github.com/kubernetes/api/blob/2a1df66fd425e08f73e8a24bd136baec3b795e02/apps/v1/types.go#L218-L219", "package v1\n\nimport metav1 \"k8s.io/apimachinery/pkg/apis/meta/v1\"\n\ntype StatefulSetSpec struct {\n  " + qgSlash + " +required\n  " + qgSlash + " +k8s:beta(since: \"1.38\")=+k8s:required\n  " + qgSlash + " +k8s:beta(since: \"1.38\")=+k8s:immutable\n  Selector *metav1.LabelSelector\n}\n"},
		{"controller bare regex", "go", "api/types.go", "https://github.com/kubernetes-sigs/controller-tools/blob/33f21bd10d682f68bc8353af953ac15a772a09ce/pkg/crd/testdata/cronjob_types.go", "package v1\n\ntype Schedule struct {\n  " + qgSlash + " +kubebuilder:validation:items:Pattern=^[a-z0-9]([-a-z0-9]*[a-z0-9])?([.][a-z0-9]([-a-z0-9]*[a-z0-9])?)*$\n  Names []string\n}\n"},
		{"Kubernetes JSON default", "go", "api/types.go", "https://github.com/kubernetes-sigs/controller-tools/blob/33f21bd10d682f68bc8353af953ac15a772a09ce/pkg/crd/markers/validation.go#L496-L529", "package v1\n\ntype Service struct {\n  " + qgSlash + " +default=[80,443]\n  Ports []int\n}\n"},
		{"OpenAPI reference default", "go", "api/types.go", "https://github.com/kubernetes/api/blob/2a1df66fd425e08f73e8a24bd136baec3b795e02/core/v1/types.go#L1904", "package v1\n\nconst AzureDataDiskCachingReadWrite = \"ReadWrite\"\n\ntype AzureDiskVolumeSource struct {\n  " + qgSlash + " +default=ref(AzureDataDiskCachingReadWrite)\n  CachingMode *string\n}\n"},
		{"protobuf message options", "go", "api/types.go", "https://github.com/kubernetes/api/blob/2a1df66fd425e08f73e8a24bd136baec3b795e02/authentication/v1/types.go#L159-L160", "package v1\n\n" + qgSlash + " +protobuf.nullable=true\n" + qgSlash + " +protobuf.options.(gogoproto.goproto_stringer)=false\ntype ExtraValue []string\n"},
		{"Kubernetes core group", "go", "api/doc.go", "https://github.com/kubernetes/api/blob/2a1df66fd425e08f73e8a24bd136baec3b795e02/core/v1/doc.go#L23", qgSlash + " +groupName=\n\npackage v1\n"},
		{"Kubernetes patch strategy list", "go", "api/types.go", "https://github.com/kubernetes/api/blob/2a1df66fd425e08f73e8a24bd136baec3b795e02/core/v1/types.go#L4538", "package v1\n\ntype PodSpec struct {\n  " + qgSlash + " +patchStrategy=merge,retainKeys\n  Volumes []string\n}\n"},
		{"Kubernetes replace strategy", "go", "api/types.go", "https://github.com/kubernetes/api/blob/2a1df66fd425e08f73e8a24bd136baec3b795e02/policy/v1/types.go#L40", "package v1\n\ntype PodDisruptionBudgetSpec struct {\n  " + qgSlash + " +patchStrategy=replace\n  Selector *string\n}\n"},
		{"validation-gen subresource paths", "go", "api/types.go", "https://github.com/kubernetes/api/blob/2a1df66fd425e08f73e8a24bd136baec3b795e02/apps/v1beta2/types.go#L71-L114", "package v1beta2\n\n" + qgSlash + " +k8s:isSubresource=\"/scale\"\ntype Scale struct{}\n\n" + qgSlash + " +k8s:supportsSubresource=\"/scale\"\n" + qgSlash + " +k8s:supportsSubresource=\"/status\"\ntype StatefulSet struct{}\n"},
		{"applyconfiguration output package", "go", "api/groupversion_info.go", "https://github.com/kubernetes-sigs/controller-tools/blob/33f21bd10d682f68bc8353af953ac15a772a09ce/pkg/applyconfiguration/testdata/cronjob/api/v1/groupversion_info.go#L20", qgSlash + " +kubebuilder:ac:output:package=\"applyconfiguration\"\n\npackage v1\n"},
		{"Kubernetes feature gate list", "go", "api/types.go", "https://github.com/kubernetes/api/blob/2a1df66fd425e08f73e8a24bd136baec3b795e02/core/v1/types.go#L6120", "package v1\n\ntype PersistentVolumeClaimStatus struct {\n  " + qgSlash + " +featureGate=CSIVolumeHealth,DynamicNodeLocalEphemeralVolumes\n  VolumeStatus string\n}\n"},
		{"Kubernetes gated enum value", "go", "api/types.go", "https://github.com/kubernetes/api/blob/2a1df66fd425e08f73e8a24bd136baec3b795e02/apps/v1/types.go#L126", "package v1\n\n" + qgSlash + " +enum\ntype StatefulSetUpdateStrategyType string\n\nconst (\n  OnDeleteStatefulSetStrategyType StatefulSetUpdateStrategyType = \"OnDelete\"\n  " + qgSlash + " +featureGate=StatefulSetRecreateStrategy\n  RecreateStatefulSetStrategyType StatefulSetUpdateStrategyType = \"Recreate\"\n)\n"},
		{"Kubernetes reserved struct field", "go", "api/types.go", "https://github.com/kubernetes/api/blob/2a1df66fd425e08f73e8a24bd136baec3b795e02/core/v1/types.go#L8388", "package v1\n\ntype EventSeries struct {\n  Count int32\n  LastObservedTime string\n\n  " + qgSlash + " +k8s:deprecated=state,protobuf=3\n}\n"},
		{"Go MIT-style license", "go", "models/user.go", "https://github.com/go-gitea/gitea/blob/v1.13.7/models/user.go", licenseExample + qgSlash + " Use of this source code is governed by a MIT-style\n" + qgSlash + " license that can be found in the LICENSE file.\n\npackage models\n"},
		{"Meta BSD-style license", "typescript", "Animated.js", "https://github.com/facebook/react-native/blob/v0.44.0/Libraries/Animated/src/Animated.js", "/" + "**\n * Copyright (c) 2015-present, Facebook, Inc.\n * All rights reserved.\n *\n * This source code is licensed under the BSD-style license found in the\n * LICENSE file in the root directory of this source tree. An additional grant\n * of patent rights can be found in the PATENTS file in the same directory.\n */\n'use strict';\n"},
		{"Meta BSD license", "python", "model.py", "https://github.com/facebookresearch/xformers/blob/main/xformers/__init__.py", qgHash + " Copyright (c) Facebook, Inc. and its affiliates. All rights reserved.\n" + qgHash + "\n" + qgHash + " This source code is licensed under the BSD license found in the\n" + qgHash + " LICENSE file in the root directory of this source tree.\n\nimport logging\n"},
		{"VS Code license", "typescript", "main.ts", "https://github.com/microsoft/vscode/blob/1.103.0/src/main.ts", "/" + "*---------------------------------------------------------------------------------------------\n *  Copyright (c) Microsoft Corporation. All rights reserved.\n *  Licensed under the MIT License. See License.txt in the project root for license information.\n *--------------------------------------------------------------------------------------------*/\n\nexport const value = 1;\n"},
		{"SPDX copyright", "go", "swagger.go", "https://github.com/go-swagger/go-swagger/blob/master/generator/shared.go", qgSlash + " SPDX-FileCopyrightText: Copyright (c) 2015-2025 go-swagger maintainers\n" + qgSlash + " SPDX-License-Identifier: Apache-2.0\n\npackage generator\n"},
		{"protoc-gen-go", "go", "empty.pb.go", goPb, qgSlash + " Code generated by protoc-gen-go. DO NOT EDIT.\n" + qgSlash + " source: google/protobuf/empty.proto\n\npackage emptypb\n\nvar depIdxs = []int32{\n   0, " + qgSlash + " [0:0] is the sub-list for method output_type\n}\n"},
		{"protoc-gen-go-grpc", "go", "health_grpc.pb.go", grpcGo, qgSlash + " Code generated by protoc-gen-go-grpc. DO NOT EDIT.\n" + qgSlash + " versions:\n" + qgSlash + " - protoc-gen-go-grpc v1.5.1\n" + qgSlash + " - protoc             v5.29.3\n" + qgSlash + " source: health.proto\n\npackage grpc_health_v1\n\n" + qgSlash + " HealthClient is the client API for Health service.\ntype HealthClient interface {}\n"},
		{"protoc C++", "cpp", "test.pb.cc", protoCpp, qgSlash + " Generated by the protocol buffer compiler.  DO NOT EDIT!\n" + qgSlash + " NO CHECKED-IN PROTOBUF GENCODE\n" + qgSlash + " source: test.proto\n\nint value;\n"},
		{"protoc Python", "python", "test_pb2.py", protoPy, qgHash + " -*- coding: utf-8 -*-\n" + qgHash + " Generated by the protocol buffer compiler.  DO NOT EDIT!\n" + qgHash + " source: test.proto\n\"\"\"Generated protocol buffer code.\"\"\"\npass\n"},
		{"protoc-gen-es", "typescript", "test_pb.ts", "https://github.com/bufbuild/protobuf-es/blob/v2.2.5/packages/protoplugin/src/generated-file.ts", qgSlash + " @generated by protoc-gen-es v2.2.5 with parameter \"target=ts\"\n" + qgSlash + " @generated from file test.proto (package sample, syntax proto3)\n\n" + qgSlash + " Reflects the corresponding protobuf definition.\nexport interface Message {}\n"},
		{"stringer", "go", "pill_string.go", "https://github.com/golang/tools/blob/v0.34.0/cmd/stringer/stringer.go", qgSlash + " Code generated by \"stringer -type=Pill\"; DO NOT EDIT.\npackage painkiller\n\nfunc _() {\n    " + qgSlash + " An \"invalid array index\" compiler error signifies that the constant values have changed.\n    var x [1]struct{}\n    _ = x\n}\n"},
		{"mockgen", "go", "mock.go", "https://github.com/uber-go/mock/blob/v0.5.2/mockgen/mockgen.go", qgSlash + " Code generated by MockGen. DO NOT EDIT.\n" + qgSlash + " Source: foo.go\n\npackage mock\n\n" + qgSlash + " MockThing is a mock of Thing interface.\ntype MockThing struct {}\n"},
		{"FlatBuffers", "cpp", "monster_generated.h", "https://github.com/google/flatbuffers/blob/v25.2.10/tests/monster_test_generated.h", qgSlash + " automatically generated by the FlatBuffers compiler, do not modify\n\nint version();\n"},
		{"openapi-typescript", "typescript", "api.ts", "https://github.com/openapi-ts/openapi-typescript/blob/openapi-typescript%407.8.0/packages/openapi-typescript/src/index.ts", "/" + "**\n * This file was auto-generated by openapi-typescript.\n * Do not make direct changes to the file.\n */\n\nexport interface Message {}\n"},
		{"Terraform lockfile", "terraform", ".terraform.lock.hcl", "https://github.com/hashicorp/terraform/blob/v1.12.2/internal/depsfile/locks_file.go", qgHash + " This file is maintained automatically by \"terraform init\".\n" + qgHash + " Manual edits may be lost in future updates.\n\nprovider \"registry.terraform.io/hashicorp/aws\" {}\n"},
		{"pre-commit hook", "shell", "hook.sh", "https://github.com/pre-commit/pre-commit/blob/v4.3.0/pre_commit/resources/hook-tmpl", "#!/usr/bin/env bash\n" + qgHash + " File generated by pre-commit: https://pre-commit.com\n" + qgHash + " ID: 138fd403232d2ddd5efb44317e38bf03\n\nexit 0\n"},
	}
	for _, command := range []string{"exec", "execresult", "execrows", "execlastid", "many", "one", "copyfrom", "batchexec", "batchmany", "batchone"} {
		cases = append(cases, struct{ name, profile, path, upstream, source string }{": " + command, "sql", "query.sql", sqlc, qgDash + " name: GetAuthor :" + command + "\nSELECT 1;\n"})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Log(tc.upstream)
			s, lm, _ := profileScanner(t, tc.profile)
			for _, policy := range []string{config.PolicyDirectives, config.PolicyIntent} {
				s.cfg.Comment.Policy = policy
				if got := scanCommentFixture(t, s, lm, tc.path, tc.source); len(got.Findings) != 0 {
					t.Errorf("%s rejected the fixture from %s: %v", policy, tc.upstream, got.Findings)
				}
			}
		})
	}
}

func TestDirectiveCorpusProseVariants(t *testing.T) {
	for _, tc := range []struct {
		name, profile, path, source string
		line                        int
	}{
		{"goose prose", "sql", "m.sql", qgDash + " +goose Up because this tenant exists\nSELECT 1;\n", 1},
		{"goose indented", "sql", "m.sql", "  " + qgDash + " +goose Up\nSELECT 1;\n", 1},
		{"dbmate prose", "sql", "m.sql", qgDash + " migrate:up transaction:false because the index is online\nSELECT 1;\n", 1},
		{"sqlc unknown command", "sql", "q.sql", qgDash + " name: GetAuthor :fetch\nSELECT 1;\n", 1},
		{"sqlc wrong spacing", "sql", "q.sql", qgDash + " name:  GetAuthor :one\nSELECT 1;\n", 1},
		{"prettier late", "typescript", "a.ts", "const value = 1;\n/" + "** @format */\n", 2},
		{"prettier prose", "typescript", "a.ts", "/" + "** @format How we render the implementation. */\nconst value = 1;\n", 1},
		{"flow prose", "typescript", "a.js", qgSlash + " @flow strict but the vendor must support it\nconst value = 1;\n", 1},
		{"emacs late", "cpp", "a.cpp", "int value;\n" + qgSlash + " -*- C++ -*-\n", 2},
		{"coverage word", "python", "a.py", "x = 1  # pragma: nocoverage\n", 1},
		{"mypy prose", "python", "a.py", "x = 1  # type: ignore [attr-defined] # Now we parse the header\n", 1},
		{"luacheck pop option", "lua", "a.lua", qgDash + " luacheck: pop ignore foo\nfoo()\n", 1},
		{"unrecognized Istanbul directive", "typescript", "a.ts", "/" + "* istanbul ignore nextish */\nexport const x = 1;\n", 1},
		{"unrecognized Ruff directive", "python", "a.py", qgHash + " ruff: isort: skip_the_slow_sort\nimport os\n", 1},
		{"wrong namespace name", "cpp", "a.cpp", "namespace foo {\nint version();\n}  " + qgSlash + " namespace bar\n", 3},
		{"namespace on function", "cpp", "a.cpp", "void foo() {\n}  " + qgSlash + " namespace foo\n", 2},
		{"earlier namespace on a struct", "cpp", "a.cpp", "namespace foo {\nint version();\n}\nstruct bar {\nint x;\n};  " + qgSlash + " namespace foo\n", 6},
		{"namespace closing prose", "cpp", "a.cpp", "namespace foo {\nint version();\n}  " + qgSlash + " namespace foo uses a vendor library\n", 3},
		{"nested endif", "cpp", "a.h", "#ifndef A_H_\n#define A_H_\n#if(OTHER)\n#endif  " + qgSlash + " A_H_\n#endif  " + qgSlash + " A_H_\n", 4},
		{"wrong guard name", "cpp", "a.h", "#ifndef A_H_\n#define A_H_\n#endif  " + qgSlash + " B_H_\n", 3},
		{"controller-gen prose", "go", "types.go", "package fixture\n" + qgSlash + " +kubebuilder:object:root=true unless the vendor changes it\ntype Message struct{}\n", 2},
		{"controller-gen open quote", "go", "types.go", "package fixture\n" + qgSlash + " +kubebuilder:printcolumn:name=\"open,type=string\ntype Message struct{}\n", 2},
		{"wrong license", "go", "notice.go", qgSlash + " Use of this source code is governed by a Revised-style license that can be found in the LICENSE file.\npackage fixture\n", 1},
		{"nonlicense suffix", "typescript", "vscode.ts", qgSlash + " Licensed under the MIT License. See License.txt in the project root for license information. Ask the vendor to confirm.\nconst x = 1;\n", 1},
		{"late Go generator", "go", "late.go", "package app\n\n" + qgSlash + " Code generated by MockGen. DO NOT EDIT.\nvar x = 1\n", 3},
		{"malformed Go generator", "go", "inexact.go", qgSlash + " Code generated by MockGen. DO NOT EDIT. by hand\npackage app\n", 1},
		{"generated annotation prose", "typescript", "manual.ts", qgSlash + " @generated this once by hand\nexport const x = 1;\n", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertPolicyLines(t, tc.profile, config.PolicyDirectives, tc.path, tc.source, []int{tc.line})
		})
	}
	for _, tc := range []struct{ profile, path, source string }{
		{"shell", "a.sh", "true\n" + qgHash + " shellcheck disable=SC2086 # TODO: quote it later\necho $x\n"},
		{"typescript", "a.ts", "const x = 1;\n/" + "* istanbul ignore next: TODO: remove the scaffolding */\nexport const y = x;\n"},
	} {
		assertPolicyLines(t, tc.profile, config.PolicyIntent, tc.path, tc.source, []int{2})
	}
	for _, head := range []string{"'use strict';\n", "'use server';\n", "'use client';\n"} {
		source := head + "\"TODO: " + strings.TrimSuffix(head, ";\n") + " is not a license for arbitrary text\";\n"
		for _, policy := range []string{config.PolicyDirectives, config.PolicyIntent} {
			assertPolicyLines(t, "typescript", policy, "a.ts", source, []int{2})
		}
	}
}
