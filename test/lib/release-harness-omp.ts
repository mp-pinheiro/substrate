import { readFileSync } from "node:fs";
import { bootProbe } from "./pi-probe";

const probe = await bootProbe(`${process.env.HOME}/.omp/agent/extensions/substrate-quality.ts`);
const ctx = probe.context(process.cwd(), { hasUI: true, approve: false }, "ab-hooks-session");
const { tool_input: input = {} } = JSON.parse(readFileSync(0, "utf8"));
const hook = process.argv[2];
let result: unknown;
switch (hook) {
	case "protect-paths":
		result = await probe.callAll("tool_call", probe.writeEvent("compat", input.file_path), ctx);
		break;
	case "protect-command":
		result = await probe.callAll("tool_call", { toolName: "bash", toolCallId: "compat", input }, ctx);
		break;
	case "changed-files-scan":
		result = await probe.resultAll(probe.writeEvent("compat", "owned.sh"), ctx);
		break;
	default:
		throw new Error(`no omp event for ${hook}`);
}
console.log(JSON.stringify({ result, prompts: probe.prompts }));
