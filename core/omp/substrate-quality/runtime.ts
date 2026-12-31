// Ownership-tracking policy lives in the Go engine (internal/lifecycle); this
// module is the omp shim that feeds tool events to the engine and reads
// ownership back. The per-file sha256 / fingerprint / reconcile / rebaseline
// state machine that previously lived here was a parallel implementation of
// internal/lifecycle and is deleted — one home for policy (issue #12 rc #3).
import { createHash } from "node:crypto";
import { existsSync, readFileSync, realpathSync, statSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { engineVersion, runCommand, toolPath } from "./policy";

const TRACKING_READ_ONLY_TOOLS: Record<string, true> = {
	read: true,
	grep: true,
	glob: true,
	todo: true,
	hub: true,
	ask: true,
	web_search: true,
};
const TRACKING_LSP_READ_ONLY_ACTIONS: Record<string, true> = {
	diagnostics: true,
	definition: true,
	type_definition: true,
	implementation: true,
	references: true,
	hover: true,
	symbols: true,
	status: true,
	capabilities: true,
};

function isReadOnlyTool(toolName: string, input: object): boolean {
	if (TRACKING_READ_ONLY_TOOLS[toolName]) return true;
	const path = toolPath(input);
	if (/^[a-z][a-z0-9+.-]+:\/\//i.test(path) && !/^(?:file|conflict):\/\//i.test(path)) return true;
	if (toolName !== "lsp" || !("action" in input)) return false;
	return Boolean(TRACKING_LSP_READ_ONLY_ACTIONS[String(input.action ?? "")]);
}


function runtimeStatePath(root: string): string | null {
	if (!process.env.HOME) return null;
	const hash = createHash("sha256").update(resolve(root)).digest("hex").slice(0, 16);
	return join(process.env.HOME, ".omp", "run", "substrate-quality", `${hash}.json`);
}

function readRuntimeState(root: string): Record<string, unknown> {
	const path = runtimeStatePath(root);
	if (!path) return {};
	try {
		const value: unknown = JSON.parse(readFileSync(path, "utf8"));
		return value && typeof value === "object" ? (value as Record<string, unknown>) : {};
	} catch {
		return {};
	}
}

type SessionManager = { getSessionId(): string; getSessionFile?(): string | undefined };
type SessionContext = { cwd: string; sessionManager: SessionManager };

const transcriptSessions = new Map<string, string>();

function transcriptSession(path: string): string {
	let session = transcriptSessions.get(path);
	if (session === undefined) {
		session = /_([0-9a-f]{8}-[0-9a-f-]{27})\.jsonl$/.exec(path)?.[1] ??
			/^\{"type":"session"[^\n]*?"id":"([^"]+)"/m.exec(readFileSync(path, "utf8"))?.[1] ?? "";
		transcriptSessions.set(path, session);
	}
	return session;
}

function taskSession({ sessionManager }: Pick<SessionContext, "sessionManager">): string {
	let starter: string | undefined;
	for (let folder = dirname(sessionManager.getSessionFile?.() ?? "/"); existsSync(`${folder}.jsonl`); folder = dirname(folder)) {
		starter = `${folder}.jsonl`;
	}
	return (starter && transcriptSession(starter)) || sessionManager.getSessionId();
}

function isSubagent(ctx: Pick<SessionContext, "sessionManager">): boolean {
	return taskSession(ctx) !== ctx.sessionManager.getSessionId();
}

function sessionLedgerPrefix(ctx: Pick<SessionContext, "sessionManager">): string {
	const session = taskSession(ctx).replace(/[^A-Za-z0-9._-]/g, "-");
	return `substrate-omp-${session}-`;
}

function ledgerSession(ctx: Pick<SessionContext, "sessionManager">, root: string): string {
	const checkout = createHash("sha256").update(realpathSync(root)).digest("hex").slice(0, 16);
	return sessionLedgerPrefix(ctx) + checkout;
}

const V1_VERSION = /^0*[1-9][0-9]*(?:\.|$)/;

function kitV1(root: string | null): boolean {
	return root !== null && V1_VERSION.test(engineVersion(root));
}

type SlopKitMemo = Map<string, Promise<boolean>>;

const slopKits = new Map<string, { stamp: string; modern: Promise<boolean> }>();

function readText(path: string): string | undefined {
	try {
		return readFileSync(path, "utf8").trim();
	} catch {
		return;
	}
}

function gitDir(root: string): string | null {
	const path = join(root, ".git");
	const info = statSync(path, { throwIfNoEntry: false });
	if (!info) return null;
	if (info.isDirectory()) return path;
	const pointer = readText(path);
	return pointer?.startsWith("gitdir: ") ? resolve(root, pointer.slice("gitdir: ".length)) : null;
}

function fileStamp(path: string): string {
	const info = statSync(path, { bigint: true, throwIfNoEntry: false });
	return info ? `${info.ino}:${info.mtimeNs}:${info.ctimeNs}` : "";
}

function gitHeadStamp(git: string): string {
	const common = resolve(git, readText(join(git, "commondir")) || ".");
	const table = fileStamp(join(common, "reftable", "tables.list"));
	let head = readText(join(git, "HEAD"));
	let stamp = `${git}\0${common}\0${table}\0${head}`;
	for (let hops = 0; hops < 5 && head?.startsWith("ref: "); hops++) {
		const ref = head.slice(5);
		const dir = /^refs\/(?:bisect|rewritten|worktree)\//.test(ref) ? git : common;
		head = readText(join(dir, ref));
		stamp += `\0${head}`;
		if (!head) return stamp + "\0" + fileStamp(join(common, "packed-refs"));
	}
	return stamp;
}

async function committedOrWorkingKitV1(root: string): Promise<boolean> {
	if (kitV1(root)) return true;
	const jjDir = join(root, ".jj");
	const jj = existsSync(jjDir) && Bun.which("jj", { PATH: process.env.PATH ?? "", cwd: root });
	const git = jj ? null : gitDir(root);
	if (!jj && !git) return false;
	let revision: string;
	if (git) {
		revision = `git\0${gitHeadStamp(git)}`;
	} else {
		const repo = resolve(jjDir, readText(join(jjDir, "repo")) || "repo");
		revision = `jj\0${repo}\0${fileStamp(join(repo, "op_heads", "heads"))}\0${fileStamp(join(jjDir, "working_copy", "checkout"))}`;
	}
	const stamp = `${fileStamp(join(root, ".substrate", "VERSION"))}\0${revision}`;
	const cached = slopKits.get(root);
	if (cached?.stamp === stamp) return cached.modern;
	const modern = (async () => {
		const signal = AbortSignal.timeout(handlerBudgetMs());
		if (jj) {
			const args = [jj, "--ignore-working-copy", "--no-pager"];
			const parent = await runCommand(root, [...args, "log", "-r", "@", "--no-graph", "-T", "parents.first().commit_id()"], { signal });
			if (parent.exitCode !== 0 || !parent.stdout.trim()) return false;
			const version = await runCommand(root, [...args, "file", "show", "-r", parent.stdout.trim(), ".substrate/VERSION"], { signal });
			return version.exitCode === 0 && V1_VERSION.test(version.stdout.trim());
		}
		const command = Bun.which("git", { PATH: process.env.PATH ?? "", cwd: root });
		if (!command) return false;
		const version = await runCommand(root, [command, "cat-file", "blob", "HEAD:.substrate/VERSION"], { signal });
		return version.exitCode === 0 && V1_VERSION.test(version.stdout.trim());
	})().catch(() => {
		if (slopKits.get(root)?.stamp === stamp) slopKits.delete(root);
		return false;
	});
	slopKits.set(root, { stamp, modern });
	return modern;
}

function slopKitV1(root: string, memo?: SlopKitMemo): Promise<boolean> {
	const cached = memo?.get(root);
	if (cached) return cached;
	const modern = committedOrWorkingKitV1(root);
	memo?.set(root, modern);
	return modern;
}

function engineHookEnv(root: string, modern = kitV1(root)): Record<string, string> | undefined {
	return modern ? { REPO_ROOT: root, SUBSTRATE_DIR: join(root, ".substrate") } : undefined;
}

const startedLedgers = new Set<string>();

function engineBaseCmd(root: string): string[] {
	const fromEnv = process.env.SUBSTRATE_ENGINE_BIN;
	if (fromEnv && existsSync(fromEnv)) return [fromEnv];
	const local = join(root, "build", "substrate-engine");
	if (existsSync(local)) return [local];
	return ["substrate-engine"];
}

// Ensure the engine ledger exists for this session (start creates it; observe
// requires it). Idempotent: if status answers, the ledger is already live.
async function engineEnsureStarted(root: string, session: string, cwd?: string, modern?: boolean): Promise<void> {
	const key = `${root}\0${session}`;
	if (startedLedgers.has(key)) return;
	const env = engineHookEnv(root, modern);
	const status = await runCommand(root, [...engineBaseCmd(root), "hook", "agent-lifecycle", "status", session], { env });
	if (status.exitCode !== 0) {
		await runCommand(root, [...engineBaseCmd(root), "hook", "agent-lifecycle", "start"], {
			env,
			stdin: JSON.stringify({ session_id: session, cwd: env ? cwd : undefined }),
		});
	}
	startedLedgers.add(key);
}

type ToolPhase = { event: "PreToolUse" | "PostToolUse"; toolUseId: string; paths?: string[] };

async function engineObserve(root: string, session: string, phase?: ToolPhase, cwd?: string, modern?: boolean): Promise<void> {
	const env = engineHookEnv(root, modern);
	await runCommand(root, [...engineBaseCmd(root), "hook", "agent-lifecycle", "observe"], {
		env,
		stdin: JSON.stringify({
			session_id: session,
			hook_event_name: phase?.event,
			tool_use_id: phase?.toolUseId,
			tool_input: phase?.paths ? { paths: phase.paths } : undefined,
			cwd: env ? cwd : undefined,
		}),
	});
}

type OwnershipStatus = {
	ownedPaths: string[];
	dirtyPaths: string[];
	pendingOwned: string[];
	contestedPaths?: string[];
	blockedOutcomePending?: boolean;
	trackingError: string | null;
	driftNotice: string | null;
	revision: string;
	fingerprint: string;
	stale: boolean;
	error: string | null;
};

async function engineStatus(root: string, session: string): Promise<OwnershipStatus | null> {
	const result = await runCommand(root, [...engineBaseCmd(root), "hook", "agent-lifecycle", "status", session], {
		env: engineHookEnv(root),
	});
	if (result.exitCode !== 0) return null;
	try {
		return JSON.parse(result.stdout.trim()) as OwnershipStatus;
	} catch {
		return null;
	}
}

// spawnSync made every handler an implicit critical section; async spawns end that.
// Omp drops any handler running past 30s, so transaction subprocesses are always
// awaited outside the lock, and withRootLock is never nested. gate:allow-comment
const rootLocks = new Map<string, Promise<unknown>>();

function withRootLock<T>(root: string, run: () => Promise<T>): Promise<T> {
	const queued = (rootLocks.get(root) ?? Promise.resolve()).then(run);
	rootLocks.set(
		root,
		queued.then(
			() => undefined,
			() => undefined,
		),
	);
	return queued;
}

const HANDLER_BUDGET_MS = 20_000;

function handlerBudgetMs(): number {
	const requested = Number(process.env.SUBSTRATE_OMP_HANDLER_BUDGET_MS);
	return requested > 0 && requested < HANDLER_BUDGET_MS ? requested : HANDLER_BUDGET_MS;
}

type Settled<T> = { settled: true; value: T } | { settled: false };

async function settleWithin<T>(work: Promise<T>, ms: number, signal?: AbortSignal): Promise<Settled<T>> {
	const outcome = work.then((value): Settled<T> => ({ settled: true, value }));
	outcome.catch(() => undefined);
	const expiry = Promise.withResolvers<Settled<T>>();
	const expire = () => expiry.resolve({ settled: false });
	const timer = setTimeout(expire, ms);
	signal?.addEventListener("abort", expire, { once: true });
	if (signal?.aborted) expire();
	try {
		return await Promise.race([outcome, expiry.promise]);
	} finally {
		clearTimeout(timer);
		signal?.removeEventListener("abort", expire);
	}
}

function observeToolPhase(root: string, session: string, phase?: ToolPhase, cwd?: string, modern?: boolean): Promise<void> {
	return withRootLock(root, async () => {
		await engineEnsureStarted(root, session, cwd, modern);
		await engineObserve(root, session, phase, cwd, modern);
	});
}

const stopWork = new Map<string, Promise<void>>();

function trackStop<T>(root: string, run: () => Promise<T>): Promise<T> {
	const work = (stopWork.get(root) ?? Promise.resolve()).then(run);
	const settled = work.then(
		() => undefined,
		() => undefined,
	);
	stopWork.set(root, settled);
	void settled.then(() => {
		if (stopWork.get(root) === settled) stopWork.delete(root);
	});
	return work;
}

function stopInFlight(root: string): Promise<void> | undefined {
	return stopWork.get(root);
}

export {
	engineBaseCmd,
	engineEnsureStarted,
	engineHookEnv,
	engineObserve,
	engineStatus,
	gitDir,
	handlerBudgetMs,
	isReadOnlyTool,
	isSubagent,
	kitV1,
	ledgerSession,
	observeToolPhase,
	readRuntimeState,
	runtimeStatePath,
	sessionLedgerPrefix,
	settleWithin,
	slopKitV1,
	stopInFlight,
	taskSession,
	trackStop,
	withRootLock,
};
export type { OwnershipStatus, SessionContext, SlopKitMemo };
