import { appendFileSync, existsSync, rmSync } from "node:fs";
import { runCommand } from "../../core/omp/substrate-quality/policy";
import { bootProbe } from "./pi-probe";

const [extension, repo, hold, ready] = process.argv.slice(2);
const lock = `${repo}/.git/substrate-checkpoint.lock`;

function assert(ok: boolean, message: string): asserts ok {
	if (!ok) throw new Error(message);
}

const probe = await bootProbe(extension);
const ctx = probe.context(repo, undefined, "interrupted");
await probe.callAll("session_start", {}, ctx);
await probe.runTool(probe.writeEvent("edit", "work.txt"), ctx, () => appendFileSync(`${repo}/work.txt`, "three\n"));

const checkpoint = (signal?: AbortSignal) =>
	probe.tools.substrate_checkpoint.execute("checkpoint", { message: "fix: change the work" }, signal, undefined, ctx);
const user = new AbortController();
const running = checkpoint(user.signal);
const first = await Promise.race([running, runCommand(repo, ["timeout", "30", "cat", ready])]);
assert("exitCode" in first && first.exitCode === 0, `the checkpoint did not reach its gate: ${JSON.stringify(first)}`);
rmSync(hold, { recursive: true, force: true });
assert(existsSync(lock), "the running checkpoint has no lock");
const interruptedAt = Date.now();
user.abort();
const stopped = JSON.stringify(await running);
assert(Date.now() - interruptedAt < 8000, "an interrupted checkpoint did not stop in time");
assert(stopped.includes("interrupted"), `an interrupted checkpoint did not say so: ${stopped}`);
assert(!existsSync(lock), "an interrupted checkpoint left its lock");
const retried = await checkpoint();
assert(!retried.isError, `the next checkpoint failed: ${JSON.stringify(retried)}`);

const stubborn = new AbortController();
const startedAt = Date.now();
const ignored = runCommand(repo, ["bash", "-c", 'trap "" TERM; sleep 30 & wait; sleep 30'], { signal: stubborn.signal, graceMs: 500 });
setTimeout(() => stubborn.abort(), 300);
await ignored;
const took = Date.now() - startedAt;
assert(took >= 700 && took < 5000, `a command that ignores the stop request ran for ${took} ms`);
