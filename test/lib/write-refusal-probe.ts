import { appendFileSync, mkdirSync, readFileSync, symlinkSync, unlinkSync, writeFileSync } from "node:fs";
import { dirname, isAbsolute, join } from "node:path";
import { ompOperand } from "../../core/omp/substrate-quality/checkouts";
import { createProbe } from "./pi-probe";

const [kit, repo, legacy] = process.argv.slice(2);
const filename = "project.yml";
const path = join(repo, filename);
const version = join(repo, ".substrate", "VERSION");
const original = "alpha\nbeta\n";
const authored = "#" + " The API retries after a deploy.";
const marked = `${authored} gate:allow-comment`;
const probe = createProbe();
let editDescription = "Sloppy edits";
const extension = await import(join(kit, "core/omp/substrate-quality.ts"));
extension.default(Object.assign(probe.pi, {
	getAllTools: () => [{ name: "edit", description: editDescription, sourceInfo: { source: "builtin" } }],
	getActiveTools: () => ["edit", "write"],
}));
const interactive = probe.context(repo, { hasUI: true, approve: true }, "interactive-write");
const headless = probe.context(repo, { hasUI: false, approve: true }, "headless-write");

function assert(ok: unknown, message: string): asserts ok {
	if (!ok) throw new Error(message);
}

type HookResult = { exitCode: number | null; stdout: string; stderr: string };
type OmpOutcome = { asks: string[]; blocks: unknown[]; warnings: string[] };

const decoder = new TextDecoder();

function hook(name: string, payload: object, cwd = repo): HookResult {
	const result = Bun.spawnSync([process.env.SUBSTRATE_ENGINE_BIN!, "hook", name], {
		cwd,
		env: name === "changed-files-scan" ? { ...process.env, TMPDIR: join(repo, "..", "claude-scan-cache") } : undefined,
		stdout: "pipe", stderr: "pipe",
		stdin: new TextEncoder().encode(JSON.stringify({ ...payload, cwd })),
	});
	return { exitCode: result.exitCode, stdout: decoder.decode(result.stdout), stderr: decoder.decode(result.stderr) };
}

function claude(tool_name: string, input: object, target = filename, permission_mode = "default", cwd = repo) {
	const file_path = isAbsolute(target) || /^[a-z][a-z0-9+.-]*:\/\//i.test(target) ? target : join(cwd, target);
	return hook("protect-paths", { hook_event_name: "PreToolUse", tool_name, permission_mode, tool_input: { ...input, file_path } }, cwd);
}

let toolCalls = 0;
async function omp(toolName: string, input: object, context = interactive): Promise<OmpOutcome> {
	const count = probe.prompts.length;
	const output = await probe.callAll("tool_call", { toolName, toolCallId: `write-refusal-${toolCalls++}`, input }, context);
	const asks = probe.prompts.slice(count).map(({ message }) => message);
	const blocks = output.flatMap((item) =>
		item && typeof item === "object" && "block" in item && item.block === true ? ["reason" in item ? item.reason : undefined] : [],
	);
	const warnings = output.flatMap((item) =>
		item && typeof item === "object" && "additionalContext" in item && typeof item.additionalContext === "string" ? [item.additionalContext] : [],
	);
	return { asks, blocks, warnings };
}

function hookOutput(result: HookResult) {
	return `exit ${result.exitCode}, stdout ${JSON.stringify(result.stdout.toString())}, stderr ${JSON.stringify(result.stderr.toString())}`;
}

function assertClaudeAllowed(label: string, result: HookResult) {
	assert(result.exitCode === 0 && !result.stdout.length && !result.stderr.length,
		`${label}: expected a silent allow, got ${hookOutput(result)}`);
}

function assertOmpAllowed(label: string, observed: OmpOutcome) {
	assert(observed.asks.length === 0 && observed.blocks.length === 0 && observed.warnings.length === 0,
		`${label}: expected a silent allow, got ${JSON.stringify(observed)}`);
}

function claudeAskReason(result: HookResult): string | undefined {
	if (result.exitCode !== 0 || result.stderr || !result.stdout) return;
	const output = JSON.parse(result.stdout).hookSpecificOutput;
	if (output?.permissionDecision === "ask") return output.permissionDecisionReason;
}

function matchingBlock(claudeResult: HookResult, ompResult: OmpOutcome): boolean {
	return claudeResult.exitCode === 2 && claudeResult.stdout === "" && ompResult.asks.length === 0 &&
		ompResult.blocks.length === 1 && ompResult.blocks[0] === claudeResult.stderr.trim();
}

const noApproval = "This session cannot ask the user, so the change is blocked. Hand it to the user.";

const bashEdit = { command: "printf updated > answer.yml" };
const bashPolicy = { hook_event_name: "PreToolUse", tool_input: bashEdit };
const bashQuestion = claudeAskReason(hook("protect-command", bashPolicy));
const bashApproved = await omp("bash", bashEdit);
assert(bashQuestion?.includes("ask_paths") && bashApproved.asks.length === 1 && bashApproved.asks[0] === bashQuestion,
	"Claude and omp did not ask the same path question for a Bash write");
assert(matchingBlock(hook("protect-command", { ...bashPolicy, permission_mode: "dontAsk" }), await omp("bash", bashEdit, headless)),
	"Claude and omp without an approval prompt did not refuse the same Bash write");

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
	for (const mode of ["default", "auto", "acceptEdits"]) {
		assert(claudeAskReason(claude("Write", input, target, mode)) === question,
			`${target}: Claude ${mode} did not ask ${question}`);
	}

	const ompInput = { ...input, path: target };
	const approved = await omp("write", ompInput);
	assert(approved.asks.length === 1 && approved.asks[0] === question && approved.blocks.length === 0,
		`${target}: omp did not honor interactive approval: ${JSON.stringify(approved)}`);
	const refused = await omp("write", ompInput, headless);
	for (const mode of ["bypassPermissions", "dontAsk"]) {
		const blocked = claude("Write", input, target, mode);
		assert(matchingBlock(blocked, refused) && refused.blocks[0] === `${question}\n${noApproval}`,
			`${target}: Claude ${mode} and headless omp diverged: ${hookOutput(blocked)} / ${JSON.stringify(refused)}`);
	}
}

const foreignToken = "gate:allow-the-vendor-drops-packets";
const foreignMarker = "#" + ` ${foreignToken}`;
await assertMarkerApproval(filename, `${original}${foreignMarker}\n`,
	`Approve the new ${foreignToken} at ${filename}:3? Substrate does not check this marker, and it exempts this text from the comment policy: ${foreignMarker}`);
const skipMarker = "#" + " gate:allow-skip";
const skipped = { content: `${original}${skipMarker}\n` };
assertClaudeAllowed("the test-skip marker belongs to its own check in Claude", claude("Write", skipped));
assertOmpAllowed("the test-skip marker belongs to its own check in omp", await omp("write", { ...skipped, path: filename }));

await assertMarkerApproval(filename, `${original}${marked}\n`,
	`Approve the new gate:allow-comment at ${filename}:3? It exempts this text from the comment policy: ${marked}`);
const prose = "The record ends with turn0search2. <!-- gate:allow-prose -->";
await assertMarkerApproval("README.md", `${prose}\n`,
	`Approve the new gate:allow-prose at README.md:1? It exempts this text from the prose policy: ${prose}`);
const generated = "#" + " @generated";
await assertMarkerApproval(filename, `${generated}\n${write.content}`,
	`Approve the new generated-file header at ${filename}:1? It exempts the whole file from the comment policy.`);
const protoc = "/" + "/ Code generated by protoc-gen-go. DO NOT EDIT.";
await assertMarkerApproval("schema.pb.go", `${protoc}\n\npackage schema\n`,
	"Approve the new generated-file header at schema.pb.go:1? It exempts the whole file from the comment policy.");
writeFileSync(path, `${generated}\n${original}`);
try {
	const update = { content: `${generated}\n${write.content}` };
	assertClaudeAllowed("an existing generated header in Claude", claude("Write", update));
	assertOmpAllowed("the same existing generated header in omp", await omp("write", { ...update, path: filename }));
} finally {
	writeFileSync(path, original);
}
assert(readFileSync(path, "utf8") === original, "The hook changed a file before the write ran");

const crlf = "crlf.yml";
const crlfEdit = { ...replace, new_string: `beta\r\n${authored}` };
const crlfCase = "Claude Edit on CRLF";
assertClaudeAllowed(crlfCase, claude("Edit", crlfEdit, crlf));
const generatedCRLF = { old_string: "alpha", new_string: `${generated}\r\nalpha` };
const generatedCRLFBlock = claude("Edit", generatedCRLF, crlf, "dontAsk");
assert(generatedCRLFBlock.stderr.startsWith(`Approve the new generated-file header at ${crlf}:1?`) &&
	matchingBlock(generatedCRLFBlock, await omp("edit", { ...generatedCRLF, path: crlf }, headless)),
	"an uncertain CRLF edit introduced a generated header without matching approval");
assertPostFinding(crlfCase, crlf, `alpha\r\n${crlfEdit.new_string}\r\n`, 3);
const crlfPath = join(repo, crlf);
const originalCRLF = readFileSync(crlfPath, "utf8");
writeFileSync(crlfPath, `${generated.replace("generated", "genXrated")}\r\n${originalCRLF}`);
try {
	const composed = { old_string: "genXrated", new_string: "generated" };
	const expected = claude("Edit", composed, crlf, "dontAsk");
	assert(expected.stderr.startsWith(`Approve the new generated-file header at ${crlf}:1?`) &&
		matchingBlock(expected, await omp("edit", { ...composed, path: crlf }, headless)), "a CRLF replacement composed a generated header without approval");
} finally {
	writeFileSync(crlfPath, originalCRLF);
}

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

const failures: string[] = [];
function expect(ok: boolean, message: string) {
	if (!ok) failures.push(message);
}

const sloppy = (target: string, text: string, anchor = "beta") =>
	({ input: `@@:begin\n@@:open ${JSON.stringify(target)}\n@@:find\n${anchor}\n@@:after\n${text}\n@@:end\n` });
const bareHashline = (target: string, text: string) => ({ input: `[${target}#0063]\nPUT >$:\n+${text}\n` });
const hashlineBareBody = (target: string, text: string) => ({ input: `[${target}#0063]\nPUT >$:\n${text}\n` });
const opaqueClaude = (text: string) => ({ edits: [
	{ old_string: "not in the file", new_string: "" },
	{ old_string: "alpha", new_string: `alpha\n${text}` },
] });
for (const [name, form] of [["sloppy", sloppy], ["unwrapped hashline", bareHashline], ["hashline with a bare body row", hashlineBareBody]] as const) {
	const uncertain = form === hashlineBareBody;
	const replacement = (text: string) => ({ old_string: "beta", new_string: `beta\n${text}` });
	const marker = (mode = "default") => uncertain ? claude("MultiEdit", opaqueClaude(marked), filename, mode) : claude("Edit", replacement(marked), filename, mode);
	const approved = await omp("edit", form(filename, marked));
	expect(approved.asks.length === 1 && approved.asks[0] === claudeAskReason(marker()) && approved.blocks.length === 0,
		`${name} and Claude did not require the same marker approval`);
	const refused = await omp("edit", form(filename, marked), headless);
	expect(matchingBlock(marker("dontAsk"), refused) && String(refused.blocks[0]).endsWith(noApproval),
		`${name} diverged from a Claude session that cannot ask`);
	const ordinary = await omp("edit", form(filename, authored), headless);
	expect(uncertain ? ordinary.blocks.length === 0 && ordinary.asks.length === 0
		: matchingBlock(claude("Edit", replacement(authored)), ordinary), `${name} did not handle ordinary slop like Claude`);
	const protectedPath = await omp("edit", form("protected.yml", "plain"));
	expect(matchingBlock(claude("Write", { content: "plain\n" }, "protected.yml"), protectedPath), `${name} diverged on a protected path`);
	const askPath = await omp("edit", form("answer.yml", "plain"));
	expect(askPath.asks.length === 1 && askPath.asks[0] === claudeAskReason(claude("Write", { content: "plain\n" }, "answer.yml")),
		`${name} diverged on a configured ask path`);
}

for (const input of [
	{ input: "#" + " protected.yml\nRename a field.\n" },
	{ input: "*** Update File: protected.yml\n@@\n+plain\n" },
	{ input: "[project.yml#0063]\nMV protected.yml\n" },
	{ input: "[protected.yml]\nPUT >$:\n+plain\n" },
	{ input: "[protected#part.yml#0063]\nMV protected.yml\n" },
	{ input: '["protected.yml"#0063]\nPUT >$:\n+plain\n' },
	{ input: "  ***\tUpdate\tFile:\tprotected.yml\n@@\n+plain\n" },
]) {
	const observed = await omp("edit", input);
	expect(matchingBlock(claude("Write", { content: "plain\n" }, "protected.yml"), observed), `omp missed the protected path for ${JSON.stringify(input)}`);
}
const wrapped = await omp("write", { path: "[[protected.yml]]", content: "plain\n" });
expect(matchingBlock(claude("Write", { content: "plain\n" }, "protected.yml"), wrapped), "a path in two pairs of brackets lost its protection");
const hashPath = await omp("edit", { input: "[base#hash.yml]\nPUT >$:\n+plain\n" });
expect(matchingBlock(claude("Write", { content: "plain\n" }, "base#hash.yml"), hashPath), "an untagged hashline path containing # lost its protection");
assertClaudeAllowed("Claude can address the literal quoted filename", claude("Write", { content: "plain\n" }, '"protected.yml"'));
const oldMarker = await omp("edit", sloppy(filename, "gamma", marked), headless);
const foreignUncertain = await omp("edit", hashlineBareBody(filename, foreignMarker), headless);
expect(matchingBlock(claude("MultiEdit", opaqueClaude(foreignMarker), filename, "dontAsk"), foreignUncertain) &&
	String(foreignUncertain.blocks[0]).includes(`Approve the new ${foreignToken} in ${filename}?`),
	"an uncertain edit was able to insert a foreign marker without approval");
expect(oldMarker.blocks.length === 0 && oldMarker.asks.length === 0, "a marker mentioned only in a Find anchor asked for approval");
const proseInsert = await omp("edit", sloppy("README.md", prose), headless);
expect(String(proseInsert.blocks[0]).includes("gate:allow-prose"), "an uncertain Markdown insertion bypassed its marker ask");
expect(matchingBlock(claude("Write", { content: "{}\n" }, "substrate-baseline.json"),
	await omp("edit", sloppy("substrate-baseline.json", "{}"))), "sloppy bypassed the baseline block");
assertClaudeAllowed("an uncertain Claude MultiEdit", claude("MultiEdit", opaqueClaude(authored)));

for (const url of ["local://probe.yml", "memory://scratch.yml"]) {
	const observed = await omp("write", { path: url, content: `${authored}\n` });
	assertClaudeAllowed(`the same URL ${url} via the engine`, claude("Write", { content: `${authored}\n` }, url));
	expect(observed.blocks.length === 0 && observed.asks.length === 0, `an internal URL was scanned as a file: ${JSON.stringify(observed)}`);
}
const baseline = "substrate-baseline.json";
const baselineWrite = { content: "{}\n" };
const baselineBlock = claude("Write", baselineWrite, baseline);
for (const target of [`@zz:/../${baseline}`, `@git:/../${baseline}`, `@file://tmp/../../${baseline}`]) {
	const raw = hook("protect-paths", { hook_event_name: "PreToolUse", tool_name: "Write", tool_input: { ...baselineWrite, file_path: target } });
	expect(raw.exitCode === 2 && raw.stderr === baselineBlock.stderr &&
		matchingBlock(baselineBlock, await omp("write", { ...baselineWrite, path: target })),
		`the filesystem operand ${target} did not get the plain baseline refusal in both harnesses`);
}
for (const target of [`@local:/../${baseline}`, `@git://tmp/../../${baseline}`]) {
	const raw = hook("protect-paths", { hook_event_name: "PreToolUse", tool_name: "Write", tool_input: { ...baselineWrite, file_path: target } });
	assertClaudeAllowed(`registered URL ${target}`, raw);
	assertOmpAllowed(`registered URL ${target} in omp`, await omp("write", { ...baselineWrite, path: target }));
}

const symlink = `${repo}-linked`;
symlinkSync(repo, symlink, "dir");
const linked = await omp("edit", { ...replace, path: filename }, probe.context(symlink));
expect(linked.blocks[0] === refusal && matchingBlock(claude("Edit", replace, filename, "default", symlink), linked),
	`write refusals through a symlinked cwd diverged: ${JSON.stringify(linked)}`);
expect(matchingBlock(claude("Write", baselineWrite, baseline, "default", symlink), await omp("write", { ...baselineWrite, path: baseline }, probe.context(symlink))),
	"a baseline refusal through a symlinked checkout changed text across harnesses");
const service = join(repo, "svc");
const serviceLink = `${repo}-svc`;
mkdirSync(service);
writeFileSync(join(service, filename), original);
symlinkSync(service, serviceLink, "dir");
const linkedContext = probe.context(serviceLink, { hasUI: true, approve: true });
const serviceBlock = claude("Write", write, filename, "default", serviceLink);
expect(serviceBlock.stderr.includes(`svc/${filename}:3: authored-comment:`) &&
	matchingBlock(serviceBlock, await omp("write", { ...write, path: filename }, linkedContext)), "a symlink into a checkout hid its comment policy");
const serviceAsk = claudeAskReason(claude("Write", baselineWrite, "AGENTS.md", "default", serviceLink));
expect(Boolean(serviceAsk) && (await omp("write", { ...baselineWrite, path: "AGENTS.md" }, linkedContext)).asks[0] === serviceAsk,
	"a symlink into a checkout hid its governance ask in omp");
const outside = dirname(repo);
const remoteAlias = `@${path}`;
const aliased = hook("protect-paths", { hook_event_name: "PreToolUse", tool_name: "Write", tool_input: { ...write, file_path: remoteAlias } }, outside);
expect(aliased.stderr.trim() === refusal && matchingBlock(aliased, await omp("write", { ...write, path: remoteAlias }, probe.context(outside))),
	"a write alias from outside the checkout missed its destination's policy");
const throughParent = `${serviceLink}/../${filename}`;
expect(matchingBlock(claude("Write", write, throughParent, "default", outside),
	await omp("write", { ...write, path: throughParent }, probe.context(outside))),
	"an absolute path containing a symlink before .. did not resolve to the governed target");
for (const target of [`@file://${path}`, `file://${throughParent}`]) {
	const raw = hook("protect-paths", { hook_event_name: "PreToolUse", tool_name: "Write", tool_input: { ...write, file_path: target } }, outside);
	assertClaudeAllowed(`${target} resolves outside the checkout`, raw);
	assertOmpAllowed(`${target} resolves outside the checkout in omp`, await omp("write", { ...write, path: target }, probe.context(outside)));
}
symlinkSync(outside, join(repo, "escape"), "dir");
const escaped = claude("Write", write, "escape/outside.yml");
expect(escaped.stderr.includes("resolves outside the repo") && matchingBlock(escaped, await omp("write", { ...write, path: "escape/outside.yml" })),
	"a write through a link out of the checkout diverged");

symlinkSync("unscanned", join(repo, "source-alias"), "dir");
for (const target of ["unscanned/clean.yml", "source-alias/missing/clean.yml", "scratch/new.yml"]) {
	assertClaudeAllowed(`Claude Write to ${target}`, claude("Write", write, target));
	assertOmpAllowed(`omp write to ${target}`, await omp("write", { ...write, path: target }));
}
expect(matchingBlock(claude("Write", write, "scratch/retained.yml"), await omp("write", { ...write, path: "scratch/retained.yml" })),
	"Claude and omp did not both refuse new comments in a tracked, ignored file");

const configPath = join(repo, "substrate.json");
const goodConfig = readFileSync(configPath, "utf8");
const invalidConfig = goodConfig.replace('"directives"', '"directive"');
writeFileSync(configPath, invalidConfig);
try {
	const repair = { old_string: '"directive"', new_string: '"directives"' };
	const ask = claudeAskReason(claude("Edit", repair, "substrate.json"));
	expect(Boolean(ask) && (await omp("edit", { ...repair, path: "substrate.json" })).asks[0] === ask,
		"repairing invalid substrate.json did not ask in both harnesses");
	assertClaudeAllowed("Claude Write to exempt JSON", claude("Write", { content: "{}\n" }, "data.json"));
	assertOmpAllowed("omp write to exempt JSON", await omp("write", { path: "data.json", content: "{}\n" }));
	expect(matchingBlock(claude("Write", write), await omp("write", { ...write, path: filename })),
		"both harnesses must refuse source writes until the invalid config is repaired");
} finally {
	writeFileSync(configPath, goodConfig);
}

const standalone = "#" + " gate:allow-comment";
writeFileSync(path, `${original}${standalone}\n`);
try {
	const directive = `${original}${standalone}\n${"#"} yamllint disable-line rule:line-length\n`;
	assertClaudeAllowed("an existing marker beside a directive", claude("Write", { content: directive }));
	assertOmpAllowed("an existing marker beside a directive", await omp("write", { path: filename, content: directive }));
	for (const comment of [authored, "#" + " ESLint cleans up this file.", "#" + " TODO: remove in v2"]) {
		const content = `${original}${standalone}\n${comment}\n`;
		const blocked = claude("Write", { content });
		expect(blocked.stderr.includes(`${filename}:4: authored-comment: ${comment}`) &&
			matchingBlock(blocked, await omp("write", { path: filename, content })),
			`Claude and omp differed on the authored comment ${comment}`);
	}
} finally {
	writeFileSync(path, original);
}

const numbered = { path: filename, content: `[${filename}#0063]\n1:alpha\n2:beta\n3:${authored}\n` };
assertClaudeAllowed("literal numbered content from Claude", claude("Write", numbered));
assertOmpAllowed("literal numbered content outside omp hashline mode", await omp("write", numbered));
editDescription = "Hashline patches. Use only lines visible in latest `read`/`grep`";
expect(matchingBlock(claude("Write", write), await omp("write", numbered)), "write missed a comment exposed by stripping its hashline projection");
editDescription = "Sloppy edits";

const warningEvent = { toolName: "write", toolCallId: "hand-written-marker", input: { path: filename },
	content: [{ type: "text", text: "saved" }], isError: false };
appendFileSync(path, `${marked}\n`);
try {
	for (const [claudeTool, ompTool] of [["Write", "write"], ["Edit", "edit"], ["MultiEdit", "edit"], ["NotebookEdit", "apply_patch"]]) {
		const session = `approved-${claudeTool}`;
		const ctx = probe.context(repo, { hasUI: true, approve: true }, session);
		const approved = hook("changed-files-scan", {
			hook_event_name: "PostToolUse", tool_name: claudeTool, session_id: `${session}-claude`, tool_input: { file_path: path },
		});
		assertClaudeAllowed(`post-${claudeTool} marker`, approved);
		expect(await probe.resultAll({ ...warningEvent, toolName: ompTool, toolCallId: session }, ctx) === null,
			`omp warned about a marker written through ${ompTool}`);
		const command = "true";
		const claudeLater = hook("changed-files-scan", {
			hook_event_name: "PostToolUse", tool_name: "Bash", session_id: `${session}-claude`, tool_input: { command },
		});
		expect(claudeLater.exitCode === 0 && !claudeLater.stdout &&
			await probe.resultAll({ ...warningEvent, toolName: "bash", input: { command }, toolCallId: `${session}-later` }, ctx) === null,
			"an unrelated command warned again about an approved edit-tool marker");
	}
	writeFileSync(path, `${original}${foreignMarker}\n`);
	const foreign = hook("changed-files-scan", { hook_event_name: "PostToolUse", tool_name: "Bash", tool_input: { command: "write from shell" } });
	const foreignContext = foreign.stdout ? JSON.parse(foreign.stdout).hookSpecificOutput?.additionalContext : undefined;
	const foreignResult = await probe.resultAll({ ...warningEvent, toolName: "bash", input: { command: "write from shell" }, toolCallId: "foreign-marker" }, interactive) as { content?: { text: string }[] } | null;
	expect(foreign.exitCode === 0 && foreignContext === `Warning: new ${foreignToken} at ${filename}:3: ${foreignMarker}` &&
		foreignResult?.content?.at(-1)?.text === `\n[substrate — non-blocking warning]\n${foreignContext}`,
		`a foreign marker was not reported consistently: ${hookOutput(foreign)} / ${JSON.stringify(foreignResult)}`);
	const other = join(repo, "README.md");
	writeFileSync(other, "The record ends with turn0search2.\n");
	try {
		writeFileSync(path, `${original}${marked.replace("deploy", "restart")}\n`);
		const command = "touch README.md";
		const failed = hook("changed-files-scan", { hook_event_name: "PostToolUse", tool_name: "Bash", tool_input: { command } });
		const mixed = await probe.resultAll({ ...warningEvent, toolName: "bash", input: { command } }, interactive) as { content?: { text: string }[] } | null;
		const actual = mixed?.content?.slice(1).map(({ text }) => text) ?? [];
		expect(failed.exitCode === 2 && failed.stderr.includes("README.md:1") &&
			failed.stderr.includes("Warning: new gate:allow-comment") &&
			JSON.stringify(actual) === JSON.stringify([`\n[substrate — fix before proceeding]\n${failed.stderr.trim()}`]),
			`omp did not present Claude's blocking aggregate verbatim: ${JSON.stringify(actual)} / ${hookOutput(failed)}`);
	} finally {
		unlinkSync(other);
	}
} finally {
	writeFileSync(path, original);
}

const drive = "C:/../";
for (const [tool, input, target] of [
	["write", { path: `${drive}substrate-baseline.json`, content: "{}\n" }, "substrate-baseline.json"],
	["edit", { ...replace, path: `${drive}${filename}` }, filename],
	["edit", sloppy(`${drive}protected.yml`, "plain"), "protected.yml"],
	["edit", { input: `*** Begin Patch\n*** Add File: ${drive}protected.yml\n+plain\n*** End Patch` }, "protected.yml"],
] as const) {
	const expected = target === filename ? claude("Edit", replace) : claude("Write", { content: "{}\n" }, target);
	expect(matchingBlock(expected, await omp(tool, input)), `drive-letter target bypassed policy: ${JSON.stringify(input)}`);
}
for (const target of ["C:\\Users\\x\\repo\\project.yml", "\\\\server\\share\\project.yml", "\\rooted\\project.yml"]) {
	const file = join(repo, target);
	writeFileSync(file, original);
	try {
		const expected = claude("Edit", replace, target);
		const alias = `@${target}`;
		expect(matchingBlock(expected, await omp("edit", { ...replace, path: alias })) &&
			matchingBlock(expected, await omp("edit", sloppy(alias, authored))),
			`a Windows absolute path with @ missed the target for ${JSON.stringify(target)}`);
	} finally {
		unlinkSync(file);
	}
}
process.env.WSL_DISTRO_NAME = "fixture";
try {
	expect(ompOperand("@C:\\Users\\x\\repo\\unused\\..\\.substrate\\VERSION") === "/mnt/c/Users/x/repo/.substrate/VERSION",
		"a Windows drive operand escaped WSL target routing");
} finally {
	delete process.env.WSL_DISTRO_NAME;
}
const fileURL = `file://${path.split("/").map(encodeURIComponent).join("/")}`;
expect(matchingBlock(claude("Write", write), await omp("write", { ...write, path: fileURL })),
	"file URI bypassed write-time slop policy");
const markedWrite = { content: `${original}${marked}\n` };
expect(matchingBlock(claude("Write", markedWrite, filename, "dontAsk"),
	await omp("write", { ...markedWrite, path: fileURL }, headless)), "file URI bypassed headless marker policy");
expect(claude("Write", write, "vendor/dep/inside.yml").exitCode === 0 &&
	(await omp("write", { ...write, path: "vendor/dep/inside.yml" })).blocks.length === 0, "a submodule was scanned as a parent repository file");

async function expectNestedWriteParity(label: string) {
	const nested = "tools/linter/inside.yml";
	const actual = await omp("write", { ...write, path: nested });
	const expected = claude("Write", write, nested);
	expect(expected.exitCode === 0 && !expected.stdout && !expected.stderr &&
		!actual.blocks.length && !actual.asks.length && !actual.warnings.length,
		`${label}: a write inside an untracked Git repository was scanned by its parent`);
	for (const tracked of ["tracked/linter/inside.yml", "tracked/linter/new.yml"]) {
		expect(matchingBlock(claude("Write", write, tracked), await omp("write", { ...write, path: tracked })),
			`${label}: .git inside a directory tracked by the parent hid ${tracked}`);
	}
}
await expectNestedWriteParity("git");

const protectedWrite = { content: "{}\n" };
expect(matchingBlock(claude("Write", protectedWrite, "protected.yml"),
	await omp("write", { ...protectedWrite, path: "~repo/protected.yml" })), "the ~name spelling bypassed a protected path");
for (const target of ["substrate.json", "answer.yml"]) {
	const ask = claudeAskReason(claude("Write", protectedWrite, target));
	expect(Boolean(ask) && (await omp("write", { ...protectedWrite, path: `~repo/${target}` })).asks[0] === ask,
		`the ~name spelling bypassed the ask for ${target}`);
}
for (const space of ["\u00A0", "\u2009", "\u3000"]) {
	expect(matchingBlock(claude("Write", protectedWrite, "legal notice.md"),
		await omp("write", { ...protectedWrite, path: `legal${space}notice.md` })), "a Unicode space bypassed a protected path");
}
const spacedName = "work sheet.yml";
writeFileSync(join(repo, spacedName), original);
try {
	const expected = claude("Edit", replace, spacedName);
	for (const input of [sloppy("work\u00a0sheet.yml", authored), sloppy(`~repo/${spacedName}`, authored)]) {
		expect(matchingBlock(expected, await omp("edit", input)), "a normalized freeform edit was not rebuilt at its real path");
	}
	const literalName = "work\u00a0sheet.yml";
	writeFileSync(join(repo, literalName), original);
	try {
		const fileURI = new URL(join(repo, literalName), "file:///").href;
		expect(matchingBlock(claude("Edit", replace, literalName), await omp("edit", { ...replace, path: fileURI })),
			"a file URL with an escaped Unicode space lost its literal path");
	} finally {
		unlinkSync(join(repo, literalName));
	}
} finally {
	unlinkSync(join(repo, spacedName));
}

const anchor = " * Retry policy for the export client.";
const fuzzyAnchor = anchor.replace("export ", "export  ");
const markerRow = " * Keep the retry gate:allow-comment";
for (const [target, opener, eol] of [["block.js", "/*", "\n"], ["crlf.js", "/*", "\r\n"], ["doc.ts", "/**", "\n"]]) {
	const blockPath = join(repo, target);
	const content = [opener, anchor, " */", "function run() {}", ""].join(eol);
	writeFileSync(blockPath, content);
	try {
		const edit = { old_string: anchor, new_string: `${anchor}${eol}${markerRow}` };
		await expectEditMarkerAsk("exact block edit", target, "Edit", edit, sloppy(target, markerRow, anchor), `at ${target}:3`);
		await expectEditMarkerAsk("whitespace-fuzzy block edit", target, "Edit", { ...edit, old_string: fuzzyAnchor },
			sloppy(target, markerRow, fuzzyAnchor), `in ${target}`);
		if (eol === "\r\n") {
			expect(matchingBlock(claude("Edit", edit, target, "dontAsk"), await omp("edit", { ...edit, path: target }, headless)),
				"an uncertain replace edit in a CRLF block comment did not match Claude");
		}
	} finally {
		unlinkSync(blockPath);
	}
}

async function expectEditMarkerAsk(label: string, target: string, tool: "Edit" | "MultiEdit", edit: object, input: object, location: string) {
	const denied = claude(tool, edit, target, "dontAsk");
	const actual = await omp("edit", input, headless);
	expect(denied.stderr.includes(`Approve the new gate:allow-comment ${location}?`) && matchingBlock(denied, actual),
		`${label}: expected the same marker refusal: ${hookOutput(denied)} / ${JSON.stringify(actual)}`);
	const expectedAsk = claudeAskReason(claude(tool, edit, target));
	const asked = await omp("edit", input);
	expect(Boolean(expectedAsk) && asked.asks.length === 1 && asked.asks[0] === expectedAsk && !asked.blocks.length,
		`${label}: expected the same marker approval`);
}
const fuzzyFile = "fuzzy.js";
const fuzzyPath = join(repo, fuzzyFile);
const typoAnchor = anchor.replace("export", "exprot");
writeFileSync(fuzzyPath, `/*\n${anchor}\n */\nfunction run() {}\n`);
try {
	for (const [label, old, input] of [
		["replace whitespace", fuzzyAnchor, { old_string: fuzzyAnchor, new_string: `${anchor}\n${markerRow}`, path: fuzzyFile }],
		["sloppy typo after", typoAnchor, sloppy(fuzzyFile, markerRow, typoAnchor)],
		["sloppy typo replace", typoAnchor, { input: sloppy(fuzzyFile, `${anchor}\n${markerRow}`, typoAnchor).input.replace("@@:after", "@@:rep") }],
	] as const) {
		await expectEditMarkerAsk(label, fuzzyFile, "Edit", { old_string: old, new_string: `${anchor}\n${markerRow}` }, input, `in ${fuzzyFile}`);
	}
} finally {
	unlinkSync(fuzzyPath);
}

const batchFile = "marker-batch.ts";
const batchPath = join(repo, batchFile);
const batchAnchor = "Usage: run";
const batchMarker = "// keep gate:allow-comment";
const uncomment = "const help = `";
const misSpaced = "Usage:  run";
const convert = [
	{ old_string: uncomment, new_string: "/*" },
	{ old_string: "`;", new_string: "*/" },
];
try {
	writeFileSync(batchPath, `${uncomment}\n${batchAnchor}\n\`;\nfunction run() {}\n`);
	const fuzzyBatch = { edits: [...convert, { old_string: misSpaced, new_string: `${batchAnchor}\n${batchMarker}` }] };
	const patch = sloppy(batchFile, batchMarker, misSpaced).input.replace("@@:find", `${convert.map(
		({ old_string, new_string }) => `@@:find\n${old_string}\n@@:rep\n${new_string}\n`,
	).join("")}@@:find`);
	await expectEditMarkerAsk("sloppy batch changes a string to a comment", batchFile, "MultiEdit", fuzzyBatch, { input: patch }, `in ${batchFile}`);

	const changedAnchor = "Usage: run once";
	writeFileSync(batchPath, `${uncomment}\r\n${batchAnchor}\r\n\`;\r\nfunction run() {}\r\n`);
	const edits = [{ old_string: batchAnchor, new_string: changedAnchor },
		{ old_string: changedAnchor, new_string: `${changedAnchor}\r\n${batchMarker}` }];
	const exactBatch = { edits: [...convert, ...edits] };
	await expectEditMarkerAsk("exact cumulative CRLF batch", batchFile, "MultiEdit", exactBatch, { ...exactBatch, path: batchFile }, `at ${batchFile}:3`);
	const literalBatch = { edits };
	assertClaudeAllowed("exact cumulative batch in a template string", claude("MultiEdit", literalBatch, batchFile, "dontAsk"));
	assertOmpAllowed("same cumulative batch in an omp template string", await omp("edit", { ...literalBatch, path: batchFile }, headless));
} finally {
	unlinkSync(batchPath);
}
const template = "template.ts";
const templatePath = join(repo, template);
const templateAnchor = "render the sample";
writeFileSync(templatePath, `const sample = \`\r\n${templateAnchor}\r\n\`;\r\n`);
try {
	const text = "// gate:allow-comment";
	const edit = { old_string: templateAnchor, new_string: `${templateAnchor}\r\n${text}` };
	assertClaudeAllowed("exact marker text inside a template string", claude("Edit", edit, template, "dontAsk"));
	assertOmpAllowed("same marker text inside an omp template string", await omp("edit", sloppy(template, text, templateAnchor), headless));
	await expectEditMarkerAsk("unplaced marker with unknown template context", template, "Edit", { ...edit, old_string: "render the  sample" },
		sloppy(template, text, "render the  sample"), `in ${template}`);
} finally {
	unlinkSync(templatePath);
}

for (const [target, text] of [["unscanned/new.yml", marked], ["data.json", marked]]) {
	const input = { old_string: "not present", new_string: text };
	expect(claude("Edit", input, target, "dontAsk").exitCode === 0 &&
		(await omp("edit", sloppy(target, text, input.old_string), headless)).blocks.length === 0,
		`an uncertain edit in ${target} asked about a non-marker or an unchecked file`);
}
const magic = { input: `# ${filename}\nAppend the line \`${marked}\` after alpha.\n` };
expect(matchingBlock(claude("MultiEdit", opaqueClaude(marked), filename, "dontAsk"), await omp("edit", magic, headless)),
	"a magic-mode instruction bypassed marker approval");
writeFileSync(path, `${original}${marked.replace("allow-", "allowZZ-")}\n`);
try {
	const deletion = { old_string: "ZZ", new_string: "" };
	const removed = claude("Edit", deletion, filename, "dontAsk");
	expect(removed.stderr.includes(`Approve the new gate:allow-comment at ${filename}:3`) &&
		matchingBlock(removed, await omp("edit", { ...deletion, path: filename }, headless)),
		"deleting the bytes that break a marker did not require approval");
	writeFileSync(path, `${original}${marked.replace("allow-comment", "alloZw-comMment")}\n`);
	const deletes = { edits: [{ old_string: "Z", new_string: "" }, { old_string: "M", new_string: "" }] };
	const combined = claude("MultiEdit", deletes, filename, "dontAsk");
	expect(combined.stderr.includes(`Approve the new gate:allow-comment at ${filename}:3`) &&
		matchingBlock(combined, await omp("edit", { ...deletes, path: filename }, headless)),
		"deletions composing the same marker did not require approval");
} finally {
	writeFileSync(path, original);
}

function gitMove(from: string, to: string) {
	const result = Bun.spawnSync(["git", "mv", "--", from, to], { cwd: repo, stdin: "ignore", stdout: "pipe", stderr: "pipe" });
	assert(result.exitCode === 0, decoder.decode(result.stderr));
}
for (const [from, scanned] of [["rename-scanned.yml", true], ["unscanned/rename-hidden.yml", false]] as const) {
	const to = "moved.yml";
	const expectedFinding = `${to}:4: authored-comment: ${authored}`;
	const edit = await omp("edit", { path: from, edits: [{ op: "update", rename: to, diff: "@@\n alpha\n beta\n+gamma\n" }] });
	const command = `mv ${from} ${to}`;
	assertClaudeAllowed("Claude can request a rename through Bash", hook("protect-command", { hook_event_name: "PreToolUse", tool_input: { command } }));
	gitMove(from, to);
	const contents = readFileSync(join(repo, to), "utf8");
	writeFileSync(join(repo, to), contents.replace("beta\n", "beta\ngamma\n"));
	try {
		const result = hook("changed-files-scan", { hook_event_name: "PostToolUse", tool_name: "Bash", tool_input: { command } });
		expect(scanned ? edit.blocks.length === 0 && result.exitCode === 0
			: String(edit.blocks[0]).includes(expectedFinding) && result.exitCode === 2 && result.stderr.includes(expectedFinding),
			`rename from ${from} did not use the source's governance: ${JSON.stringify(edit)} / ${hookOutput(result)}`);
	} finally {
		writeFileSync(join(repo, to), contents);
		gitMove(to, from);
	}
}

writeFileSync(version, "0.4.7\n");
const downgradedWrite = claude("Write", write);
expect(downgradedWrite.stderr.trim() === refusal && matchingBlock(downgradedWrite, await omp("write", { ...write, path: filename })),
	"a working-copy downgrade disabled the committed 1.x write refusal");
writeFileSync(version, "1.0.0\n");
const ordered = { content: `${"entry: value\n".repeat(7)}${authored}\nfinal: value\n${authored}\n` };
const orderedResult = claude("Write", ordered, "ordered.yml");
expect(orderedResult.stderr.includes("ordered.yml:8:") && orderedResult.stderr.indexOf("ordered.yml:10:") > orderedResult.stderr.indexOf("ordered.yml:8:") &&
	matchingBlock(orderedResult, await omp("write", { ...ordered, path: "ordered.yml" })), "comment refusals did not sort numerically in both harnesses");

function finishLegacyEdit(label: string) {
	const file = join(legacy, filename);
	appendFileSync(file, `${authored}\n`);
	assert(readFileSync(file, "utf8") === write.content, `${label}: expected the exact edited file on 0.4.7`);
	writeFileSync(file, original);
}

for (const [tool, input] of claudeEdits) {
	const label = `Claude ${tool} on 0.4.7`;
	assertClaudeAllowed(label, claude(tool, input, filename, "default", legacy));
	finishLegacyEdit(label);
}
for (const [tool, input] of ompEdits) {
	const label = `omp ${tool} on 0.4.7 with ${JSON.stringify(input)}`;
	assertOmpAllowed(label, await omp(tool, input, probe.context(legacy)));
	finishLegacyEdit(label);
}

if (Bun.which("jj", { PATH: process.env.PATH ?? "", cwd: repo })) {
	writeFileSync(version, "1.0.0\n");
	const jj = (...args: string[]) => {
		const result = Bun.spawnSync(["jj", ...args], { cwd: repo, stdin: "ignore", stdout: "pipe", stderr: "pipe" });
		assert(result.exitCode === 0, `jj ${args.join(" ")}: ${decoder.decode(result.stderr)}`);
	};
	jj("git", "init", "--colocate");
	const submodule = "vendor/dep/inside.yml";
	const claudeSubmodule = claude("Write", write, submodule);
	const ompSubmodule = await omp("write", { ...write, path: submodule });
	expect(claudeSubmodule.exitCode === 0 && claudeSubmodule.stderr === "" &&
		ompSubmodule.blocks.length === 0 && ompSubmodule.asks.length === 0, "a jj-colocated submodule was scanned as a parent repository file");
	await expectNestedWriteParity("jj");
	jj("bookmark", "create", "shared-base", "-r", "@-");
	writeFileSync(join(repo, "first-parent"), "first parent\n");
	jj("bookmark", "create", "strict-parent", "-r", "@");
	jj("new", "shared-base");
	const lessStrict = goodConfig.replace('"directives"', '"intent"');
	writeFileSync(configPath, lessStrict);
	jj("bookmark", "create", "other-parent", "-r", "@");
	jj("new", "strict-parent", "other-parent");
	const blocked = claude("Write", write);
	assert(blocked.stderr.trim() === refusal &&
		matchingBlock(blocked, await omp("write", { ...write, path: filename })),
		"Claude and omp did not both use the first jj parent for comment policy");
	assertClaudeAllowed("Claude jj write to ignored scratch", claude("Write", write, "scratch/new.yml"));
	assertOmpAllowed("omp jj write to ignored scratch", await omp("write", { ...write, path: "scratch/new.yml" }));
	assert(matchingBlock(claude("Write", write, "scratch/retained.yml"), await omp("write", { ...write, path: "scratch/retained.yml" })),
		"tracked jj files did not stay governed after matching an ignore");

	for (const message of ["fix: counter order", "fix: remove oaicite"]) {
		const input = { command: `jj describe -m '${message}'` };
		const guard = hook("protect-command", { hook_event_name: "PreToolUse", tool_input: input });
		assert(matchingBlock(guard, await omp("bash", input)), `${message}: Claude and omp Bash verdicts differed`);
		assert(guard.stderr.includes(message.includes("oaicite") ? "Rewrite the commit message" : "checkpoint"),
			`${message}: wrong guard refused the command: ${hookOutput(guard)}`);
	}

	writeFileSync(configPath, invalidConfig);
	jj("new");
	writeFileSync(configPath, goodConfig);
	const safeWrite = { content: "alpha\nnew\n" };
	const warning = claude("Write", safeWrite);
	const expectedContext = warning.stdout ? JSON.parse(warning.stdout).hookSpecificOutput?.additionalContext : undefined;
	const observed = await omp("write", { ...safeWrite, path: filename });
	assert(warning.exitCode === 0 && expectedContext?.includes("committed substrate.json is invalid") &&
		observed.blocks.length === 0 && observed.asks.length === 0 &&
		observed.warnings.length === 1 && observed.warnings[0] === expectedContext,
		`Claude and omp differed on pre-tool warning context: ${hookOutput(warning)} / ${JSON.stringify(observed)}`);
}
assert(failures.length === 0, failures.join("\n"));
