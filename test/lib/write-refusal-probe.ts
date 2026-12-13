import { appendFileSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { bootProbe } from "./pi-probe";

const [kit, repo] = process.argv.slice(2);
const filename = "project.yml";
const path = join(repo, filename);
const version = join(repo, ".substrate", "VERSION");
const original = "alpha\nbeta\n";
const authored = "#" + " The API retries after a deploy.";
const marked = `${authored} gate:allow-comment`;
const probe = await bootProbe(join(kit, "core/omp/substrate-quality.ts"));
const interactive = probe.context(repo, { hasUI: true, approve: true }, "interactive-write");
const headless = probe.context(repo, { hasUI: false, approve: true }, "headless-write");

function assert(ok: unknown, message: string): asserts ok {
	if (!ok) throw new Error(message);
}

type HookResult = { exitCode: number | null; stdout: string; stderr: string };
type OmpOutcome = { asks: string[]; blocks: unknown[] };

const decoder = new TextDecoder();

function hook(name: string, payload: object): HookResult {
	const result = Bun.spawnSync([process.env.SUBSTRATE_ENGINE_BIN!, "hook", name], {
		cwd: repo,
		stdout: "pipe", stderr: "pipe",
		stdin: new TextEncoder().encode(JSON.stringify({ ...payload, cwd: repo })),
	});
	return { exitCode: result.exitCode, stdout: decoder.decode(result.stdout), stderr: decoder.decode(result.stderr) };
}

function claude(tool_name: string, input: object, target = filename, permission_mode = "default") {
	return hook("protect-paths", {
		hook_event_name: "PreToolUse", tool_name, permission_mode, tool_input: { ...input, file_path: join(repo, target) },
	});
}

let toolCalls = 0;
async function omp(toolName: string, input: object, context = interactive): Promise<OmpOutcome> {
	const count = probe.prompts.length;
	const output = await probe.callAll("tool_call", { toolName, toolCallId: `write-refusal-${toolCalls++}`, input }, context);
	const asks = probe.prompts.slice(count).map(({ message }) => message);
	const blocks = output.flatMap((item) =>
		item && typeof item === "object" && "block" in item && item.block === true ? ["reason" in item ? item.reason : undefined] : [],
	);
	return { asks, blocks };
}

function hookOutput(result: HookResult) {
	return `exit ${result.exitCode}, stdout ${JSON.stringify(result.stdout.toString())}, stderr ${JSON.stringify(result.stderr.toString())}`;
}

function assertClaudeAllowed(label: string, result: HookResult) {
	assert(result.exitCode === 0 && !result.stdout.length && !result.stderr.length,
		`${label}: expected a silent allow, got ${hookOutput(result)}`);
}

function assertOmpAllowed(label: string, observed: OmpOutcome) {
	assert(observed.asks.length === 0 && observed.blocks.length === 0,
		`${label}: expected no ask or block, got ${JSON.stringify(observed)}`);
}

function assertPostFinding(label: string, target: string, after: string, line: number) {
	const file = join(repo, target);
	const before = readFileSync(file, "utf8");
	writeFileSync(file, after);
	const result = hook("changed-files-scan", {
		hook_event_name: "PostToolUse", tool_name: "Bash", tool_input: { command: "sh render" },
	});
	writeFileSync(file, before);
	const finding = `${target}:${line}: authored-comment: ${authored}`;
	assert(result.exitCode === 2 && !result.stdout.length && result.stderr.toString().split(/\r?\n/).includes(finding),
		`${label}: expected changed-files-scan to exit 2 with ${finding}, got ${hookOutput(result)}`);
}

const write = { content: `${original}${authored}\n` };
const replace = { old_string: "beta", new_string: `beta\n${authored}` };
const replaceBatch = { edits: [{ old_string: "beta", new_string: "temporary" }, { ...replace, old_string: "temporary" }] };
const jsonPatch = { path: filename, edits: [{ op: "update", diff: `@@\n beta\n+${authored}` }] };
const hashline = { input: `*** Begin Patch\n[${filename}#0063]\nPUT >$:\n+${authored}\n*** End Patch\n` };
const applyPatch = { input: `*** Begin Patch\n*** Update File: ${filename}\n@@\n beta\n+${authored}\n*** End Patch\n` };
const claudeEdits = [["Write", write], ["Edit", replace], ["MultiEdit", replaceBatch]] as const;
const ompEdits = [
	["write", { ...write, path: filename }], ["edit", { ...replace, path: filename }], ["edit", jsonPatch], ["edit", hashline], ["edit", applyPatch],
] as const;
const refusal = [
	"substrate: this edit adds comments the comment policy refuses",
	`${filename}:3: authored-comment: ${authored}`,
	"This repository allows no authored comments except machine directives. Delete them and move the fact into names or structure.",
].join("\n");

for (const [tool, input] of claudeEdits) {
	const result = claude(tool, input);
	assert(result.exitCode === 2 && !result.stdout.length && result.stderr.toString() === `${refusal}\n`,
		`${tool} differs from the expected Claude refusal: ${result.stderr.toString()}`);
}
for (const [tool, input] of ompEdits) {
	const observed = await omp(tool, input);
	assert(observed.asks.length === 0 && observed.blocks.length === 1 && observed.blocks[0] === refusal,
		`omp differed from the Claude refusal: ${JSON.stringify({ input, observed })}`);
}

async function assertMarkerApproval(target: string, content: string, question: string) {
	const input = { content };
	const claudeAsk = claude("Write", input, target);
	assert(claudeAsk.exitCode === 0 && !claudeAsk.stderr.length, `${target}: Claude did not ask: ${hookOutput(claudeAsk)}`);
	const output = JSON.parse(claudeAsk.stdout.toString()).hookSpecificOutput;
	assert(output?.permissionDecision === "ask" && output.permissionDecisionReason === question,
		`${target}: expected Claude to ask ${question}, got ${JSON.stringify(output)}`);
	const claudeBypass = claude("Write", input, target, "bypassPermissions");
	assert(claudeBypass.exitCode === 2 && !claudeBypass.stdout.length && claudeBypass.stderr.toString().startsWith(`${question}\n`),
		`${target}: Claude bypass mode did not refuse the marker with ${question}: ${hookOutput(claudeBypass)}`);

	const ompInput = { ...input, path: target };
	const approved = await omp("write", ompInput);
	assert(approved.asks.length === 1 && approved.asks[0] === question && approved.blocks.length === 0,
		`${target}: omp did not honor interactive approval: ${JSON.stringify(approved)}`);
	const refused = await omp("write", ompInput, headless);
	assert(refused.asks.length === 0 && refused.blocks.length === 1 && refused.blocks[0] ===
		`${question}\nThis session has no UI to ask the user, so the change is blocked. Hand it to the user.`,
		`${target}: omp did not refuse a marker without a UI: ${JSON.stringify(refused)}`);
}

await assertMarkerApproval(filename, `${original}${marked}\n`,
	`Approve the new gate:allow-comment at ${filename}:3? It exempts this text from the comment policy: ${marked}`);
const prose = "The record ends with turn0search2. <!-- gate:allow-prose -->";
await assertMarkerApproval("README.md", `${prose}\n`,
	`Approve the new gate:allow-prose at README.md:1? It exempts this text from the prose policy: ${prose}`);
assert(readFileSync(path, "utf8") === original, "The hook changed a file before the write ran");

const crlf = "crlf.yml";
const crlfEdit = { ...replace, new_string: `beta\r\n${authored}` };
const crlfCase = "Claude Edit on CRLF";
assertClaudeAllowed(crlfCase, claude("Edit", crlfEdit, crlf));
assertPostFinding(crlfCase, crlf, `alpha\r\n${crlfEdit.new_string}\r\n`, 3);

const staleHashline = { input: hashline.input.replace("#0063]", "#A1B2]") };
const hashlineCase = "omp edit with a stale hashline header";
assertOmpAllowed(hashlineCase, await omp("edit", staleHashline));
assertPostFinding(hashlineCase, filename, write.content, 3);

const python = "job.py";
const pythonWrite = { content: `values = [1]\n${authored}\n` };
const claudePythonCase = "Claude Write over malformed Python";
assertClaudeAllowed(claudePythonCase, claude("Write", pythonWrite, python));
assertPostFinding(claudePythonCase, python, pythonWrite.content, 2);
const ompPythonCase = "omp write over malformed Python";
assertOmpAllowed(ompPythonCase, await omp("write", { ...pythonWrite, path: python }));
assertPostFinding(ompPythonCase, python, pythonWrite.content, 2);

function finishLegacyEdit(label: string) {
	appendFileSync(path, `${authored}\n`);
	assert(readFileSync(path, "utf8") === write.content, `${label}: expected the exact edited file on 0.4.7`);
	writeFileSync(path, original);
}

writeFileSync(version, "0.4.7\n");
for (const [tool, input] of claudeEdits) {
	const label = `Claude ${tool} on 0.4.7`;
	assertClaudeAllowed(label, claude(tool, input));
	finishLegacyEdit(label);
}
for (const [tool, input] of ompEdits) {
	const label = `omp ${tool} on 0.4.7 with ${JSON.stringify(input)}`;
	assertOmpAllowed(label, await omp(tool, input));
	finishLegacyEdit(label);
}
