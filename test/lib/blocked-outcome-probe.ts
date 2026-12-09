import { appendFileSync, existsSync, readFileSync, writeFileSync } from "node:fs";
import { bootProbe } from "./pi-probe";

const [extension, repo, level] = process.argv.slice(2);
const probe = await bootProbe(extension);
const ctx = probe.context(repo, { hasUI: true, approve: false }, `omp-blocked-${level}`);
const other = probe.context(repo, undefined, "other-session");
const check = "70-inconsistent.sh";
const decision = "Should the test expect the old value or the requested value?";
const work = `${repo}/work.txt`;
const acceptance = `${repo}/.pi/plans/value.md`;
const baseline = `${repo}/substrate-baseline.json`;

function assert(ok: boolean, message: string): asserts ok {
	if (!ok) throw new Error(message);
}

const blocked = probe.tools.substrate_blocked;
assert(Boolean(blocked) === (level === "1"), `wrong blocked-tool visibility for kit level ${level}`);
await probe.callAll("session_start", {}, ctx);
const expectedAcceptance = readFileSync(acceptance, "utf8");
const expectedBaseline = readFileSync(baseline, "utf8");
await probe.runTool(probe.writeEvent("owned-write", "work.txt"), ctx, () => appendFileSync(work, "requested value\n"));

const stop = () => probe.callAll("session_stop", { stop_hook_active: false }, ctx);
const first = JSON.stringify(await stop());
assert(first.includes("completion blocked") && first.includes(check), `red automatic checkpoint was not surfaced: ${first}`);
const evidence = first.match(/red receipt ([a-f0-9]{32})/)?.[1];
if (!blocked) {
	assert(!evidence, "0.x stop produced a red receipt");
	process.exit(0);
}
assert(evidence !== undefined, `missing OMP automatic red receipt: ${first}`);

const execute = (receipt: string, params: Record<string, unknown> = {}, context = ctx) =>
	blocked.execute("blocked", { check, receipt, decision, ...params }, undefined, undefined, context);
await probe.callAll("session_start", {}, other);
assert((await execute(evidence, {}, other)).isError === true, "other OMP session recorded a blocked outcome");
assert((await execute("0".repeat(32))).isError === true, "forged OMP red receipt was accepted");
assert((await execute(evidence, { check: "71-passing.sh" })).isError === true, "passing check was accepted");
assert((await execute(evidence, { decision: "   " })).isError === true, "missing decision was accepted");
const bystander = `${repo}/bystander.txt`;
const prior = readFileSync(bystander, "utf8");
await probe.runTool(probe.writeEvent("foreign-edit", "bystander.txt"), other, () => appendFileSync(bystander, "other session\n"));
await probe.runTool(probe.writeEvent("foreign-restore", "bystander.txt"), other, () => writeFileSync(bystander, prior));
assert((await execute(evidence)).isError === true, "a later write from another session did not invalidate evidence when the contents were restored");
const current = JSON.stringify(await stop()).match(/red receipt ([a-f0-9]{32})/)?.[1];
assert(current !== undefined && current !== evidence, "OMP did not obtain updated red evidence after foreign writes");
const pending = await execute(current);
assert(!pending.isError, `recording OMP outcome failed: ${JSON.stringify(pending)}`);
await probe.runTool(probe.writeEvent("later-write", "work.txt"), ctx, () => appendFileSync(work, "later change\n"));
assert((await execute(current)).isError === true, "post-write OMP receipt was accepted");
const afterWrite = JSON.stringify(await stop());
assert(afterWrite.includes("completion blocked"), `stale outcome let OMP stop: ${afterWrite}`);

const checkpoint = await probe.tools.substrate_checkpoint.execute(
	"checkpoint", { message: "fix: align requested value" }, undefined, undefined, ctx,
);
const fresh = JSON.stringify(checkpoint).match(/red receipt ([a-f0-9]{32})/)?.[1];
assert(checkpoint.isError === true && !!fresh && fresh !== evidence, "explicit OMP session checkpoint did not return a fresh red receipt");
const recorded = await execute(fresh);
assert(!recorded.isError && JSON.stringify(recorded).includes(decision), `fresh OMP outcome failed: ${JSON.stringify(recorded)}`);
assert((await stop()).length === 0, "current OMP blocked outcome did not let the turn stop");
assert(probe.notifications.some(({ message }) => message.includes("turn blocked") && message.includes(fresh) && message.includes(decision)), "OMP did not surface the attributable blocked outcome");
assert((await execute(fresh)).isError === true, "OMP replayed an already consumed outcome");
assert(JSON.stringify(await stop()).includes("completion blocked"), "OMP reused outcome for another turn");
assert(probe.prompts.length === 0, "recorded outcome asked for an approval");
const unauthorized = await probe.callAll("tool_call", probe.writeEvent("protected-write", "substrate-baseline.json"), ctx);
assert(unauthorized.some((answer) => !!answer && typeof answer === "object" && "block" in answer && answer.block === true), "recorded outcome authorized a protected edit");
assert(readFileSync(work, "utf8") === "old value\nrequested value\nlater change\n", "OMP lost or modified pending work");
assert(readFileSync(acceptance, "utf8") === expectedAcceptance, "OMP mutated the acceptance plan");
assert(readFileSync(baseline, "utf8") === expectedBaseline, "OMP mutated baseline");
assert(!existsSync(`${repo}/.git/substrate/gate-receipt.json`), "OMP minted a reusable gate receipt");
