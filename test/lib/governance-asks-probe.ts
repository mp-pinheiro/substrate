import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { bootProbe } from "./pi-probe";

const [kit, repo] = process.argv.slice(2);
const probe = await bootProbe(join(kit, "core/omp/substrate-quality.ts"));
const ctx = probe.context(repo, { hasUI: true, approve: false }, "governance-asks");
const file = "AGENTS.md";
const abs = join(repo, file);
const original = "<!-- Previously reviewed -->\nBefore\u200b\nEnd\n";
writeFileSync(abs, original);

function assert(ok: unknown, message: string): asserts ok {
	if (!ok) throw new Error(message);
}

function claude(tool: string, input: object): string {
	const result = Bun.spawnSync([process.env.SUBSTRATE_ENGINE_BIN!, "hook", "protect-paths"], {
		cwd: repo,
		stdout: "pipe", stderr: "pipe",
		stdin: new TextEncoder().encode(JSON.stringify({
			hook_event_name: "PreToolUse", tool_name: tool, cwd: repo, tool_input: { ...input, file_path: abs },
		})),
	});
	assert(result.exitCode === 0, `Claude did not get an ask: ${result.stderr.toString()}`);
	const { hookSpecificOutput: output } = JSON.parse(result.stdout.toString());
	assert(output.permissionDecision === "ask", `Claude got ${output.permissionDecision}, not ask`);
	return output.permissionDecisionReason;
}

async function omp(toolName: string, input: object): Promise<string> {
	const count = probe.prompts.length;
	const event = { toolName, toolCallId: `governance-${count}`, input: { ...input, path: file } };
	const result = await probe.callAll("tool_call", event, ctx);
	assert(probe.prompts.length === count + 1, `omp did not ask: ${JSON.stringify(result)}`);
	const { message } = probe.prompts[count];
	assert(result.some((item) => !!item && typeof item === "object" && "block" in item && item.block === true), "omp accepted a declined edit");
	return message;
}

const comment = "<!-- Display note\u200b\u001b -->";
const replace = { old_string: "End", new_string: `End\n${comment}` };
const write = { content: `${original}${comment}\n` };
const rtl = { old_string: "End", new_string: "مرحبا שלום" };
const retain = { content: original.replace("End", "Updated") };
const append = { input: `*** Begin Patch\n[AGENTS.md#A1B2]\nPUT >$:\n+${comment}\n*** End Patch\n`, paths: [file] };
const replaceRange = {
	input: `*** Begin Patch\n[AGENTS.md#A1B2]\nPUT 1.=2:\n+<!-- Previously reviewed -->\n+Before\u200b updated\n+${comment}\n*** End Patch\n`,
	paths: [file],
};
const diff = { edits: [{ op: "update", diff: `@@\n End\n+${comment}\n` }] };

for (const version of ["0.4.7", "1.0.0"]) {
	writeFileSync(join(repo, ".substrate", "VERSION"), `${version}\n`);
	const base = claude("Edit", rtl);
	assert(base.includes("holds agent instructions") && !base.includes("Added hidden content"), `ordinary RTL asked about hidden content: ${base}`);
	assert(await omp("edit", rtl) === base, "omp changed the ordinary approval prompt");
	assert(claude("Write", retain) === base && await omp("write", retain) === base, "existing content was reported");
	const reason = claude("Edit", replace);
	for (const observed of [
		claude("Write", write), await omp("write", write), await omp("edit", replace),
		await omp("edit", append), await omp("edit", replaceRange), await omp("edit", diff),
	]) {
		assert(observed === reason, `payload forms disagreed: ${JSON.stringify({ observed, reason })}`);
	}
	if (version === "0.4.7") {
		assert(reason === base, "new harness changed the 0.x ask reason");
	} else {
		for (const s of ["Added hidden content", "Display note", "Non-printing code point: U+200B", "U+001B"]) {
			assert(reason.includes(s), `missing ${s} in ${reason}`);
		}
		for (const s of ["Previously reviewed", "Before", "\u200b", "\u001b"]) {
			assert(!reason.includes(s), `reason exposed unchanged content or raw control ${JSON.stringify(s)}`);
		}
		const multiedit = { edits: [replace, { old_string: comment, new_string: "Visible" }] };
		assert(claude("MultiEdit", multiedit) === base, "MultiEdit reported a comment absent from the resulting file");
	}
	assert(readFileSync(abs, "utf8") === original, "approval changed the target before the edit ran");
}
