import { existsSync, readFileSync, realpathSync, statSync } from "node:fs";
import { basename, dirname, isAbsolute, join, resolve } from "node:path";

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

function pathPolicyPayload(abs: string, event: { toolName: string; input: object }, cwd: string, options: {
	operand?: string; hashlineDisplay?: boolean; noUI: boolean; modern: boolean;
}): string {
	const hook_event_name = "PreToolUse";
	if (!options.modern) return JSON.stringify({ hook_event_name, tool_input: { file_path: abs } });
	return JSON.stringify({ hook_event_name, tool_name: event.toolName, cwd, substrate_resolved_target: true, substrate_no_ui: options.noUI,
		tool_input: { ...event.input, path: options.operand, file_path: abs, hashline_display: options.hashlineDisplay } });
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

	return segments.map((segment) => argvWords(segment, "legacy")).filter((argv) => argv.length > 0);
}

function argvWords(segment: string, mode: "legacy" | "shell" | "git"): string[] {
	const argv: string[] = [];
	let word = "";
	let inWord = false;
	let quote = "";
	let escaped = false;
	for (const char of segment) {
		if (escaped) {
			word += char;
			inWord = true;
			escaped = false;
			continue;
		}
		if (char === "\\" && (quote !== "'" && (quote || mode !== "legacy"))) {
			escaped = true;
			continue;
		}
		if (quote) {
			if (char === quote) quote = "";
			else word += char;
			inWord = true;
			continue;
		}
		if (char === "'" || char === '"' || (char === "`" && mode === "legacy")) {
			quote = char;
			inWord = true;
		} else if (char === " " || char === "\t" || char === "\r" || (mode !== "legacy" && /\s/.test(char))) {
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
	if (mode === "git" && (quote || escaped)) return [];
	if (inWord) argv.push(word);
	return argv;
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

const JJ_VALUES = new Set("-R --repository --color --at-op --at-operation --config --config-file --config-toml".split(" "));
const GIT_VALUES = new Set("-C -c --git-dir --work-tree --namespace --config-env --exec-path".split(" "));
const JJ_GROUPS = new Set("file op operation bookmark branch tag config workspace git util sparse".split(" "));

type VcsInvocation = {
	program: "git" | "jj";
	cwd: string | null;
	target: string | null;
	verbIndex: number;
	subcommandIndex: number;
	execCwd: string | null;
	gitDir: string | null;
	workTree: string | null;
	options: string[];
};

function literalShellPath(path: string): string | null {
	return path && !/[$`*?[\]]/.test(path) ? expandHome(path) : null;
}

function absolutePath(path: string | null, cwd: string | null): string | null {
	if (path === null) return null;
	return isAbsolute(path) ? resolve(path) : cwd === null ? null : resolve(cwd, path);
}

function readVcsArgv(argv: string[], cwd: string | null): VcsInvocation | null {
	if (argv.length === 0) return null;
	const program = basename(argv[0]);
	if (program !== "git" && program !== "jj") return null;
	const valueFlags = program === "jj" ? JJ_VALUES : GIT_VALUES;
	const options: string[] = [];
	let execCwd = cwd;
	let repo: string | null | undefined;
	let gitDir: string | null | undefined;
	let workTree: string | null | undefined;
	let verbIndex = -1;
	let subcommandIndex = -1;
	for (let i = 1; i < argv.length; i++) {
		const arg = argv[i];
		if (!arg.startsWith("-") || arg === "-") {
			if (verbIndex < 0) {
				verbIndex = i;
				if (program === "git") break;
			} else if (subcommandIndex < 0 && JJ_GROUPS.has(argv[verbIndex])) {
				subcommandIndex = i;
			}
			continue;
		}
		if (arg === "--") {
			if (verbIndex < 0 && i + 1 < argv.length) verbIndex = i + 1;
			break;
		}
		const eq = arg.indexOf("=");
		let key = eq < 0 ? arg : arg.slice(0, eq);
		let value = eq < 0 ? undefined : arg.slice(eq + 1);
		if (program === "jj" && key.startsWith("-R") && key !== "-R") {
			key = "-R";
			value = arg.slice(2);
		}
		if (!valueFlags.has(key)) continue;
		value ??= argv[++i];
		if (value === undefined) break;
		switch (key) {
			case "-R":
			case "--repository":
				repo = literalShellPath(value);
				break;
			case "-C":
				if (value) execCwd = absolutePath(literalShellPath(value), execCwd);
				break;
			case "--git-dir":
				gitDir = literalShellPath(value);
				break;
			case "--work-tree":
				workTree = literalShellPath(value);
				break;
			case "-c":
				options.push(key, value);
				break;
			case "--config":
			case "--config-file":
			case "--config-toml":
			case "--config-env":
				options.push(`${key}=${value}`);
		}
	}
	cwd = repo === undefined ? execCwd : absolutePath(repo, execCwd);
	gitDir = gitDir === undefined ? undefined : absolutePath(gitDir, execCwd);
	workTree = workTree === undefined ? undefined : absolutePath(workTree, execCwd);
	const target = workTree !== undefined ? workTree : gitDir !== undefined ? gitDir : cwd;
	if (program === "jj" && repo !== undefined && cwd !== null) options.unshift("--repository", cwd);
	return { program, verbIndex, subcommandIndex, cwd, execCwd, target, gitDir: gitDir ?? null, workTree: workTree ?? null, options };
}

type HereDocument = { delimiter: string; stripTabs: boolean };
const HEREDOC_HEADER = /^<<(-)?[ \t]*((?:'[^']*'|"[^"]*"|\\[^\n]|[^"'\\ \t\n;&|<>()])+)/;

function skipHereDocuments(command: string, at: number, pending: HereDocument[]): number {
	for (const { delimiter, stripTabs } of pending) {
		while (at < command.length) {
			const end = command.indexOf("\n", at);
			if (end < 0) return command.length;
			const line = command.slice(at, end);
			at = end + 1;
			if ((stripTabs ? line.replace(/^\t+/, "") : line) === delimiter) break;
		}
	}
	return at;
}

function* shellSections(command: string) {
	let start = 0;
	let quote = "";
	let hereDocs: HereDocument[] | undefined;
	for (let i = 0; i < command.length; i++) {
		const char = command[i];
		if (char === "\\" && quote !== "'") {
			i++;
		} else if (quote) {
			if (char === quote) quote = "";
		} else if (char === "'" || char === '"' || char === "`") {
			quote = char;
		} else if (char === "$" && (command[i + 1] === "(" || command[i + 1] === "{")) {
			const end = command.indexOf(command[i + 1] === "(" ? ")" : "}", i + 2);
			if (end >= 0) i = end;
		} else if (char === "<" && command[i - 1] !== "<" && command[i + 1] === "<") {
			const match = HEREDOC_HEADER.exec(command.slice(i));
			if (match) {
				(hereDocs ??= []).push({ delimiter: argvWords(match[2], "shell")[0], stripTabs: match[1] === "-" });
				i += match[0].length - 1;
			}
		} else if (char === "#" && (i === start || /\s/.test(command[i - 1]))) {
			const end = command.indexOf("\n", i);
			const next = end < 0 ? command.length : hereDocs ? skipHereDocuments(command, end + 1, hereDocs) : end + 1;
			yield { text: command.slice(start, i), next, separator: "\n" };
			i = next - 1;
			start = next;
			hereDocs = undefined;
		} else if ("\n;&|()".includes(char) || ("{}".includes(char) && (i === start || /[\s;()&|]/.test(command[i - 1])) && /[\s;]/.test(command[i + 1] ?? " "))) {
			const separator = (char === "&" || char === "|") && command[i + 1] === char ? char + char : char;
			let next = i + separator.length;
			if (separator === "\n" && hereDocs) {
				next = skipHereDocuments(command, next, hereDocs);
				hereDocs = undefined;
			}
			yield { text: command.slice(start, i), next, separator };
			i = next - 1;
			start = next;
		}
	}
	yield { text: command.slice(start), next: command.length, separator: "" };
}

export function physicalPath(path: string): string {
	let current = "/";
	for (const part of (isAbsolute(path) ? path : `${process.cwd()}/${path}`).split("/")) {
		if (part === "" || part === ".") continue;
		current = part === ".." ? dirname(current) : realpathSync.native(current === "/" ? `/${part}` : `${current}/${part}`);
	}
	return current;
}

function shellDirectory(path: string, cwd: string | null, mode: "logical" | "physical" = "logical"): string | null {
	const literal = literalShellPath(path);
	if (literal === null) return null;
	const absolute = isAbsolute(literal) ? literal : cwd === null ? null : `${cwd}/${literal}`;
	if (absolute === null) return null;
	try {
		const target = mode === "logical" ? resolve(absolute) : physicalPath(absolute);
		if (statSync(target).isDirectory()) return target;
	} catch {}
	return null;
}

function leadingCommand(command: string, cwd: string): { command: string; cwd: string; unresolved: boolean } {
	let at = 0;
	let current = cwd;
	for (const section of shellSections(command)) {
		if (section.separator !== "&&" && section.separator !== ";") break;
		const argv = argvWords(section.text, "shell");
		if (argv[0] !== "cd") break;
		const path = argv[1] === "--" ? 2 : 1;
		const target = argv.length === path + 1 ? shellDirectory(argv[path], current) : null;
		if (target === null) return { command: command.slice(section.next), cwd, unresolved: true };
		current = target;
		at = section.next;
	}
	return { command: at === 0 ? command : command.slice(at), cwd: current, unresolved: false };
}

const SHELL_PREFIXES = ["if", "then", "elif", "else", "while", "until", "do", "!", "time", "exec", "command", "nohup"];
const ENV_VALUES = ["--argv0", "--split-string", "--unset"];
const SUDO_VALUES = "--auth-type --chroot --close-from --command-timeout --group --host --other-user --prompt --role --type --user".split(" ");
const SHELLS = ["bash", "sh", "zsh", "dash", "ksh"];

function commandStart(argv: string[], i = 0): number {
	while (i < argv.length && (SHELL_PREFIXES.includes(argv[i]) || /^[A-Za-z_]\w*=/.test(argv[i]))) i++;
	return i;
}

function unwrapShellCommand(argv: string[], cwd: string | null, at = commandStart(argv)): [number, string | null] {
	for (; at < argv.length; at = commandStart(argv, at)) {
		const program = basename(argv[at]);
		if (program !== "env" && program !== "sudo") break;
		const env = program === "env";
		const dirFlag = env ? "C" : "D";
		let directory: string | undefined;
		for (at++; at < argv.length; at++) {
			const arg = argv[at];
			if (arg === "--") {
				at++;
				break;
			}
			if (arg === "-" && env) continue;
			if (!arg.startsWith("-") || arg === "-") break;
			if (arg.startsWith("--")) {
				const eq = arg.indexOf("=");
				const key = eq < 0 ? arg : arg.slice(0, eq);
				if (key === "--chdir") directory = eq < 0 ? argv[++at] : arg.slice(eq + 1);
				else if (eq < 0 && (env ? ENV_VALUES : SUDO_VALUES).includes(key)) at++;
			} else {
				const flag = arg.search(env ? /[aCSu]/ : /[aCDghpRrtTUu]/);
				if (flag < 0) continue;
				const value = flag + 1 === arg.length ? argv[++at] : arg.slice(flag + 1);
				if (arg[flag] === dirFlag) directory = value;
			}
		}
		if (directory !== undefined) cwd = shellDirectory(directory, cwd, "physical");
	}
	return [at, cwd];
}

function firstVcsInvocation(command: string, cwd: string): VcsInvocation | null {
	for (const section of shellSections(command)) {
		const argv = argvWords(section.text, "shell");
		const [at, scope] = unwrapShellCommand(argv, cwd);
		const invocation = readVcsArgv(at === 0 ? argv : argv.slice(at), scope);
		if (invocation !== null) return invocation;
	}
	return null;
}

function* legacyTargetDirectories(command: string, cwd: string | null, depth = 0): Generator<string> {
	if (depth > 8) return;
	if (cwd) yield cwd;
	const subshells: Array<string | null> = [];
	for (const { text, separator } of shellSections(command)) {
		const argv = argvWords(text, "shell");
		const [at, scope] = unwrapShellCommand(argv, cwd);
		const name = basename(argv[at] ?? "");
		if (name === "cd" && at === commandStart(argv)) {
			const operand = at + (argv[at + 1] === "--" ? 2 : 1);
			const dir = argv.length === operand + 1 ? shellDirectory(argv[operand], scope) : null;
			if (dir !== null) {
				yield dir;
				if (["&&", "||", ";", "\n"].includes(separator)) cwd = dir;
			}
		} else if (SHELLS.includes(name)) {
			const flag = argv.findIndex((arg, i) => i > at && /^-[^-]*c/.test(arg));
			if (flag >= 0 && flag + 1 < argv.length) yield* legacyTargetDirectories(argv[flag + 1], scope, depth + 1);
		} else {
			const target = readVcsArgv(at === 0 ? argv : argv.slice(at), scope)?.target;
			if (target && target !== cwd) yield target;
		}
		if (separator === "(") subshells.push(cwd);
		if (separator === ")" && subshells.length) cwd = subshells.pop() ?? null;
	}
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
	options: {
		stdin?: string;
		onLine?: (line: string) => void;
		signal?: AbortSignal;
		graceMs?: number;
		env?: Record<string, string>;
	} = {},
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
	const onAbort = () => {
		if (!options.graceMs) return killTree();
		const deadline = setTimeout(killTree, options.graceMs);
		void proc.exited.then(() => {
			clearTimeout(deadline);
			killTree();
		});
	};
	options.signal?.addEventListener("abort", onAbort, { once: true });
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
		options.signal?.removeEventListener("abort", onAbort);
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
		return { additionalContext: decision.reason };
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
	commandTargetCwd,
	engineVersion,
	leadingCommand,
	findGateRoot,
	firstVcsInvocation,
	hasGitMutation,
	hasDirectCommit,
	hasRawGitPush,
	hasPush,
	findJjRoot,
	hookDecision,
	legacyTargetDirectories,
	pathPolicyPayload,
	refreshReport,
	runCommand,
	SUBSTRATE_POLICY,
	toolPath,
};
export type { ApprovalContext, CommandResult, PolicyDecision, VcsInvocation };
