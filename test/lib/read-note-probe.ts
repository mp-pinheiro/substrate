import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { basename, dirname, join } from "node:path";
import { pathToFileURL } from "node:url";
import { bootProbe } from "./pi-probe";

const [extension, live, legacy, mapRepo, unscannedRepo, disabledRepo] = process.argv.slice(2);
const probe = await bootProbe(extension);
const original = { type: "text", text: readFileSync(join(live, "src", "debt.sh"), "utf8") };
const input = { path: "debt.sh:1-3" };
const approval = { hasUI: false, approve: false };
const liveContext = probe.context(join(live, "src"), approval, "read-note");
const legacyContext = probe.context(join(legacy, "src"), approval, "read-note");
const readEvent = { toolName: "read", input, content: [original], isError: false };

function assert(ok: unknown, message: string): asserts ok {
	if (!ok) throw new Error(message);
}

const failed = await probe.runTool({ ...readEvent, isError: true, toolCallId: "failed" }, liveContext);
assert(failed === null, "a failed read received a note");
const first = await probe.runTool({ ...readEvent, toolCallId: "first" }, liveContext) as { content?: Array<{ type: string; text: string }> } | null;
assert(first?.content?.[0].text === original.text, "first read lost its original text");
assert(first.content[1]?.type === "text", "first read did not append a text note");
const second = await probe.runTool({
	...readEvent,
	input: { path: "debt.sh" },
	details: { resolvedPath: join(live, "src", "debt.sh") },
	toolCallId: "second",
}, liveContext);
const legacyRead = await probe.runTool({ ...readEvent, toolCallId: "legacy" }, legacyContext);
assert(second === null && legacyRead === null, "a repeated or legacy read received a note");
const childContext = probe.context(join(live, "src"), approval, "read-note-child");
const child = await probe.runTool({ ...readEvent, toolCallId: "child-first" }, childContext) as typeof first;
const childRepeat = await probe.runTool({ ...readEvent, toolCallId: "child-repeat" }, childContext);
assert(childRepeat === null, "a subagent's second read received a note");
const clean = await probe.runTool({
	...readEvent,
	input: { path: "clean.sh" },
	content: [{ type: "text", text: readFileSync(join(live, "src", "clean.sh"), "utf8") }],
	toolCallId: "clean",
}, probe.context(join(live, "src"), approval, "read-note-clean"));
assert(clean === null, "a clean tracked read received a note");
for (const root of [live, legacy]) {
	assert(!existsSync(join(root, ".git", "substrate", "agent-sessions")), "a read created an ownership ledger");
}

async function sessionPrompt(context: typeof liveContext, systemPrompt = ["Probe instruction."]): Promise<string[]> {
	for (const handler of probe.handlers.before_agent_start ?? []) {
		const result = await handler({ systemPrompt }, context) as { systemPrompt?: string[] } | undefined;
		systemPrompt = result?.systemPrompt ?? systemPrompt;
	}
	return systemPrompt;
}

function claudeSessionPrompt(root = live): string {
	const result = Bun.spawnSync(["substrate-engine", "hook", "agent-lifecycle", "start"], {
		cwd: root, stdout: "pipe", stderr: "pipe", stdin: new TextEncoder().encode('{"session_id":"parity-claude-start"}'),
	});
	assert(result.exitCode === 0, `Claude SessionStart failed: ${new TextDecoder().decode(result.stderr)}`);
	return JSON.parse(new TextDecoder().decode(result.stdout)).hookSpecificOutput.additionalContext;
}

const directives = "This repository allows no authored comments except machine directives, and the hooks refuse any other new comment.";
const intent = "Under this repository's comment policy, a comment states a reason, invariant, unit or external constraint the code cannot show; the hooks refuse new comments that narrate, restate or annotate the edit.";
const initialPrompt = await sessionPrompt(liveContext);
assert(initialPrompt[0] === "Probe instruction." && initialPrompt.at(-1) === directives, "directives policy did not append to the prompt");
assert(claudeSessionPrompt().endsWith(initialPrompt.at(-1)!), "Claude and omp described different directives policies");
const legacyPrompt = await sessionPrompt(legacyContext);
assert(!legacyPrompt.includes(intent) && !legacyPrompt.includes(directives), "legacy prompt received a policy sentence");

const showRuntime = probe.commands.substrate as { handler(args: string, ctx: typeof liveContext): Promise<void> };
await showRuntime.handler("", liveContext);

const configPath = join(live, "substrate.json");
const savedConfig = readFileSync(configPath, "utf8");
const versionPath = join(live, ".substrate", "VERSION");
function claudeReadNote(session: string, root = live, filePath = join(root, "src", "debt.sh"), cwd = root): string {
	const result = Bun.spawnSync(["substrate-engine", "hook", "read-note"], {
		cwd, stdout: "pipe", stderr: "pipe",
		stdin: new TextEncoder().encode(JSON.stringify({
			cwd, session_id: session, tool_name: "Read", hook_event_name: "PostToolUse",
			tool_input: { file_path: filePath },
		})),
	});
	const stdout = new TextDecoder().decode(result.stdout);
	return stdout ? JSON.parse(stdout).hookSpecificOutput.additionalContext : "";
}

const absoluteDebt = join(live, "src", "debt.sh");
const outside = dirname(live);
const aliases = [`~/../${basename(live)}/src/debt.sh`, `@${absoluteDebt}`, pathToFileURL(absoluteDebt).href, `:${absoluteDebt}`];
for (const [index, alias] of aliases.entries()) {
	const claude = claudeReadNote(`aliased-read-claude-${index}`, live, alias, outside);
	const context = probe.context(outside, approval, `aliased-read-omp-${index}`);
	const omp = await probe.runTool({ ...readEvent, toolCallId: alias, input: { path: alias } }, context) as typeof first;
	assert(claude.includes("2 grandfathered comment(s)") && omp?.content?.[0].text === original.text &&
		omp?.content?.[1]?.text === `\n[substrate comment debt]\n${claude}`, `read note differs for ${alias}: ${claude} / ${JSON.stringify(omp)}`);
}
const metaRead = await probe.runTool({
	...readEvent,
	toolCallId: "source-metadata",
	input: { path: "src/debt.sh" },
	details: { meta: { source: { type: "path", value: absoluteDebt } } },
}, probe.context(outside, approval, "source-metadata-omp")) as typeof first;
assert(metaRead?.content?.[1]?.text === `\n[substrate comment debt]\n${claudeReadNote("source-metadata-claude")}`,
	"omp did not use the filesystem path reported by the read result");

try {
	const config = JSON.parse(savedConfig);
	delete config.comment;
	writeFileSync(configPath, JSON.stringify(config));
	const upgradedPrompt = await sessionPrompt(liveContext, initialPrompt);
	assert(upgradedPrompt.at(-1) === directives && !upgradedPrompt.includes(intent), "an uncommitted policy switch overrode committed directives in omp");
	assert(claudeSessionPrompt().endsWith(upgradedPrompt.at(-1)!), "Claude and omp described different committed policies");
	writeFileSync(versionPath, "0.4.7\n");
	try {
		const downgradedCtx = probe.context(join(live, "src"), approval, "read-note-downgrade");
		const result = await probe.runTool({ ...readEvent, toolCallId: "downgraded" }, downgradedCtx) as typeof first;
		const claude = claudeReadNote("read-note-claude-downgrade");
		assert(claude.includes("allows no authored comments") &&
			result?.content?.[1]?.text === `\n[substrate comment debt]\n${claude}`,
			"a working-copy downgrade or policy switch changed the read note across harnesses");
		assert((await sessionPrompt(liveContext)).at(-1) === directives && claudeSessionPrompt().endsWith(directives),
			"a working-copy downgrade hid the session policy");
	} finally {
		writeFileSync(versionPath, "1.0.0\n");
	}
	for (const comment of [{ Policy: "directives" }, { policy: "directives", POLICY: "intent" }]) {
		writeFileSync(configPath, JSON.stringify({ ...config, comment }));
		const invalidPrompt = await sessionPrompt(liveContext, upgradedPrompt);
		assert(!invalidPrompt.includes(directives) && !invalidPrompt.includes(intent),
			`omp described a policy the engine rejects: ${JSON.stringify(comment)}`);
		const claude = claudeSessionPrompt();
		assert(!claude.includes(directives) && !claude.includes(intent), "Claude described an invalid policy");
	}
} finally {
	writeFileSync(configPath, savedConfig);
}

const repairContext = probe.context(join(mapRepo, "src"), approval, "repair-map");
const repairPrompt = await sessionPrompt(repairContext);
assert(repairPrompt.at(-1) === intent && claudeSessionPrompt(mapRepo).endsWith(intent),
	"an invalid committed language map kept the old session policy in Claude or omp");
const repairNote = claudeReadNote("repair-map-claude", mapRepo);
const repairRead = await probe.runTool({ ...readEvent, toolCallId: "repair-map-read" }, repairContext) as typeof first;
assert(repairNote.includes("grandfathered comment finding(s)") &&
	repairRead?.content?.[1]?.text === `\n[substrate comment debt]\n${repairNote}`,
	"the read note did not describe the candidate policy when the committed language map was invalid");

for (const [name, repo] of [["unscanned", unscannedRepo], ["disabled", disabledRepo]]) {
	const ceiling = JSON.parse(readFileSync(join(repo, "substrate-baseline.json"), "utf8")).metrics["comments:src/debt.sh"];
	assert(ceiling === 2, `${name} fixture lost its recorded ceiling`);
	const claude = claudeReadNote(`exempt-${name}-claude`, repo);
	const ctx = probe.context(join(repo, "src"), approval, `exempt-${name}-omp`);
	const omp = await probe.runTool({ ...readEvent, toolCallId: name }, ctx);
	assert(claude === "" && omp === null, `${name}: read reported debt on an exempted file: ${claude} / ${JSON.stringify(omp)}`);
	writeFileSync(configPath, readFileSync(join(repo, "substrate.json")));
	try {
		const stillScanned = claudeReadNote(`uncommitted-${name}-claude`);
		const liveCtx = probe.context(join(live, "src"), approval, `uncommitted-${name}-omp`);
		const observed = await probe.runTool({ ...readEvent, toolCallId: name }, liveCtx) as typeof first;
		assert(stillScanned.includes("2 grandfathered comment(s)") &&
			observed?.content?.[1]?.text === `\n[substrate comment debt]\n${stillScanned}`,
			`${name}: a working-only exemption changed the read note`);
	} finally {
		writeFileSync(configPath, savedConfig);
	}
}

const legacyVersion = join(legacy, ".substrate", "VERSION");
const savedLegacyVersion = readFileSync(legacyVersion, "utf8");
const { spawnSync, spawn } = Bun;
function git(...args: string[]): string {
	const result = spawnSync(["git", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.net", ...args],
		{ cwd: legacy, stdin: "ignore", stdout: "pipe", stderr: "pipe" });
	assert(result.exitCode === 0, `Git fixture: ${new TextDecoder().decode(result.stderr)}`);
	return new TextDecoder().decode(result.stdout).trim();
}
const oldTip = git("rev-parse", "HEAD");
writeFileSync(legacyVersion, "1.0.0\n");
git("add", ".substrate/VERSION");
const modernTip = git("commit-tree", git("write-tree"), "-p", oldTip, "-m", "chore: fixture kit upgrade");
writeFileSync(legacyVersion, "0.4.6\n");
let vcsProbes = 0;
let blockingVcs = 0;
function vcs(command: unknown) {
	return Array.isArray(command) && (basename(command[0]) === "git" || basename(command[0]) === "jj");
}
Bun.spawn = ((...args: unknown[]) => {
	if (vcs(args[0])) vcsProbes++;
	return Reflect.apply(spawn, Bun, args);
}) as typeof Bun.spawn;
Bun.spawnSync = ((...args: unknown[]) => {
	if (vcs(args[0])) blockingVcs++;
	return Reflect.apply(spawnSync, Bun, args);
}) as typeof Bun.spawnSync;
async function cacheProbe(label: string, modern: boolean) {
	const context = probe.context(join(legacy, "src"), approval, `cache-omp-${label}`);
	const expected = claudeReadNote(`cache-claude-${label}`, legacy);
	const actual = await probe.runTool({ ...readEvent, toolCallId: label }, context) as typeof first;
	assert(modern ? expected.includes("2 grandfathered") && actual?.content?.[1]?.text === `\n[substrate comment debt]\n${expected}`
		: expected === "" && actual === null, `the kit cache changed the read decision or text for ${label}`);
}
try {
	await cacheProbe("legacy-cold", false);
	await cacheProbe("legacy-warm", false);
	const write = await probe.callAll("tool_call", {
		toolName: "write", toolCallId: "legacy-warm-write", input: { path: "src/clean.sh", content: "#" + " Retry once.\n" },
	}, probe.context(legacy));
	assert(!write.length && vcsProbes === 1 && blockingVcs === 0, `legacy read/write probes: ${vcsProbes} async, ${blockingVcs} synchronous`);
	git("update-ref", "HEAD", modernTip, oldTip);
	await cacheProbe("new-committed-major", true);
	assert((vcsProbes as number) === 2 && blockingVcs === 0, "changing HEAD did not invalidate the kit cache");
	git("update-ref", "HEAD", oldTip, modernTip);
	await cacheProbe("restored-committed-major", false);
	writeFileSync(legacyVersion, "1.0.0\n");
	await cacheProbe("new-working-major", true);
} finally {
	Bun.spawn = spawn;
	Bun.spawnSync = spawnSync;
	git("update-ref", "HEAD", oldTip);
	writeFileSync(legacyVersion, savedLegacyVersion);
	git("add", ".substrate/VERSION");
}

console.log(JSON.stringify({ first: first.content[1].text, child: child?.content?.[1]?.text, second, legacy: legacyRead }));
