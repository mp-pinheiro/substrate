import { dirname, join } from "node:path";
import { pathToFileURL } from "node:url";
import { bootProbe } from "./pi-probe";

const [kit, modern, legacy] = process.argv.slice(2);
const probe = await bootProbe(join(kit, "core/omp/substrate-quality.ts"));
const ctx = probe.context(modern, { hasUI: true, approve: true }, "cross-kit-write");
const engine = process.env.SUBSTRATE_ENGINE_BIN!;
const launcher = join(kit, "core/substrate-launch.sh");
const aliases = [
	(relative: string) => `~/legacy/${relative}`,
	(relative: string) => `@${join(legacy, relative)}`,
	(relative: string) => pathToFileURL(join(legacy, relative)).href,
	(relative: string) => `:${join(legacy, relative)}`,
];

for (const name of ["substrate-baseline.json", ".substrate/VERSION", "CLAUDE.md"]) {
	const content = "{}\n";
	const input = { file_path: join(legacy, name), content };
	const claude = Bun.spawnSync(["/usr/bin/bash", launcher, "protect-paths"], {
		cwd: modern,
		env: { ...process.env, CLAUDE_PROJECT_DIR: modern, PATH: `${dirname(engine)}:${process.env.PATH}` },
		stdin: new TextEncoder().encode(JSON.stringify({
			hook_event_name: "PreToolUse", tool_name: "Write", cwd: modern, tool_input: input,
		})),
		stdout: "pipe", stderr: "pipe",
	});
	const ask = name === "CLAUDE.md";
	const expected = ask ? JSON.parse(claude.stdout.toString()).hookSpecificOutput?.permissionDecisionReason : claude.stderr.toString().trim();
	if (!expected || claude.exitCode !== (ask ? 0 : 2)) throw new Error(`${name}: unexpected Claude decision`);
	for (const alias of aliases) {
		const path = alias(name);
		const first = probe.prompts.length;
		const results = await probe.callAll("tool_call", { toolName: "write", toolCallId: path, input: { path, content } }, ctx);
		const question = probe.prompts.slice(first).map(({ message }) => message);
		const actual = ask ? question : results.map((result) =>
			result && typeof result === "object" && "block" in result && result.block === true && "reason" in result ?
				result.reason : undefined);
		if (actual.length !== 1 || actual[0] !== expected || (ask ? results.length : question.length)) {
			throw new Error(`${path}: expected ${JSON.stringify(expected)}, got ${JSON.stringify({ results, question })}`);
		}
	}
}
