import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { bootProbe } from "./pi-probe";

const [extension, live, legacy, mapRepo] = process.argv.slice(2);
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
function claudeReadNote(session: string, root = live): string {
	const result = Bun.spawnSync(["substrate-engine", "hook", "read-note"], {
		cwd: root, stdout: "pipe", stderr: "pipe",
		stdin: new TextEncoder().encode(JSON.stringify({
			cwd: root, session_id: session, tool_name: "Read", hook_event_name: "PostToolUse",
			tool_input: { file_path: join(root, "src", "debt.sh") },
		})),
	});
	const stdout = new TextDecoder().decode(result.stdout);
	return stdout ? JSON.parse(stdout).hookSpecificOutput.additionalContext : "";
}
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

console.log(JSON.stringify({ first: first.content[1].text, child: child?.content?.[1]?.text, second, legacy: legacyRead }));
