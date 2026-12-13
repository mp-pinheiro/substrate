import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { bootProbe } from "./pi-probe";

const [extension, live, legacy] = process.argv.slice(2);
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

const directives = "This repository allows no authored comments except machine directives, and the hooks refuse any other new comment.";
const intent = "Under this repository's comment policy, a comment states a reason, invariant, unit or external constraint the code cannot show; the hooks refuse new comments that narrate, restate or annotate the edit.";
const initialPrompt = await sessionPrompt(liveContext);
assert(initialPrompt[0] === "Probe instruction." && initialPrompt.at(-1) === directives, "directives policy did not append to the prompt");
const legacyPrompt = await sessionPrompt(legacyContext);
assert(!legacyPrompt.includes(intent) && !legacyPrompt.includes(directives), "legacy prompt received a policy sentence");

const configPath = join(live, "substrate.json");
const savedConfig = readFileSync(configPath, "utf8");
try {
	const config = JSON.parse(savedConfig);
	delete config.comment;
	writeFileSync(configPath, JSON.stringify(config));
	const upgradedPrompt = await sessionPrompt(liveContext, initialPrompt);
	assert(upgradedPrompt.at(-1) === intent && !upgradedPrompt.includes(directives), "an unset policy did not replace directives with intent");
} finally {
	writeFileSync(configPath, savedConfig);
}

console.log(JSON.stringify({ first: first.content[1].text, second, legacy: legacyRead }));
