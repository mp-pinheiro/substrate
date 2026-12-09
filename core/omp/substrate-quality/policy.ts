import { existsSync, readFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";

const SUBSTRATE_POLICY = [
	"This repository is governed by Substrate's deterministic quality gate.",
	"Treat every `[substrate — fix before proceeding]` report as blocking: resolve it before unrelated work.",
	"For workflow-health requests, run `substrate verify` directly and unmodified; do not assemble ad hoc test batteries or run `substrate audit` unless the user explicitly requests committed-plan regression.",
	"Run only direct verification relevant to the requested change.",
	"After direct verification, call `substrate_checkpoint`; it gates, tightens improved metrics, and commits only agent-owned paths. Kit changes reach `.substrate/` only through `substrate_update`; never edit `.substrate/` directly.",
	"Never run `jj commit` or `git commit` directly. Never push automatically; publication remains user-owned.",
	"Do not bypass checks, edit generated or protected assets, or relax the baseline unless the user explicitly requests that policy change.",
	"Treat substrate.json as human-approved policy: edit it only when the user directs the policy change; the hooks ask the user first, and the checkpoint leaves the edit for the user to commit.",
	"Before accepting a ratchet regression, cost the alternative refactor and present both options; accepting requires a written reason that is committed to substrate-baseline.json, and `substrate_checkpoint` or `substrate_update` asks the user to approve it before the ceiling moves.",
].join("\n");

// walk up for the vendored gate so subdirectory sessions resolve the repo
function findGateRoot(cwd: string): string | null {
	let dir = resolve(cwd);
	for (;;) {
		if (existsSync(join(dir, ".substrate", "VERSION"))) return dir;
		const parent = dirname(dir);
		if (parent === dir) return null;
		dir = parent;
	}
}

function engineVersion(root: string): string {
	try {
		return readFileSync(join(root, ".substrate", "VERSION"), "utf8").trim();
	} catch {
		return "unknown";
	}
}
// jj rules apply only inside substrate-managed repos whose root carries .jj;
// plain jj repos are governed by their own vendored hooks, not this extension
function findJjRoot(cwd: string): string | null {
	let dir = resolve(cwd);
	for (;;) {
		if (existsSync(join(dir, ".jj"))) return dir;
		const parent = dirname(dir);
		if (parent === dir) return null;
		dir = parent;
	}
}

function toolPath(input: object): string {
	if ("path" in input && typeof input.path === "string") return input.path;
	if ("file_path" in input && typeof input.file_path === "string") return input.file_path;
	if ("file" in input && typeof input.file === "string") return input.file;
	return "";
}

function pathPolicyPayload(root: string, abs: string, event: { toolName: string; input: object }): string {
	let major = 0;
	try {
		const head = readFileSync(join(root, ".substrate", "VERSION"), "utf8").split(/[.\n]/, 1)[0];
		if (/^[0-9]+$/.test(head)) major = Number(head);
	} catch {}
	const hook_event_name = "PreToolUse";
	if (major < 1) return JSON.stringify({ hook_event_name, tool_input: { file_path: abs } });
	return JSON.stringify({ hook_event_name, tool_name: event.toolName, tool_input: { ...event.input, file_path: abs } });
}

function commandArgv(command: string): string[][] {
	const segments: string[] = [];
	let start = 0;
	let quote = "";
	let escaped = false;
	for (let i = 0; i < command.length; i++) {
		const char = command[i];
		if (escaped) {
			escaped = false;
			continue;
		}
		if (quote) {
			if (quote !== "'" && char === "\\") escaped = true;
			else if (char === quote) quote = "";
			continue;
		}
		if (char === "'" || char === '"' || char === "`") {
			quote = char;
		} else if (char === "\n" || char === ";" || char === "&" || char === "|") {
			const segment = command.slice(start, i).trim();
			if (segment) segments.push(segment);
			start = i + 1;
		}
	}
	const finalSegment = command.slice(start).trim();
	if (finalSegment) segments.push(finalSegment);

	return segments.map((segment) => {
		const argv: string[] = [];
		let word = "";
		let inWord = false;
		quote = "";
		escaped = false;
		for (const char of segment) {
			if (escaped) {
				word += char;
				inWord = true;
				escaped = false;
				continue;
			}
			if (quote) {
				if (quote !== "'" && char === "\\") escaped = true;
				else if (char === quote) quote = "";
				else word += char;
				inWord = true;
				continue;
			}
			if (char === "'" || char === '"' || char === "`") {
				quote = char;
				inWord = true;
			} else if (char === " " || char === "\t" || char === "\r") {
				if (inWord) {
					argv.push(word);
					word = "";
					inWord = false;
				}
			} else {
				word += char;
				inWord = true;
			}
		}
		if (inWord) argv.push(word);
		return argv;
	}).filter((argv) => argv.length > 0);
}

function commandTargetCwd(command: string, cwd: string): string {
	for (const argv of commandArgv(command)) {
		for (let i = 1; i < argv.length; i++) {
			if ((argv[i] === "-C" || argv[i] === "--repository") && argv[i + 1]) {
				return resolve(cwd, argv[i + 1]);
			}
		}
	}
	return cwd;
}
function commandVerbIndex(argv: string[]): number {
	for (let i = 1; i < argv.length; i++) {
		if (["-C", "--git-dir", "--repository", "--work-tree", "--namespace", "-R", "-c"].includes(argv[i])) {
			i++;
			continue;
		}
		if (argv[i].startsWith("--git-dir=") || argv[i].startsWith("--repository=")) continue;
		if (argv[i].startsWith("-")) continue;
		return i;
	}
	return -1;
}
function expandHome(path: string): string | null {
	const home = process.env.HOME ?? "";
	for (const prefix of ["~", "$HOME", "${HOME}"]) {
		if (path === prefix || path.startsWith(`${prefix}/`)) return home ? home + path.slice(prefix.length) : null;
	}
	return /[$`]/.test(path) || path.startsWith("~") ? null : path;
}
function vcsTarget(argv: string[], cwd: string): string | null {
	for (let i = 1; i < argv.length; i++) {
		const arg = argv[i];
		if (["-C", "-R", "--repository", "--git-dir"].includes(arg) || arg.startsWith("--git-dir=")) {
			const raw = arg.startsWith("--git-dir=") ? arg.slice("--git-dir=".length) : argv[i + 1];
			const expanded = raw ? expandHome(raw) : null;
			return expanded === null ? null : resolve(cwd, expanded);
		}
		if (["--work-tree", "--namespace", "-c"].includes(arg)) {
			i++;
			continue;
		}
		if (arg.startsWith("-")) continue;
		return cwd;
	}
	return cwd;
}
function vcsTargetGoverned(argv: string[], cwd: string, jjOnly: boolean): boolean {
	const target = vcsTarget(argv, cwd);
	if (target === null) return true;
	if (findGateRoot(target) === null) return false;
	return !jjOnly || findJjRoot(target) !== null;
}
const GIT_MUTATING_VERBS: Record<string, true> = {
	commit: true,
	add: true,
	rebase: true,
	merge: true,
	reset: true,
	restore: true,
	switch: true,
	checkout: true,
	"cherry-pick": true,
	revert: true,
	stash: true,
	clean: true,
	am: true,
	apply: true,
};

function hasGitMutation(command: string, cwd: string): boolean {
	return commandArgv(command).some((args) => {
		const verb = commandVerbIndex(args);
		return args[0] === "git" && verb >= 0 && GIT_MUTATING_VERBS[args[verb]] === true && vcsTargetGoverned(args, cwd, true);
	});
}

function hasDirectCommit(command: string, cwd: string): boolean {
	return commandArgv(command).some((args) => {
		const verb = commandVerbIndex(args);
		const commitForm =
			(args[0] === "jj" && verb >= 0 && ["commit", "describe", "squash"].includes(args[verb])) ||
			(args[0] === "git" && verb >= 0 && args[verb] === "commit");
		return commitForm && vcsTargetGoverned(args, cwd, false);
	});
}

function hasPush(command: string): boolean {
	return commandArgv(command).some((args) => {
		const verb = commandVerbIndex(args);
		return (
			(args[0] === "jj" && verb >= 0 && args[verb] === "git" && args[verb + 1] === "push") ||
			(args[0] === "git" && verb >= 0 && args[verb] === "push")
		);
	});
}

// EnforceJJ normalizes `jj git` away before its git-push match, so the mirror
// must block only raw `git push`; `jj git push` flows on to the push gate.
function hasRawGitPush(command: string, cwd: string): boolean {
	return commandArgv(command).some((args) => {
		const verb = commandVerbIndex(args);
		return args[0] === "git" && verb >= 0 && args[verb] === "push" && vcsTargetGoverned(args, cwd, true);
	});
}
type CommandResult = { exitCode: number; stdout: string; stderr: string };

async function readStream(
	stream: ReadableStream<Uint8Array>,
	onLine?: (line: string) => void,
): Promise<string> {
	const reader = stream.getReader();
	const decoder = new TextDecoder();
	let text = "";
	let consumed = 0;
	for (;;) {
		const chunk = await reader.read();
		if (chunk.done) break;
		text += decoder.decode(chunk.value, { stream: true });
		if (!onLine) continue;
		for (let nl = text.indexOf("\n", consumed); nl !== -1; nl = text.indexOf("\n", consumed)) {
			onLine(text.slice(consumed, nl));
			consumed = nl + 1;
		}
	}
	text += decoder.decode();
	if (onLine && consumed < text.length) onLine(text.slice(consumed));
	return text;
}

// spawnSync blocked the Bun event loop the omp TUI renders on: a checkpoint's
// two gate batteries froze the pane for ~25s.
async function runCommand(
	root: string,
	command: string[],
	options: { stdin?: string; onLine?: (line: string) => void; signal?: AbortSignal; env?: Record<string, string> } = {},
): Promise<CommandResult> {
	const proc = Bun.spawn(command, {
		cwd: root,
		stdin: options.stdin === undefined ? "ignore" : new TextEncoder().encode(options.stdin),
		stdout: "pipe",
		stderr: "pipe",
		signal: options.signal,
		env: options.env ? { ...process.env, ...options.env } : undefined,
		// the engine's grandchild workers inherit its stdout/stderr pipes; killing
		// only `proc` leaves them open. detached makes proc the process-group leader.
		detached: true,
	});
	const killTree = () => {
		try {
			process.kill(-proc.pid, "SIGKILL");
		} catch {
			proc.kill();
		}
	};
	options.signal?.addEventListener("abort", killTree, { once: true });
	try {
		// draining one pipe to completion first deadlocks a child that fills the other
		const [stdout, stderr] = await Promise.all([
			readStream(proc.stdout, options.onLine),
			readStream(proc.stderr, options.onLine),
		]);
		return { exitCode: await proc.exited, stdout, stderr };
	} catch (failure) {
		// a rejected drain must not leave a live VCS transaction tree behind
		killTree();
		await proc.exited;
		throw failure;
	} finally {
		options.signal?.removeEventListener("abort", killTree);
	}
}

async function refreshReport(root: string): Promise<string | null> {
	const report = join(root, ".substrate", "report.sh");
	if (!existsSync(report)) return null;
	const result = await runCommand(root, [report, "--refresh"]);
	const stderr = result.stderr.trim();
	if (result.exitCode !== 0) return stderr || `report refresh exited ${result.exitCode}`;
	return stderr || null;
}

type PolicyDecision = { level: "allow" | "warn" | "ask" | "block"; reason: string };
type ApprovalContext = {
	hasUI: boolean;
	ui: {
		confirm(title: string, message: string): Promise<boolean>;
		notify(message: string, level: "info" | "warning" | "error"): void;
	};
};
type PolicyOutcome = { block: true; reason: string } | { additionalContext: string } | undefined;

function hookDecision(result: CommandResult, failure: string): PolicyDecision {
	if (result.exitCode !== 0) {
		return { level: "block", reason: result.stderr.trim() || `${failure} with exit ${result.exitCode}` };
	}
	const stdout = result.stdout.trim();
	if (!stdout) return { level: "allow", reason: "" };
	let output: unknown = null;
	try {
		output = JSON.parse(stdout);
	} catch {}
	const hook = output && typeof output === "object" && "hookSpecificOutput" in output ? output.hookSpecificOutput : null;
	if (hook && typeof hook === "object") {
		if (
			"permissionDecision" in hook &&
			hook.permissionDecision === "ask" &&
			"permissionDecisionReason" in hook &&
			typeof hook.permissionDecisionReason === "string"
		) {
			return { level: "ask", reason: hook.permissionDecisionReason };
		}
		if (!("permissionDecision" in hook) && "additionalContext" in hook && typeof hook.additionalContext === "string") {
			return { level: "warn", reason: hook.additionalContext };
		}
	}
	return { level: "block", reason: `${failure}: unreadable policy decision ${stdout}` };
}

async function applyPolicyDecision(decision: PolicyDecision, ctx: ApprovalContext): Promise<PolicyOutcome> {
	if (decision.level === "allow") return undefined;
	if (decision.level === "warn") {
		if (ctx.hasUI) ctx.ui.notify(decision.reason, "warning");
		return { additionalContext: `Substrate warning: ${decision.reason}` };
	}
	if (decision.level === "block") return { block: true, reason: decision.reason };
	if (!ctx.hasUI) {
		return {
			block: true,
			reason: `${decision.reason}\nThis session has no UI to ask the user, so the change is blocked. Hand it to the user.`,
		};
	}
	if (await ctx.ui.confirm("Substrate: approve this change?", decision.reason)) return undefined;
	return { block: true, reason: `The user declined this change. ${decision.reason}` };
}

export {
	applyPolicyDecision,
	commandArgv,
	commandTargetCwd,
	commandVerbIndex,
	engineVersion,
	findGateRoot,
	hasGitMutation,
	hasDirectCommit,
	hasRawGitPush,
	hasPush,
	findJjRoot,
	hookDecision,
	pathPolicyPayload,
	refreshReport,
	runCommand,
	SUBSTRATE_POLICY,
	toolPath,
};
export type { ApprovalContext, CommandResult };
