import { unlinkSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { createProbe } from "./pi-probe";

const [kit, intent, directives, attributes, shebang] = process.argv.slice(2);
const probe = createProbe();
const extension = await import(join(kit, "core/omp/substrate-quality.ts"));
extension.default(Object.assign(probe.pi, {
	getAllTools: () => [{ name: "edit", description: "Replace text", sourceInfo: { source: "builtin" } }],
	getActiveTools: () => ["edit", "write"],
}));
const encoder = new TextEncoder();
const decoder = new TextDecoder();
const hash = "#";
const slash = "/";
const line = `${slash}${slash}`;
let calls = 0;

function claude(repo: string, hook: string, payload: object) {
	const result = Bun.spawnSync([process.env.SUBSTRATE_ENGINE_BIN!, "hook", hook], {
		cwd: repo,
		stdout: "pipe",
		stderr: "pipe",
		stdin: encoder.encode(JSON.stringify({ ...payload, cwd: repo })),
	});
	return { exit: result.exitCode, stdout: decoder.decode(result.stdout), stderr: decoder.decode(result.stderr) };
}

async function assertDecision(repo: string, path: string, input: object, reason: string, tool = "Write") {
	const result = claude(repo, "protect-paths", {
		hook_event_name: "PreToolUse", permission_mode: "default", tool_name: tool,
		tool_input: { ...input, file_path: join(repo, path) },
	});
	const block = reason !== "";
	if (result.exit !== (block ? 2 : 0) || result.stdout !== "" || result.stderr !== (block ? `${reason}\n` : "")) {
		throw new Error(`${path}: Claude expected ${JSON.stringify(reason)}, got ${JSON.stringify(result)}`);
	}
	const prompts = probe.prompts.length;
	const notifications = probe.notifications.length;
	const messages = probe.messages.length;
	const ctx = probe.context(repo, { hasUI: true, approve: true }, "extract-parity");
	const outcomes = await probe.callAll("tool_call", {
		toolName: tool.toLowerCase(), toolCallId: `extract-${calls++}`, input: { ...input, path },
	}, ctx);
	const blocks = outcomes.flatMap((outcome) =>
		outcome && typeof outcome === "object" && "block" in outcome && outcome.block === true
			? ["reason" in outcome ? outcome.reason : undefined] : [],
	);
	if (blocks.length !== Number(block) || (block && blocks[0] !== reason) || probe.prompts.length !== prompts ||
		probe.notifications.length !== notifications || probe.messages.length !== messages) {
		throw new Error(`${path}: omp expected ${JSON.stringify(reason)}, got ${JSON.stringify(outcomes)}`);
	}
}

async function assertPostScan(repo: string, finding?: string, warning?: string) {
	const command = "sh render";
	const scan = claude(repo, "changed-files-scan", {
		hook_event_name: "PostToolUse", tool_name: "Bash", tool_input: { command },
	});
	const context = scan.stdout ? JSON.parse(scan.stdout).hookSpecificOutput?.additionalContext : undefined;
	if (scan.exit !== (finding ? 2 : 0) || context !== warning ||
		(finding ? !scan.stderr.split("\n").includes(finding) : scan.stderr !== (warning ? `${warning}\n` : ""))) {
		throw new Error(`Claude post-tool scan expected ${JSON.stringify(finding ?? warning)}, got ${JSON.stringify(scan)}`);
	}
	const rendered = await probe.resultAll({
		toolName: "bash", toolCallId: `extract-${calls++}`, input: { command },
		content: [{ type: "text", text: "render complete" }], isError: false,
	}, probe.context(repo)) as { content?: Array<{ text?: string }> } | null;
	const messages = rendered?.content?.slice(1).map(({ text }) => text);
	if (!finding && !warning) {
		if (messages?.length) throw new Error(`omp reported findings on a clean scan: ${JSON.stringify(messages)}`);
		return;
	}
	const expected = warning
		? `\n[substrate — non-blocking warning]\n${warning}`
		: `\n[substrate — fix before proceeding]\n${scan.stderr.trimEnd()}`;
	if (messages?.length !== 1 || messages[0] !== expected) {
		throw new Error(`omp post-tool scan differs from Claude: expected ${JSON.stringify(expected)}, got ${JSON.stringify(messages)}`);
	}
}

function authored(path: string, row: number, text: string, additional: string[] = []) {
	return [
		"substrate: this edit adds comments the comment policy refuses",
		`${path}:${row}: authored-comment: ${text}`,
		...additional,
		"This repository allows no authored comments except machine directives. Delete them and move the fact into names or structure.",
	].join("\n");
}

function intentFinding(path: string, row: number, rule: string, text: string) {
	return [
		"substrate: this edit adds comments the comment policy refuses",
		`${path}:${row}: ${rule}: ${text}`,
		"Delete these comments, or move the fact into names or structure. A comment that stays states a reason, invariant, unit or external constraint the code cannot show, for example: // The API drops the first request after a deploy, so retry once (#412).",
	].join("\n");
}

const doc = slash + "**\n *\n * Link: oaicite.\n */\nconst value = 1;\n";
await assertDecision(intent, "doc.ts", { content: doc }, [
	"substrate: this edit adds sentences the prose policy refuses",
	"doc.ts:3: prose/artifacts: chat-citation: oaicite",
	"Rewrite these sentences in plain language.",
].join("\n"));

const continued = `${line} The columns match the generator's output \\`;
await assertDecision(directives, "continued.cpp", { content: `int value;\n${continued}\n` }, authored("continued.cpp", 2, continued));

const scalar = `key: |\n  ${hash} Literal data\n  See issue #12 before running.\n`;
await assertDecision(directives, "scalar.yml", { content: scalar }, "");
const plain = "name: Build the project's binary # The runner drops the cache.";
await assertDecision(directives, "plain.yml", { content: `${plain}\n` }, authored("plain.yml", 1, plain));

const contract = `${line} The registry owns the version.`;
await assertDecision(directives, "api.h", { content: `namespace api {\n${contract}\nint version();\n}\n` }, authored("api.h", 2, contract));

for (const [path, before, marker, row] of [
	["empty.go", "package sample\nvar empty = ``\n", line, 3],
	["empty.sh", "cat <<EOF\nEOF\n", hash, 3],
	["empty.lua", "return [[]]\n", "-" + "-", 2],
] as const) {
	writeFileSync(join(directives, path), before);
	const comment = `${marker} Preserve the legacy field name.`;
	await assertDecision(directives, path, { content: `${before}${comment}\n` }, authored(path, row, comment));
}

const nested = '  host = "${replace(var.url, "https://", "")}"';
await assertDecision(directives, "nested.tf", { content: `locals {\n${nested}\n}\n` }, "");
const hclComment = `${nested} ${hash} The replacement uses the host without a protocol.`;
await assertDecision(directives, "nested.tf", { content: `locals {\n${hclComment}\n}\n` }, authored("nested.tf", 2, hclComment));
await assertDecision(directives, "glob.zsh", { content: "setopt extended_glob\nprint -l *(#qN.)\n" }, "");
const ansiComment = `${hash} The literal label is shared by old clients.`;
await assertDecision(directives, "ansi.zsh", { content: "label=$'it\\'s'\n" + ansiComment + "\n" }, authored("ansi.zsh", 2, ansiComment));

await assertDecision(intent, "literals.py", { content: 'def formatted():\n    f"oaicite"\ndef bytes_value():\n    b"oaicite"\n' }, "");

const dash = "-" + "-";
const dollarQuoted = `SELECT $Label$It's ${dash} literal\n$label$Another ${dash} literal\n`;
await assertDecision(directives, "literal.sql", { content: `${dollarQuoted}$Label$;\n` }, "");
const sqlNote = `$Label$; ${dash} The result is consumed by older clients.`;
await assertDecision(directives, "literal.sql", { content: `${dollarQuoted}${sqlNote}\n` }, authored("literal.sql", 3, sqlNote));

const routineNote = `  ${dash} Now we retry the request.`;
for (const [path, head, tail] of [
	["function.sql", "CREATE FUNCTION retry() RETURNS void AS $$", "$$ LANGUAGE plpgsql;"],
	["procedure.sql", "CREATE PROCEDURE retry() LANGUAGE plpgsql AS $body$", "$body$;"],
	["anonymous.sql", "DO $code$", "$code$;"],
] as const) {
	const content = `${head}\nBEGIN\n${routineNote}\n  NULL;\nEND;\n${tail}\n`;
	await assertDecision(directives, path, { content }, authored(path, 3, routineNote));
}

for (const [path, content, row] of [
	["mysql.sql", `DELIMITER $$\nCREATE PROCEDURE retry()\nBEGIN\n${routineNote}\n  SELECT 1;\nEND$$\nDELIMITER ;\n`, 4],
	["psql.sql", `\\set ON_ERROR_STOP on\n\nCREATE FUNCTION retry() RETURNS void AS $$\nBEGIN\n${routineNote}\n  NULL;\nEND;\n$$ LANGUAGE plpgsql;\n`, 5],
	["snowflake.sql", `EXECUTE IMMEDIATE $$\nBEGIN\n${routineNote}\n  RETURN 1;\nEND;\n$$;\n`, 3],
] as const) {
	await assertDecision(directives, path, { content }, authored(path, row, routineNote));
}

const attributeDoc = [
	"GLOBAL_TIMEOUT = 30",
	'"""Global fallback delay."""',
	"class Config:",
	"    timeout: int = 30",
	'    """Request timeout in seconds."""',
	"    def __init__(self):",
	"        self.transport = make_transport()",
	'        """The transport used for retries."""',
].join("\n") + "\n";
await assertDecision(attributes, "config.py", { content: attributeDoc }, "");
const otherString = '    """Narration after a local assignment."""';
await assertDecision(attributes, "local.py", { content: `def f():\n    value = 1\n${otherString}\n` }, authored("local.py", 3, otherString));
await assertDecision(attributes, "artifact.py", { content: 'timeout = 30\n"""See oaicite."""\n' }, [
	"substrate: this edit adds sentences the prose policy refuses",
	"artifact.py:2: prose/artifacts: chat-citation: oaicite",
	"Rewrite these sentences in plain language.",
].join("\n"));

const prologues = "'use strict';\n'use client';\nfunction f() { 'use server'; use(); }\n";
await assertDecision(directives, "prologues.ts", { content: prologues }, "");
const fakePrologue = "'TODO: restate what the loader does';";
await assertDecision(directives, "fake-prologue.ts", { content: `'use strict';\n${fakePrologue}\n` }, authored("fake-prologue.ts", 2, fakePrologue));
await assertDecision(intent, "fake-prologue.ts", { content: `'use strict';\n${fakePrologue}\n` }, intentFinding("fake-prologue.ts", 2, "todo-chatter", fakePrologue));
for (const [path, head, statement, tail] of [
	["bare.py", "def f():\n    value = 1\n", '    \"\"\"Now we parse the header.\"\"\"', "    return value\n"],
	["bare.ts", "function f() {\n  const value = 1;\n", "  'Now we parse the header.';", "  return value;\n}\n"],
] as const) {
	const input = { content: `${head}${statement}\n${tail}` };
	await assertDecision(directives, path, input, authored(path, 3, statement));
	await assertDecision(intent, path, input, intentFinding(path, 3, "narration", statement));
}

const chunkName = `${slash}* webpackChunkName: 'fixture' */`;
const importComment = `const lazy = import('./fixture' ${chunkName});`;
await assertDecision(directives, "option.ts", { content: `${importComment}\n` }, "");
const fakeImport = `loader.import(${chunkName} './fixture');`;
await assertDecision(directives, "option.ts", { content: `${fakeImport}\n` }, authored("option.ts", 1, fakeImport));

const generatedGo = `${line} Code generated by protoc-gen-go-grpc. DO NOT EDIT.\n${line} versions:\n${line} - protoc-gen-go-grpc v1.5.1\npackage sample\n\n${line} HealthClient is the client API for Health service.\ntype HealthClient interface{}\n`;
writeFileSync(join(directives, "generated_grpc.pb.go"), generatedGo);
await assertPostScan(directives, undefined, `Warning: new generated-file header at generated_grpc.pb.go:1: ${line} Code generated by protoc-gen-go-grpc. DO NOT EDIT.`);
unlinkSync(join(directives, "generated_grpc.pb.go"));

const luaOverlap = `local x = 1\n${dash}${dash}\nreturn x\n`;
await assertDecision(directives, "overlap.lua", { content: luaOverlap }, authored("overlap.lua", 2, `${dash}${dash}`));
writeFileSync(join(directives, "overlap.lua"), luaOverlap);
await assertPostScan(directives, `overlap.lua:2: authored-comment: ${dash}${dash}`);

const narration = `${hash} Now we loop over the items and return the first match`;
const trailing = `import os  ${hash} noqa: F401\n${narration}\nx = 1\n`;
await assertDecision(intent, "trailing.py", { content: trailing }, intentFinding("trailing.py", 2, "narration", narration));

const tagged = `package sample\nfunc f() int {\n    x := 1\n    ${line} SAFETY: the buffer remains pinned for this call;\n    ${line} this is why the pointer may cross the cgo boundary.\n    return x\n}\n`;
await assertDecision(intent, "tagged.go", { content: tagged }, "");
const firstMarkerLine = `x = 1\n${hash} gate:allow-comment The vendor retries on disconnect,\n`;
writeFileSync(join(intent, "marker-continuation.py"), `${firstMarkerLine}y = 2\n`);
await assertDecision(intent, "marker-continuation.py", {
	content: `${firstMarkerLine}${hash} then recovers the stream on the next event.\ny = 2\n`,
}, "");
const bodyNote = `  ${dash}-Now we loop over the items and return the first match`;
await assertDecision(attributes, "lua-body.lua", {
	content: `local function f()\n${bodyNote}\n  return 42\nend\nreturn f\n`,
}, authored("lua-body.lua", 2, bodyNote));
const kubeNote = `  ${line} +kubebuilder:object:root=true`;
await assertDecision(directives, "kube-body.go", {
	content: `package sample\nfunc f() int {\n${kubeNote}\n  return 42\n}\n`,
}, authored("kube-body.go", 3, kubeNote));
await assertDecision(directives, "scaffold.go", {
	content: `package main\nimport (\n  "os"\n  ${line} +kubebuilder:scaffold:imports\n)\nfunc init() {\n  ${line} +kubebuilder:scaffold:scheme\n}\nfunc main() {\n  ${line} +kubebuilder:scaffold:builder\n  os.Exit(0)\n}\n`,
}, "");
const scaffoldSlug = "+kubebuilder:scaffold:now-we-loop-over-the-items-and-return-the-first-match";
await assertDecision(directives, "scaffold-prose.go", {
	content: `package main\nfunc main() {\n  ${line} ${scaffoldSlug}\n}\n`,
}, authored("scaffold-prose.go", 3, `  ${line} ${scaffoldSlug}`));
await assertDecision(directives, "scaffold-prose.yml", {
	content: `replicas: 3\n${hash} ${scaffoldSlug}\nimage: app:1.0\n`,
}, authored("scaffold-prose.yml", 2, `${hash} ${scaffoldSlug}`));
const markerProse = `${line} +kubebuilder:note="We keep the loader enabled because the old client requires it"`;
await assertDecision(directives, "marker-prose.go", {
	content: `package api\n${markerProse}\ntype Cache struct {}\n`,
}, authored("marker-prose.go", 2, markerProse));
await assertDecision(directives, "kube-openapi-doc.go", {
	content: `${line} +k8s:deepcopy-gen=package\n${line} +k8s:openapi-gen=true\n${line} +k8s:openapi-model-package=io.example.api.widgets.v1\n${line} +groupName=widgets.example.io\n\npackage v1\n`,
}, "");
await assertDecision(directives, "kube-status.go", {
	content: `package v1\n\n${line} +genclient:onlyVerbs=create,get\n${line} +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object,fmt.Stringer\n${line} +k8s:prerelease-lifecycle-gen:replacement=wardle.example.com,v1,Flunder\ntype Status struct {\n  ${line} +patchMergeKey=type\n  ${line} +patchStrategy=merge\n  ${line} +listType=map\n  ${line} +listMapKey=type\n  ${line} +k8s:beta(since: "1.38")=+k8s:ifEnabled(Feature)=+k8s:required\n  Conditions []Condition\n}\n`,
}, "");
const nestedMarkerProse = `${line} +k8s:beta(since: "1.38")=+k8s:note="We keep the loader enabled because the old client requires it"`;
await assertDecision(directives, "nested-marker-prose.go", {
	content: `package api\n${nestedMarkerProse}\ntype Cache struct {}\n`,
}, authored("nested-marker-prose.go", 2, nestedMarkerProse));
await assertDecision(directives, "kube-marker-values.go", {
	content: `package v1\n\ntype FooSpec struct {\n  ${line} +kubebuilder:validation:Pattern=^[a-z0-9]([-a-z0-9]*[a-z0-9])?$\n  Name string\n\n  ${line} +default=[80,443]\n  Ports []int\n}\n`,
}, "");
await assertDecision(directives, "kube-internal-values.go", {
	content: `${line} +groupName=\n\npackage v1\n\n${line} +protobuf.nullable=true\n${line} +protobuf.options.(gogoproto.goproto_stringer)=false\ntype UserInfo map[string][]string\n\n${line} +enum\ntype Strategy string\nconst (\n  Default Strategy = "Default"\n  ${line} +featureGate=StatefulSetRecreateStrategy\n  Recreate Strategy = "Recreate"\n)\n\ntype Spec struct {\n  ${line} +featureGate=GateA,GateB\n  ${line} +patchStrategy=merge,retainKeys\n  ${line} +default=ref(Default)\n  Strategy Strategy\n\n  ${line} +k8s:deprecated=state,protobuf=3\n}\n`,
}, "");
const markerFieldProse = `  ${line} +kubebuilder:printcolumn:name="Age",priority="We keep the loader enabled because the old client requires it"`;
await assertDecision(directives, "marker-field-prose.go", {
	content: `package v1\ntype Spec struct {\n${markerFieldProse}\n  Value int\n}\n`,
}, authored("marker-field-prose.go", 3, markerFieldProse));
const declarationDoc = `${slash}**\n   * Invoice total in cents.\n   * The payment provider adds taxes after checkout,\n   * so this total excludes them.\n   */`;
for (const repo of [intent, attributes]) {
	await assertDecision(repo, "billing.ts", {
		content: `export namespace Billing {\n  ${declarationDoc}\n  export const total = 1;\n}\n\ndeclare module "express" {\n  ${declarationDoc}\n  interface Request { tenant?: string; }\n}\n\ndeclare global {\n  ${declarationDoc}\n  interface Window { invoice: number; }\n}\n`,
	}, "");
	await assertDecision(repo, "signup.ts", {
		content: `export function SignupForm() {\n  ${declarationDoc}\n  function onSubmit() { return 42; }\n  return onSubmit;\n}\n`,
	}, "");
	await assertDecision(repo, "constructor.ts", {
		content: `export class Billing {\n  constructor() {\n    ${declarationDoc}\n    this.cents = 0;\n  }\n  readonly cents: number;\n}\n`,
	}, "");
	await assertDecision(repo, "callback.ts", {
		content: `export function build() {\n  ${declarationDoc}\n  return () => 42;\n}\n`,
	}, "");
	await assertDecision(repo, "directive-gap.ts", {
		content: `export function total() {\n  ${declarationDoc}\n  ${line} eslint-disable-next-line prefer-const\n  let invoice = 0;\n  return invoice;\n}\n`,
	}, "");
}
const danglingDoc = `  ${slash}** TODO: handle a missing invoice */`;
await assertDecision(intent, "dangling.ts", {
	content: `export function total() {\n${danglingDoc}\n  return 42;\n}\n`,
}, intentFinding("dangling.ts", 2, "todo-chatter", danglingDoc));
await assertDecision(attributes, "decorated.ts", {
	content: `export class Cache {\n  ${slash}**\n   * A completed entry is retained for one poll cycle.\n   * Only replies from connected peers can refresh it.\n   * The registry owns the key used to retrieve it.\n   */\n  @Get("answer")\n  async answer() { return 42; }\n}\n`,
}, "");
await assertDecision(directives, "actions.ts", {
	content: "'use node';\nexport async function run() {\n  'use no memo';\n  return 42;\n}\n",
}, "");

const shellNote = `${hash} now we parse the header here.`;
const shellBody = `printf 'ready\\n'\n${shellNote}\nprintf 'done\\n'\n`;
for (const prefix of ["#!/usr/bin/env -S -u TERM bash\n", ""]) {
	await assertDecision(shebang, "tool", { content: prefix + shellBody }, intentFinding("tool", prefix ? 3 : 2, "narration", shellNote));
}
writeFileSync(join(shebang, "tool"), "printf 'ready\\n'\n");
await assertDecision(shebang, "tool", { content: shellBody }, intentFinding("tool", 2, "narration", shellNote));
writeFileSync(join(shebang, "tool"), shellBody);
await assertPostScan(shebang, `tool:2: narration: ${shellNote}`);
const pylint = `${hash} pylint: disable=invalid-name  ${narration}`;
await assertDecision(directives, "pylint.py", { content: `${pylint}\nx = 1\n` }, authored("pylint.py", 1, pylint));

const example = `package example\nfunc Example() {\n    println(\"hello\")\n    ${line} Output:\n    ${line} hello\n}\n`;
await assertDecision(directives, "example_test.go", { content: example }, "");
for (const [path, content] of [
	["goose.sql", `${dash} +goose Up\nCREATE TABLE t (id int);\n${dash} +goose Down\nDROP TABLE t;\n`],
	["dbmate.sql", `${dash} migrate:up transaction:false\nCREATE TABLE t (id int);\n${dash} migrate:down\nDROP TABLE t;\n`],
	["sqlc.sql", `${dash} name: GetAuthor :one\nSELECT id FROM authors WHERE id = $1;\n`],
	["plv8.sql", "CREATE FUNCTION decr(n integer) RETURNS integer AS $$\n  for (var i = n; i > 0; i--) {}\n  return n;\n$$ LANGUAGE plv8;\n"],
	["format.ts", `${slash}** @format */\n\nexport const x = 1;\n`],
	["pragma.py", `def f(): ${hash} pragma: nocover\n    return 1\n`],
	["modeline.cpp", `${line} -*- C++ -*-\nint value;\n`],
	["guard.h", `#ifndef GUARD_H_\n#define GUARD_H_\nnamespace foo {\nint value;\n}  ${line} namespace foo\n#endif  ${line} GUARD_H_\n`],
	["types.go", `package fixture\n${line} +kubebuilder:object:root=true\ntype Example struct{}\n`],
	["notice.go", `${line} Copyright 2017 The Gitea Authors. All rights reserved.\n${line} Use of this source code is governed by a MIT-style\n${line} license that can be found in the LICENSE file.\n\npackage fixture\n`],
] as const) {
	await assertDecision(directives, path, { content }, "");
}

await assertDecision(attributes, "answer.go", {
	content: `${line} Package sample provides answers.\npackage sample\n\n${line} Answer returns the size of the sample.\nfunc Answer() int { return 42 }\n`,
}, "");
await assertDecision(attributes, "answer.lua", {
	content: `${dash}-Returns the answer.\n${dash}-@return integer\nlocal function answer() return 42 end\nreturn answer\n`,
}, "");
const ordinaryBlock = `    ${slash}** TODO: handle the error */`;
await assertDecision(intent, "block.go", { content: `package sample\nfunc f() {\n${ordinaryBlock}\n    use()\n}\n` }, intentFinding("block.go", 3, "todo-chatter", ordinaryBlock));

const early = `${line} The router owns the cache key.`;
const late = `${line} Requests must hold the active lease.`;
const ordered = `${"int value;\n".repeat(7)}${early}\nint after;\n${late}\n`;
await assertDecision(directives, "order.h", { content: ordered }, authored("order.h", 8, early, [`order.h:10: authored-comment: ${late}`]));

const legacyPath = "encoding.cpp";
const legacySource = (tail: string) => new Uint8Array([
	...encoder.encode('const char *label = "caf'), 0xe9, ...encoder.encode(`";\n${tail}\n`),
]);
const legacyEdit = `int version; ${contract}`;
writeFileSync(join(directives, legacyPath), legacySource("int version;"));
await assertDecision(directives, legacyPath, { old_string: "int version;", new_string: legacyEdit }, "", "Edit");
writeFileSync(join(directives, legacyPath), legacySource(legacyEdit));
const staged = Bun.spawnSync(["git", "add", "--", legacyPath], { cwd: directives, stdin: "ignore", stdout: "pipe", stderr: "pipe" });
if (staged.exitCode !== 0) throw new Error(decoder.decode(staged.stderr));
await assertPostScan(directives, `${legacyPath}:2: authored-comment: ${legacyEdit}`);
