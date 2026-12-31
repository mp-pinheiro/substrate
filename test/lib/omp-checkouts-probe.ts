import { appendFileSync, existsSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { bootProbe } from "./pi-probe";

const [extension, layout, version, plain, mode, activeCheckout] = process.argv.slice(2);
const startup = process.cwd();
const main = activeCheckout || startup;
const topic = join(main, ".workspaces", "topic");
const bashOnly = join(main, ".workspaces", "bash-only");
const jj = layout !== "git";
const probe = await bootProbe(extension);
const blockedAtStartup = Boolean(probe.tools.substrate_blocked);
const ctx = probe.context(main, { hasUI: true, approve: true }, "checkout/probe");
const decoder = new TextDecoder();
let call = 0;

function assert(ok: unknown, message: string): asserts ok {
	if (!ok) throw new Error(message);
}

function run(root: string, args: string[]): string {
	const out = Bun.spawnSync(args, { cwd: root, stdin: "ignore", stdout: "pipe", stderr: "pipe" });
	assert(out.success, `${args.join(" ")} failed in ${root}\n${decoder.decode(out.stderr)}`);
	return decoder.decode(out.stdout);
}

function mainPosition(): string {
	return jj
		? run(main, ["jj", "log", "--no-graph", "-r", "@", "-T", "commit_id"]) + "\n" +
			run(main, ["jj", "log", "--no-graph", "-r", "main", "-T", "commit_id"])
		: run(main, ["git", "rev-parse", "HEAD", "refs/heads/main"]);
}

function committed(root: string, path: string): string {
	return jj ? run(root, ["jj", "file", "show", "-r", "@-", path]) : run(root, ["git", "show", `HEAD:${path}`]);
}

function bashEvent(command: string) {
	return { toolName: "bash", toolCallId: `bash-${++call}`, input: { command }, content: [], isError: false };
}

function editEvent(input: Record<string, unknown>) {
	return { toolName: "edit", toolCallId: `edit-${++call}`, input, content: [], isError: false };
}

async function blocks(event: Record<string, unknown>, who = ctx): Promise<string[]> {
	return (await probe.callAll("tool_call", event, who)).flatMap((result) =>
		result && typeof result === "object" && "block" in result && result.block === true && "reason" in result ? [String(result.reason)] : [],
	);
}

async function use(event: Record<string, unknown>, effect: () => void, who = ctx): Promise<unknown> {
	const denied = await blocks(event, who);
	assert(denied.length === 0, denied.join("\n"));
	effect();
	return probe.resultAll(event, who);
}

function fileWrite(root: string, file: string, text: string, who = ctx) {
	const path = join(root, file);
	return use(probe.writeEvent(`write-${++call}`, path), () => appendFileSync(path, `${text}\n`), who);
}

function bash(command: string, who = ctx) {
	return use(bashEvent(command), () => run(main, ["/usr/bin/bash", "-c", command]), who);
}

async function invoke(toolName: string, params: Record<string, unknown>) {
	const tool = probe.tools[toolName];
	assert(tool, `Tool ${toolName} was not available`);
	return tool.execute(`gate-${++call}`, params, undefined, undefined, ctx);
}

function checkpoint(message: string, checkout?: string) {
	return invoke("substrate_checkpoint", checkout ? { message, checkout } : { message });
}

function checkpointText(outcome: Record<string, unknown>): string {
	const content = outcome.content as { type: string; text: string }[];
	return content.map((item) => item.text).join("\n");
}

async function prompt(systemPrompt: string[] = []): Promise<string[]> {
	const results = await probe.callAll("before_agent_start", { systemPrompt }, ctx);
	const first = results[0];
	assert(first && typeof first === "object" && "systemPrompt" in first && Array.isArray(first.systemPrompt), "The turn prompt did not include the Substrate policy");
	return first.systemPrompt;
}

function stop(who = ctx) {
	return probe.callAll("session_stop", { stop_hook_active: false }, who);
}

await probe.callAll("session_start", {}, ctx);
const before = mainPosition();

if (mode === "neighbors") {
	const problems: string[] = [];
	const session = (cwd: string, id: string) => probe.context(cwd, { hasUI: true, approve: true }, id);
	const [peer, helper, visitor] = [session(main, "checkout/peer"), session(plain, "elsewhere/helper"), session(plain, "elsewhere/visitor")];
	const expectPending = (step: string, want: string, replies: unknown[]) => {
		const listed = jj ? run(main, ["jj", "diff", "--name-only"]) : run(main, ["git", "status", "--porcelain", "-uall"]).replace(/^.. /gm, "");
		const got = listed.trim().split("\n").sort().join(" ");
		if (got !== want) problems.push(`After ${step} the pending files are ${got}, expected ${want}`);
		if (replies.length > 0) problems.push(`${step} answered ${JSON.stringify(replies)}`);
	};
	const lookIn = `cd '${main}' && true`;
	await bash("true", peer);
	await bash(lookIn, visitor);
	await fileWrite(main, "second.txt", "helper edit", helper);

	const unrelated = bashEvent("sleep 5");
	await blocks(unrelated, helper);
	const overlapping = bashEvent("sleep 1");
	await blocks(overlapping, peer);
	await fileWrite(main, "work.txt", "owner edit");
	await probe.resultAll(overlapping, peer);
	const failedEdit = { ...probe.writeEvent("failed-edit", join(main, "shared.txt")), isError: true };
	await blocks(failedEdit);
	await bash("printf 'peer\\n' > shared.txt", peer);
	await probe.resultAll(failedEdit, ctx);
	await bash("printf 'art\\n' > art.txt");
	await fileWrite(main, "CLAUDE.md", "owner rule");
	await probe.resultAll(unrelated, helper);
	const saved = await checkpoint("fix: commit the files of this session");
	expectPending("the owner checkpoint", "CLAUDE.md second.txt shared.txt", saved.isError ? [checkpointText(saved)] : []);

	await fileWrite(main, "blocked.txt", "helper edit", helper);
	await bash("true");
	run(main, jj ? ["jj", "describe", "-r", "@-", "-m", "test: reword"] : ["git", "commit", "-q", "--allow-empty", "-m", "test: move"]);
	await bash("true");
	expectPending("the owner stop", "CLAUDE.md blocked.txt second.txt shared.txt", await stop());
	await bash("true", peer);
	expectPending("the peer stop", "CLAUDE.md blocked.txt second.txt shared.txt", await stop(peer));

	writeFileSync(join(main, "hand.txt"), "typed by the user\n");
	await bash(lookIn, visitor);
	expectPending("the visitor stop", "CLAUDE.md blocked.txt hand.txt second.txt shared.txt", await stop(visitor));
	expectPending("the helper stop", "CLAUDE.md hand.txt shared.txt", await stop(helper));
	assert(problems.length === 0, problems.join("\n"));
	process.exit(0);
}

if (mode === "subagents") {
	const unvisited = join(main, ".workspaces", "flags-only");
	const starter = join(plain, "sessions", "2026-01-01T00-00-00-000Z_checkout-probe");
	mkdirSync(join(starter, "Worker"), { recursive: true });
	writeFileSync(`${starter}.jsonl`, `{"type":"title","title":""}\n${JSON.stringify({ type: "session", version: 3, id: "checkout/probe", cwd: main })}\n`);
	writeFileSync(join(starter, "Worker.jsonl"), `${JSON.stringify({ type: "session", version: 3, id: "worker" })}\n`);
	const bound = await Promise.all([bootProbe(extension), bootProbe(extension)]);
	const [worker, nested] = ["Worker.jsonl", "Worker/Nested.jsonl"].map((file, index) => {
		const who = bound[index].context(main, undefined, file, join(starter, file));
		const refused = async (event: Record<string, unknown>) =>
			(await bound[index].callAll("tool_call", event, who)).some((result) => result && typeof result === "object" && "block" in result);
		const write = (path: string) => bound[index].runTool(bound[index].writeEvent(`${file}-${++call}`, path), who, () => appendFileSync(path, `${file}\n`));
		return { probe: bound[index], who, refused, write };
	});
	for (const agent of [worker, nested]) {
		assert(await agent.refused(agent.probe.writeEvent(`${++call}`, join(main, "protected.txt"))), "A subagent wrote a protected path");
		assert(await agent.refused(bashEvent("git commit -am 'fix: skip the checkpoint'")), "A subagent committed directly");
		assert(await agent.refused(agent.probe.writeEvent(`${++call}`, join(main, "CLAUDE.md"))), "A subagent changed an ask path without a question");
	}
	const waiting = { toolName: "wait", toolCallId: "wait", input: {}, content: [], isError: false };
	await blocks(waiting);
	await worker.write(join(main, "work.txt"));
	await nested.write(join(topic, "second.txt"));
	await probe.resultAll(waiting, ctx);
	const prompted = JSON.stringify(await worker.probe.callAll("before_agent_start", { systemPrompt: [] }, worker.who));
	assert(prompted.includes("This session is a subagent"), `A subagent did not learn that it shares ownership ${prompted}`);
	assert((await worker.probe.callAll("session_stop", { stop_hook_active: false }, worker.who)).length === 0 && mainPosition() === before,
		"A subagent's stop committed or blocked");
	const saved = [await checkpoint("fix: commit the files of a subagent", main), await checkpoint("fix: commit the files of a nested subagent", topic)];
	assert(checkpointText(saved[0]).includes(`Other checkouts still have pending agent-owned work: ${topic}`), "The main session did not learn which checkout its subagent used");
	assert(saved.every((outcome) => !outcome.isError) && committed(main, "work.txt").includes("Worker.jsonl") && committed(topic, "second.txt").includes("Nested.jsonl"),
		`The main session could not commit its subagents' files ${saved.map(checkpointText).join("\n")}`);
	for (const event of [
		{ toolName: "eval", input: { code: "write" } },
		{ toolName: "ast_edit", input: { paths: [join(unvisited, "*.txt")] } },
		{ toolName: "write", input: { path: "conflict://1" } },
	]) {
		const root = event.toolName === "ast_edit" ? unvisited : main;
		const reply = JSON.stringify(await use({ ...event, toolCallId: `scan-${++call}`, content: [], isError: false },
			() => appendFileSync(join(root, "protected.txt"), "changed\n")) ?? null);
		assert(reply.includes("fix before proceeding") && reply.includes("protected.txt"), `${event.toolName} changed a protected file without a report ${reply}`);
		writeFileSync(join(root, "protected.txt"), "seed\n");
	}
	const engine = process.env.SUBSTRATE_ENGINE_BIN;
	const broken = join(plain, "broken-engine");
	for (const [scan, expected] of [["exit 3", "scan failed with exit 3"], ["kill -9 $$", "scan failed with exit"], ["echo junk", "scan failed: unreadable"]]) {
		writeFileSync(broken, `#!/usr/bin/env bash\n[ "$2" != changed-files-scan ] || { ${scan}; exit; }\nexec '${engine}' "$@"\n`, { mode: 0o755 });
		process.env.SUBSTRATE_ENGINE_BIN = broken;
		const reply = JSON.stringify(await fileWrite(main, "work.txt", "written without a scan") ?? null);
		process.env.SUBSTRATE_ENGINE_BIN = engine;
		assert(reply.includes("fix before proceeding") && reply.includes(expected), `A scan ending in ${scan} looked clean ${reply}`);
	}
	const gone = bashEvent(`git -C '${topic}' status --porcelain`);
	assert((await blocks(gone)).length === 0, "A read-only command in a checkout was refused");
	rmSync(topic, { recursive: true, force: true });
	await probe.resultAll(gone, ctx);
	process.exit(0);
}

if (mode === "mixed") {
	assert(!blockedAtStartup && Boolean(probe.tools.substrate_blocked),
		"The 0.x startup did not expose the blocked tool after entering the 1.x checkout");
	const denied = await checkpoint("fix: rerun the red workspace checkpoint", bashOnly);
	const receipt = checkpointText(denied).match(/red receipt ([a-f0-9]{32})/)?.[1];
	assert(denied.isError && receipt, `Mixed-kit session did not receive the 1.x red receipt ${checkpointText(denied)}`);
	const params = { check: "70-checkout-probe.sh", receipt, decision: "Should this workspace allow the red marker?" };
	const legacy = await probe.tools.substrate_blocked.execute("legacy-blocked", params, undefined, undefined,
		probe.context(startup, undefined, "legacy-only"));
	assert(legacy.isError && checkpointText(legacy).includes("require a v1"), `The tool accepted a legacy target ${checkpointText(legacy)}`);
	const recorded = await invoke("substrate_blocked", params);
	assert(!recorded.isError, `The tool did not work in the active 1.x checkout ${checkpointText(recorded)}`);
	process.exit(0);
}

if (mode === "legacy") {
	assert(version === "0.4.7" && !probe.tools.substrate_workspace, "0.4.7 advertised a workspace tool");
	await fileWrite(topic, "work.txt", "legacy pending workspace");
	const attempted = await checkpoint("fix: keep legacy routing");
	assert(attempted.isError === true && checkpointText(attempted) ===
		"[substrate — hand to user] policy.protected: no pending agent-owned changes; preserve the work and ask the user to handle it",
		`Legacy checkpoint changed target or refusal ${JSON.stringify(attempted)}`);
	assert((await stop()).length === 0, "Legacy stop started checkpointing in another checkout");
	assert(!(await prompt()).join("\n").includes("currently commits in"), "Legacy prompt advertised checkout routing");
	assert(mainPosition() === before && committed(topic, "work.txt") === "seed\n", "Legacy routing unexpectedly committed work");
	if (jj) {
		const declined = await blocks(bashEvent(`cd -- '${plain}' && jj commit -m 'fix: outside'`));
		assert(declined.length > 0, "Legacy Bash no longer applies the session checkout guard");
	}
	process.exit(0);
}

if (mode === "resume") {
	const message = "fix: recover edits after reopening the session";
	const ambiguous = await checkpoint(message);
	const refusal = checkpointText(ambiguous);
	assert(ambiguous.isError === true && [topic, bashOnly].every((checkout) => refusal.includes(`substrate_checkpoint(${JSON.stringify({ message, checkout })})`)),
		`The restarted session did not offer both pending workspaces ${refusal}`);
	const bookmarkBefore = jj ? run(topic, ["jj", "--ignore-working-copy", "log", "-r", "topic-publish", "--no-graph", "-T", "commit_id"]) : "";
	const noticesBefore = probe.notifications.length;
	const stopped = JSON.stringify(await stop());
	const receipt = stopped.match(/red receipt ([a-f0-9]{32})/)?.[1];
	assert(stopped.includes("completion blocked") && stopped.includes(bashOnly) && stopped.includes("70-checkout-probe.sh") && receipt,
		`The restarted stop did not name the red workspace ${stopped}`);
	assert(committed(topic, "second.txt").includes("multi-file edit") && committed(bashOnly, "second.txt") === "seed\n",
		"Stop failed to commit the green workspace separately from the red one");
	if (jj) {
		const bookmarkAfter = run(topic, ["jj", "--ignore-working-copy", "log", "-r", "topic-publish", "--no-graph", "-T", "commit_id"]);
		const commit = run(topic, ["jj", "--ignore-working-copy", "log", "-r", "@-", "--no-graph", "-T", "commit_id"]);
		assert(bookmarkAfter === bookmarkBefore && commit !== bookmarkBefore, "omp Stop moved the sideways bookmark");
		const warning = `checkpoint left publication bookmark "topic-publish" at ${bookmarkBefore}; run jj bookmark set topic-publish -r ${commit} --allow-backwards to publish this checkpoint`;
		const notifications = probe.notifications.slice(noticesBefore);
		assert(notifications.some(({ message }) => message.split("\n").includes(warning)),
			`omp Stop omitted the bookmark warning ${JSON.stringify(notifications)}`);
	}
	assert(mainPosition() === before, "Stop advanced the main checkout");
	await fileWrite(main, "work.txt", "main was written last");
	assert((await prompt()).join("\n").includes(`currently commits in ${main}.`), "The red receipt case did not leave main as the default target");
	const outcome = await invoke("substrate_blocked", {
		check: "70-checkout-probe.sh", receipt, decision: "Should this workspace allow the red marker?",
	});
	assert(!outcome.isError, `Blocked outcome used the wrong checkout ${checkpointText(outcome)}`);
	assert((await stop()).length === 0 && committed(bashOnly, "blocked.txt") === "green\n" &&
		committed(main, "work.txt").includes("main was written last"), "Blocked outcome did not preserve red work and checkpoint the separate green work");
	process.exit(0);
}

const workspace = await invoke("substrate_workspace", { name: "topic", from: "main", bookmark: "topic-publish" });
const details = workspace.details;
assert(!workspace.isError && details && typeof details === "object" && "path" in details && details.path === topic &&
	"bookmark" in details && details.bookmark === "topic-publish", `Workspace creation did not bind its returned checkout ${JSON.stringify(workspace)}`);
assert(jj ? existsSync(join(topic, ".jj", "repo")) : existsSync(join(topic, ".git")), "Workspace tool returned no usable checkout");
const bound = (await prompt()).join("\n");
assert(bound.includes(`currently commits in ${topic}`) && bound.includes(`cd -- '${topic}' &&`), "Prompt did not tell the bound session how to enter the workspace");

const prompts = probe.prompts.length;
const protectedMove = await blocks(editEvent({ input: `*** Begin Patch\n[work.txt#1234]\nMV ".workspaces/topic/substrate-baseline.json"\n*** End Patch\n`, paths: ["AGENTS.md"] }));
assert(protectedMove.some((reason) => reason.includes("baseline changes are checkpoint/baseline-transaction owned")) && probe.prompts.length === prompts,
	`A protected hashline move did not block in the workspace before asking about another target ${JSON.stringify({ protectedMove, prompts: probe.prompts })}`);
const protectedPatch = await blocks(editEvent({ input: "*** Begin Patch\n*** Delete File: .workspaces/topic/substrate-baseline.json\n*** End Patch\n" }));
assert(protectedPatch.some((reason) => reason.includes("baseline changes are checkpoint/baseline-transaction owned")),
	`Raw apply_patch bypassed the workspace protected path guard ${protectedPatch.join("\n")}`);
const asks = await blocks(editEvent({ paths: ["AGENTS.md", ".workspaces/topic/CLAUDE.md"] }));
assert(asks.length === 0 && probe.prompts.length === prompts + 1, "Multi-file edit did not ask once for all governance files");
assert(["AGENTS.md", "CLAUDE.md"].every((file) => probe.prompts[prompts].message.includes(file)), "The unified ask omitted a target reason");

const direct = jj ? "jj commit" : "git commit";
const outside = await blocks(bashEvent(`cd -- '${plain}' && ${direct} -m 'fix: outside'`));
assert(outside.length === 0, `An ungoverned checkout got the main checkout's commit guard ${outside.join("\n")}`);
const inside = await blocks(bashEvent(`cd -- .workspaces/topic && ${direct} -m 'fix: inside'`));
assert(inside.some((reason) => reason.includes("checkpoint")), "Direct commit inside the governed workspace was allowed");

await fileWrite(topic, "work.txt", "file tool work");
const first = await checkpoint("fix: checkpoint the file tool work");
assert(!first.isError && committed(topic, "work.txt").includes("file tool work") && mainPosition() === before,
	`File checkpoint moved the wrong checkout ${checkpointText(first)}`);
if (jj) {
	assert(run(topic, ["jj", "log", "--no-graph", "-r", "@- | topic-publish", "-T", 'commit_id ++ "\\n"']).trim().split("\n").length === 1,
		"The workspace checkpoint did not advance its recorded bookmark");
}

await bash("cd .workspaces && cd bash-only; printf 'Bash workspace ownership\\n' >> work.txt");
const message = "fix: checkpoint the Bash workspace work";
const wrong = await checkpoint(message, main);
const denial = checkpointText(wrong);
assert(wrong.isError === true && denial.includes(`substrate_checkpoint(${JSON.stringify({ message, checkout: bashOnly })})`) && !denial.includes("hand to user") && !denial.includes("./bin/substrate"),
	`Checkpoint refused without a usable workspace call ${denial}`);
if (jj) {
	const rail = await blocks(bashEvent("jj --repository=. operation restore 00000000"));
	assert(rail.some((reason) => reason.includes(`use the substrate_checkpoint tool with checkout set to ${JSON.stringify(bashOnly)}`) && !reason.includes("--session")),
		`Shared jj checkout did not name the checkpoint tool and checkout ${rail.join("\n")}`);
	assert((await blocks(bashEvent("jj bookmark set unpushed -r main"))).length === 0, "Checkout rail blocked a bookmark command");
}
const shellCheckpoint = await blocks(bashEvent(`cd .workspaces/bash-only && substrate checkpoint --message '${message}'`));
assert(shellCheckpoint.some((reason) => reason.includes(`Use the substrate_checkpoint tool with checkout set to ${JSON.stringify(bashOnly)}`)),
	`Unbound Bash checkpoint did not name the omp remedy ${shellCheckpoint.join("\n")}`);
const second = await checkpoint(message, bashOnly);
assert(!second.isError && committed(bashOnly, "work.txt").includes("Bash workspace ownership") && mainPosition() === before,
	`Bash checkpoint did not commit the checkout reached by leading cd ${checkpointText(second)}`);

const flag = jj ? "jj --repository=.workspaces/flags-only status" : "git -C .workspaces/flags-only status --porcelain";
await bash(`${flag} && printf 'VCS flag workspace ownership\\n' >> .workspaces/flags-only/work.txt`);
const flagged = await checkpoint("fix: checkpoint the checkout in the VCS option");
assert(!flagged.isError && committed(join(main, ".workspaces", "flags-only"), "work.txt").includes("VCS flag workspace ownership") &&
	mainPosition() === before, `The VCS repository option did not route the Bash ledger ${checkpointText(flagged)}`);

const script = join(plain, "changes-protected.sh");
writeFileSync(script, "printf 'unexpected\\n' >> protected.txt\n");
const observed = await bash(`cd .workspaces/bash-only && /usr/bin/bash '${script}'`);
assert(JSON.stringify(observed ?? null).includes("Protected path protected.txt changed.") && JSON.stringify(observed ?? null).includes("fix before proceeding"),
	"Post-tool scan missed protected content changed inside the Bash checkout");
writeFileSync(join(bashOnly, "protected.txt"), "seed\n");

await fileWrite(main, "work.txt", "main file tool work");
const started = await prompt();
assert(started.join("\n").includes(`currently commits in ${main}`), "Prompt did not update to the checkout that was last written");
await bash("printf 'known ledger Bash ownership\\n' >> .workspaces/topic/work.txt");
await bash("true");
const updated = await prompt(started);
assert(updated.join("\n").includes(`currently commits in ${topic}`) && !updated.join("\n").includes(`currently commits in ${main}.`), "Prompt did not replace its initial routing after the write");
if (jj) {
	const inTarget = await blocks(bashEvent("jj --repository=. rebase -r @ -d main"));
	assert(inTarget.length === 0, `The rail refused the checkout that already has owned work ${inTarget.join("\n")}`);
	const shellRestructure = await blocks(bashEvent("cd .workspaces/topic && substrate restructure --op describe --revision topic-publish --message 'fix: rename the workspace commit'"));
	assert(shellRestructure.some((reason) => reason.includes("Use the substrate_restructure tool.") && !reason.includes("--session")),
		`Unbound Bash restructure did not name the omp remedy ${shellRestructure.join("\n")}`);
	const restructure = await invoke("substrate_restructure", {
		op: "describe", revision: "topic-publish", message: "fix: rename the workspace commit",
	});
	assert(!restructure.isError && run(topic, ["jj", "log", "--no-graph", "-r", "topic-publish", "-T", "description"]).trim() === "fix: rename the workspace commit",
		`Restructure used the wrong checkout ${checkpointText(restructure)}`);
}
const third = await checkpoint("fix: checkpoint the known workspace");
assert(!third.isError && committed(topic, "work.txt").includes("known ledger Bash ownership") &&
	checkpointText(third).includes(`Other checkouts still have pending agent-owned work: ${main}`),
	`Bash missed a known checkout or a no-op displaced the last-written checkout ${checkpointText(third)}`);
const explicit = await checkpoint("fix: checkpoint explicitly in the main checkout", ".");
assert(!explicit.isError && committed(main, "work.txt").includes("main file tool work"), `Explicit checkout picked the wrong target ${checkpointText(explicit)}`);
if (jj) run(topic, ["jj", "new", "parents(topic-publish)"]);

const append = () => {
	for (const root of [topic, bashOnly]) appendFileSync(join(root, "second.txt"), "multi-file edit\n");
};
await use(editEvent({ paths: [".workspaces/topic/second.txt", ".workspaces/bash-only/second.txt"] }), append);
await fileWrite(bashOnly, "blocked.txt", "red");
