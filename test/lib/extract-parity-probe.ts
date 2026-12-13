import { writeFileSync } from "node:fs";
import { join } from "node:path";
import { createProbe } from "./pi-probe";

const [kit, intent, directives, attributes] = process.argv.slice(2);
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

async function assertPostRefusal(repo: string, finding: string) {
	const command = "sh render";
	const scan = claude(repo, "changed-files-scan", {
		hook_event_name: "PostToolUse", tool_name: "Bash", tool_input: { command },
	});
	if (scan.exit !== 2 || scan.stdout !== "" || !scan.stderr.split("\n").includes(finding)) {
		throw new Error(`Claude post-tool scan omitted ${JSON.stringify(finding)}: ${JSON.stringify(scan)}`);
	}
	const rendered = await probe.resultAll({
		toolName: "bash", toolCallId: `extract-${calls++}`, input: { command },
		content: [{ type: "text", text: "render complete" }], isError: false,
	}, probe.context(repo)) as { content?: Array<{ text?: string }> } | null;
	const messages = rendered?.content?.slice(1).map(({ text }) => text);
	const expected = `\n[substrate — fix before proceeding]\n${scan.stderr.trimEnd()}`;
	if (messages?.length !== 1 || messages[0] !== expected) {
		throw new Error(`omp post-tool scan differs from Claude: expected ${JSON.stringify(expected)}, got ${JSON.stringify(messages)}`);
	}
}

function authored(path: string, row: number, text: string) {
	return [
		"substrate: this edit adds comments the comment policy refuses",
		`${path}:${row}: authored-comment: ${text}`,
		"This repository allows no authored comments except machine directives. Delete them and move the fact into names or structure.",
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

const prologues = "'use strict';\n'use client';\n'implementation directive';\nfunction f() { 'use server'; use(); }\n";
await assertDecision(directives, "prologues.ts", { content: prologues }, "");
for (const [path, head, statement, tail] of [
	["bare.py", "def f():\n    value = 1\n", '    \"\"\"Now we parse the header.\"\"\"', "    return value\n"],
	["bare.ts", "function f() {\n  const value = 1;\n", "  'Now we parse the header.';", "  return value;\n}\n"],
] as const) {
	const input = { content: `${head}${statement}\n${tail}` };
	await assertDecision(directives, path, input, authored(path, 3, statement));
	await assertDecision(intent, path, input, [
		"substrate: this edit adds comments the comment policy refuses",
		`${path}:3: narration: ${statement}`,
		"Delete these comments, or move the fact into names or structure. A comment that stays states a reason, invariant, unit or external constraint the code cannot show, for example: // The API drops the first request after a deploy, so retry once (#412).",
	].join("\n"));
}

const chunkName = `${slash}* webpackChunkName: 'fixture' */`;
const importComment = `const lazy = import('./fixture' ${chunkName});`;
await assertDecision(directives, "option.ts", { content: `${importComment}\n` }, "");
const fakeImport = `loader.import(${chunkName} './fixture');`;
await assertDecision(directives, "option.ts", { content: `${fakeImport}\n` }, authored("option.ts", 1, fakeImport));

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
await assertPostRefusal(directives, `${legacyPath}:2: authored-comment: ${legacyEdit}`);
