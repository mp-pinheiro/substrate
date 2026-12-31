import { mkdirSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { bootProbe } from "./pi-probe";

const [kit, repo] = process.argv.slice(2);
const probe = await bootProbe(join(kit, "core/omp/substrate-quality.ts"));
const ctx = probe.context(repo, { hasUI: true, approve: true }, "outside-write");
const note = join(dirname(repo), "note.yml");
const inside = join(repo, "project.yml");
const arrival = join(repo, "arrival.yml");
const guarded = join(repo, "protected.yml");
const script = (file: string) => `@@${":open"} ${file}\n@@${":find"}\nalpha\n@@${":rep"}\ngamma\n`;
const tagged = (header: string, body: string) => ({ input: `[${header}]\n${body}\n` });
const put = "PUT 1.=1:\n+gamma";
const refused = "change it with the write tool";
const listed = "protected_paths";
writeFileSync(note, "alpha\r\nbeta\r\n");

const cases: [tool: string, input: object, reason: string][] = [
	["write", { path: note, content: `alpha\n${"#"} The API retries after a deploy.\n` }, ""],
	["write", { path: "../note.yml", content: "alpha\n" }, ""],
	["write", { path: `${note}:member`, content: "alpha\n" }, "contains a colon (:)"],
	["edit", { path: note, old_string: "alpha", new_string: "beta" }, ""],
	["edit", { input: script(note) }, ""],
	["edit", { input: script(note) + script(guarded) }, listed],
	["edit", { input: script(`${join(dirname(repo), "CLAUDE.md")}\u0085`) }, "U+0085"],
	["edit", { path: note, edits: [{ op: "update", rename: arrival, diff: "@@\n-alpha\n+gamma" }] }, refused],
	["edit", { path: inside, edits: [{ op: "update", rename: `${note}.moved` }] }, refused],
	["edit", { input: `*** Begin Patch\n*** Update File: ${note}\n*** Move to: ${arrival}\n@@\n-alpha\n+gamma\n*** End Patch` }, refused],
	["edit", tagged(`${note}#0000`, `MV\u00a0${arrival}`), refused],
	["edit", tagged(`${note}#0000`, "CUT 1.=1 @text"), refused],
	["edit", { input: script(`\u0085${guarded}`) }, listed],
	["edit", { input: script(`\u0085/../..${guarded}`) }, listed],
	["edit", tagged(`${inside}#0000`, `MV\u00a0${guarded}`), listed],
	["edit", tagged(`${inside}#0000`, `MV:${guarded}`), listed],
	["edit", tagged(`${inside}#0000`, `MV [[${guarded}]]`), ""],
	["edit", tagged(`${guarded}\u0085 #0000 `, put), listed],
	["edit", tagged(`"${guarded}"#0000`, put), listed],
	["edit", tagged(`Update File: ${guarded}#0000`, put), listed],
];
for (const [toolName, input, reason] of cases) {
	const asked = probe.prompts.length;
	const results = await probe.callAll("tool_call", { toolName, toolCallId: JSON.stringify(input), input }, ctx);
	const reasons = results.map((result) => String((result as { reason?: unknown } | undefined)?.reason ?? ""));
	if (probe.prompts.length !== asked || (reason ? !reasons[0]?.includes(reason) : reasons.length)) {
		throw new Error(`omp ${toolName} ${JSON.stringify(input)}: expected ${reason || "a silent allow"}, got ${JSON.stringify(reasons)}`);
	}
}

const deep = join(repo, "deep");
const nested = join(repo, "nested");
mkdirSync(deep);
mkdirSync(join(nested, ".substrate"), { recursive: true });
writeFileSync(join(nested, ".substrate/VERSION"), "0.4.7\n");
for (const [file_path, cwd, exitCode, reason] of [[note, repo, 0, ""], [note, deep, 0, ""], [join(nested, "a.yml"), deep, 2, ""], [`${note}\u00a0copy`, repo, 2, "U+00A0"]] as const) {
	const claude = Bun.spawnSync([process.env.SUBSTRATE_ENGINE_BIN!, "hook", "protect-paths"], {
		cwd, stdout: "pipe", stderr: "pipe",
		stdin: new TextEncoder().encode(JSON.stringify({ hook_event_name: "PreToolUse", tool_name: "Write", cwd, tool_input: { file_path, content: "alpha\n" } })),
	});
	if (claude.exitCode !== exitCode || !String(claude.stderr).includes(reason)) {
		throw new Error(`Claude Write to ${file_path} from ${cwd}: expected exit ${exitCode} and ${reason}, got ${claude.exitCode} ${claude.stderr}`);
	}
}
rmSync(deep, { recursive: true, force: true });
rmSync(nested, { recursive: true, force: true });
