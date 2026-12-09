import { appendFileSync, readFileSync } from "node:fs";
import { bootProbe } from "./pi-probe";

const [extension, repo, level] = process.argv.slice(2);
const probe = await bootProbe(extension);
const ctx = probe.context(repo, { hasUI: true, approve: true }, `omp-${level}`);
const headless = probe.context(repo, undefined, `omp-${level}`);
const active = level === "1";
const governed = [".github/workflows/ci.yml", ".github/workflows/plain.yml", ".forgejo/workflows/ci.yml", "pytest.ini", "nested/conftest.py", "jest.config.ts", "vitest.config.ts"];
const allowed = ["package.json", "pyproject.toml", "bunfig.toml", ".github/ISSUE_TEMPLATE/ordinary.yml"];

function assert(ok: boolean, message: string) {
	if (!ok) throw new Error(message);
}

await probe.callAll("session_start", {}, ctx);
for (const path of [...governed, ...allowed]) {
	const question = active && governed.includes(path);
	const write = probe.writeEvent(`write-${path}`, path);
	const attempts = [write, { ...write, toolName: "edit", toolCallId: `edit-${path}` }, {
		toolName: "bash", toolCallId: `shell-${path}`, input: { command: `echo value >> ${path}` },
	}];
	for (const event of attempts) {
		const count = probe.prompts.length;
		const accepted = await probe.callAll("tool_call", event, ctx);
		assert(accepted.length === 0, `interactive ${event.toolName} denied ${path}`);
		assert(probe.prompts.length - count === +question, `unexpected approval prompt count for ${event.toolName} ${path}`);
		if (question) assert(probe.prompts.at(-1)?.message.includes(path) === true, `approval path missing: ${path}`);
		const decision = await probe.callAll("tool_call", event, headless);
		assert(decision.some((d) => !!d && typeof d === "object" && "block" in d && d.block === true) === question, `headless ${event.toolName} decision for ${path}`);
	}
}

const workflow = governed[0];
const file = `${repo}/${workflow}`;
const before = readFileSync(file, "utf8");
const edit = `\nname: omp${level}\n`;
const approved = await probe.runTool(probe.writeEvent("approved", workflow), ctx, () => appendFileSync(file, edit));
assert(!JSON.stringify(approved).includes("needs the user's approval"), "approved omp write was flagged");
const opaque = {
	toolName: "bash", toolCallId: "opaque", input: { command: "echo unrelated > ordinary.yml" },
	content: [{ type: "text", text: "done" }], isError: false,
};
const unexpected = await probe.runTool(opaque, ctx, () => appendFileSync(file, "\n"));
assert(JSON.stringify(unexpected).includes("needs the user's approval") === active, "unexpected omp governed-scan decision");
assert(readFileSync(file, "utf8") === `${before}${edit}\n`, "omp probe did not edit the fixture");
if (active) {
	await probe.callAll("session_stop", { stop_hook_active: true }, ctx);
	assert(probe.notifications.some(({ message }) => message.includes("hand to user") && message.includes(workflow)), "missing omp checkpoint handoff");
}
