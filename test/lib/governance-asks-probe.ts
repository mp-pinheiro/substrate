import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { bootProbe } from "./pi-probe";

const [kit, repo] = process.argv.slice(2);
const probe = await bootProbe(join(kit, "core/omp/substrate-quality.ts"));
const ctx = probe.context(repo, { hasUI: true, approve: false }, "governance-asks");
const file = "AGENTS.md";
const abs = join(repo, file);
const nested = "notes/AGENTS.md";
const config = "substrate.json";
const json = "{\n}\n";
const original = "<!-- Previously reviewed -->\nBefore\u200b\nEnd\n";
writeFileSync(abs, original);
mkdirSync(join(repo, "notes"));
writeFileSync(join(repo, nested), original);
writeFileSync(join(repo, config), json);
writeFileSync(join(repo, "README.md"), "Project overview\n");
const nestedCtx = probe.context(join(repo, "notes"), { hasUI: true, approve: false }, "governance-asks");

function assert(ok: unknown, message: string): asserts ok {
	if (!ok) throw new Error(message);
}

function claude(tool: string, input: object, target = file): string {
	const result = Bun.spawnSync([process.env.SUBSTRATE_ENGINE_BIN!, "hook", "protect-paths"], {
		cwd: repo,
		stdout: "pipe", stderr: "pipe",
		stdin: new TextEncoder().encode(JSON.stringify({
			hook_event_name: "PreToolUse", tool_name: tool, cwd: repo, tool_input: { ...input, file_path: join(repo, target) },
		})),
	});
	assert(result.exitCode === 0, `Claude did not get an ask: ${result.stderr.toString()}`);
	const { hookSpecificOutput: output } = JSON.parse(result.stdout.toString());
	assert(output.permissionDecision === "ask", `Claude got ${output.permissionDecision}, not ask`);
	return output.permissionDecisionReason;
}

let toolCalls = 0;

async function ompCall(toolName: string, input: object, context = ctx) {
	const count = probe.prompts.length;
	const result = await probe.callAll("tool_call", { toolName, toolCallId: `governance-${toolCalls++}`, input }, context);
	const reasons = probe.prompts.slice(count).map(({ message }) => message);
	const blocks = result.filter((item) => !!item && typeof item === "object" && "block" in item && item.block === true);
	return { reasons, blocks };
}

async function omp(toolName: string, input: object): Promise<string> {
	const { reasons, blocks } = await ompCall(toolName, { ...input, path: file });
	assert(reasons.length === 1, `expected one omp ask: ${JSON.stringify({ reasons, blocks })}`);
	assert(blocks.length > 0, "omp accepted a declined edit");
	return reasons[0];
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
const nestedComment = "<!-- Notes for the secondary guide -->";
const multi = {
	input: `*** Begin Patch\n[../${file}#A1B2]\nPUT >$:\n+${comment}\n[./${file}#A1B2]\nPUT >$:\n+${nestedComment}\n*** End Patch\n`,
	paths: [`../${file}`, `./${file}`],
};
const setting = '  "review": "<!-- Confirm the setting\u200b -->"';
const apply = {
	input: `*** Begin Patch\n*** Update File: README.md\n@@\n Project overview\n+Another paragraph\n*** Update File: ${config}\n@@\n {\n+${setting}\n }\n*** End Patch\n`,
};
const moveBlocked = {
	input: "*** Begin Patch\n*** Update File: README.md\n*** Move to: substrate-baseline.json\n@@\n Project overview\n+Another paragraph\n*** End Patch\n",
};

for (const version of ["0.4.7", "1.0.0"]) {
	writeFileSync(join(repo, ".substrate", "VERSION"), `${version}\n`);
	const base = claude("Edit", rtl);
	assert(base.includes("holds agent instructions") && !base.includes("Added hidden content"), `ordinary RTL asked about hidden content: ${base}`);
	assert(await omp("edit", rtl) === base, "omp changed the ordinary approval prompt");
	assert(claude("Write", retain) === base && await omp("write", retain) === base, "existing content was reported");
	const reason = claude("Edit", replace);
	for (const observed of [
		claude("Write", write), await omp("write", write), await omp("edit", replace),
		await omp("edit", append),
		await omp("edit", { ...append, input: append.input.replace("]\n", "]  \n") }),
		await omp("edit", replaceRange), await omp("edit", diff),
	]) {
		assert(observed === reason, `payload forms disagreed: ${JSON.stringify({ observed, reason })}`);
	}
	const many = await ompCall("edit", multi, nestedCtx);
	const applied = await ompCall("edit", apply);
	const blocked = await ompCall("edit", moveBlocked);
	if (version === "0.4.7") {
		assert(reason === base, "new harness changed the 0.x ask reason");
		for (const actual of [many, applied, blocked]) {
			assert(actual.reasons.length === 0 && actual.blocks.length === 0, "omp changed 0.x multi-file policy");
		}
	} else {
		for (const s of ["Added hidden content", "Display note", "Non-printing code point: U+200B", "U+001B"]) {
			assert(reason.includes(s), `missing ${s} in ${reason}`);
		}
		for (const s of ["Previously reviewed", "Before", "\u200b", "\u001b"]) {
			assert(!reason.includes(s), `reason exposed unchanged content or raw control ${JSON.stringify(s)}`);
		}
		const multiedit = { edits: [replace, { old_string: comment, new_string: "Visible" }] };
		assert(claude("MultiEdit", multiedit) === base, "MultiEdit reported a comment absent from the resulting file");
		const nestedReason = claude("Edit", { old_string: "End", new_string: `End\n${nestedComment}` }, nested);
		const multiReason = many.reasons.join("\n");
		assert(many.blocks.length > 0 && multiReason.includes(reason) && multiReason.includes(nestedReason),
			`multi-file edit did not identify the right notes for both targets: ${multiReason}`);
		const configReason = claude("Write", { content: `{\n${setting}\n}\n` }, config);
		assert(configReason.includes("Non-printing code point: U+200B"), `JSON note missing from reference ask: ${configReason}`);
		assert(applied.blocks.length > 0 && applied.reasons.some((message) => message.includes(configReason)),
			`apply_patch did not ask with the expected note: ${JSON.stringify(applied)}`);
		assert(blocked.reasons.length === 0 && JSON.stringify(blocked.blocks).includes("baseline changes are checkpoint/baseline-transaction owned"),
			`apply_patch move did not block on the protected destination: ${JSON.stringify(blocked)}`);
	}
	assert(readFileSync(abs, "utf8") === original, "approval changed the target before the edit ran");
	assert(readFileSync(join(repo, nested), "utf8") === original && readFileSync(join(repo, config), "utf8") === json,
		"approval changed a multi-file target before the edit ran");
}
