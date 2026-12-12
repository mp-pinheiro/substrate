import { readFileSync, writeFileSync } from "node:fs";
import { basename } from "node:path";
import { bootProbe } from "./pi-probe";

type Case = { command: string; one: number; zero: number };
const [kit, casesPath, one, zero] = process.argv.slice(2);
const trace = process.env.COMMIT_FORMS_TRACE!;
const cases: Case[] = readFileSync(casesPath, "utf8").trimEnd().split("\n").map((line) => JSON.parse(line));
const probe = await bootProbe(`${kit}/core/omp/substrate-quality.ts`);
for (const [lane, root] of [["one", one], ["zero", zero]] as const) {
	const ctx = probe.context(root);
	for (const [i, test] of cases.entries()) {
		const command = test.command.replaceAll("@checkout@", basename(root));
		writeFileSync(trace, "");
		const results = await probe.callAll("tool_call", {
			toolName: "bash",
			toolCallId: `${lane}-${i}`,
			input: { command },
		}, ctx);
		const blocked = results.some((result) => result !== null && typeof result === "object" && "block" in result && result.block === true);
		if (blocked !== (test[lane] === 2)) throw new Error(`${lane}: wrong omp verdict for ${command}: ${JSON.stringify(results)}`);
		if (lane === "one" && blocked && readFileSync(trace, "utf8") !== "") {
			throw new Error(`omp launched protect-command before blocking ${command}`);
		}
	}
}
