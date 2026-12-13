// Ownership-tracking policy lives in the Go engine (internal/lifecycle); this
// module is the omp shim that feeds tool events to the engine and reads
// ownership back. The per-file sha256 / fingerprint / reconcile / rebaseline
// state machine that previously lived here was a parallel implementation of
// internal/lifecycle and is deleted — one home for policy (issue #12 rc #3).
import { createHash } from "node:crypto";
import { existsSync, readFileSync, realpathSync } from "node:fs";
import { join, resolve } from "node:path";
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
	if (/^[a-z][a-z0-9+.-]+:\/\//i.test(path) && !/^file:\/\//i.test(path)) return true;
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

type SessionContext = { cwd: string; sessionManager: { getSessionId(): string } };

function sessionLedgerPrefix(ctx: Pick<SessionContext, "sessionManager">): string {
	const session = ctx.sessionManager.getSessionId().replace(/[^A-Za-z0-9._-]/g, "-");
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

function slopKitV1(root: string): boolean {
	if (kitV1(root)) return true;
	const run = (args: string[]) => Bun.spawnSync(args, { cwd: root, stdin: "ignore", stdout: "pipe", stderr: "pipe" });
	if (existsSync(join(root, ".jj")) && Bun.which("jj", { PATH: process.env.PATH ?? "", cwd: root })) {
		const args = ["jj", "--ignore-working-copy", "--no-pager"];
		const parent = run([...args, "log", "-r", "@", "--no-graph", "-T", "parents.first().commit_id()"]);
		if (parent.exitCode !== 0 || parent.stdout.length === 0) return false;
		const version = run([...args, "file", "show", "-r", parent.stdout.toString().trim(), ".substrate/VERSION"]);
		return version.exitCode === 0 && V1_VERSION.test(version.stdout.toString().trim());
	}
	if (!existsSync(join(root, ".git")) || !Bun.which("git", { PATH: process.env.PATH ?? "", cwd: root })) return false;
	const version = run(["git", "cat-file", "blob", "HEAD:.substrate/VERSION"]);
	return version.exitCode === 0 && V1_VERSION.test(version.stdout.toString().trim());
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
async function engineEnsureStarted(root: string, session: string, cwd?: string): Promise<void> {
	const key = `${root}\0${session}`;
	if (startedLedgers.has(key)) return;
	const env = engineHookEnv(root);
	const status = await runCommand(root, [...engineBaseCmd(root), "hook", "agent-lifecycle", "status", session], { env });
	if (status.exitCode !== 0) {
		await runCommand(root, [...engineBaseCmd(root), "hook", "agent-lifecycle", "start"], {
			env,
			stdin: JSON.stringify({ session_id: session, cwd: env ? cwd : undefined }),
		});
	}
	startedLedgers.add(key);
}

type ToolPhase = { event: "PreToolUse" | "PostToolUse"; toolUseId: string };

async function engineObserve(root: string, session: string, phase?: ToolPhase, cwd?: string): Promise<void> {
	const env = engineHookEnv(root);
	await runCommand(root, [...engineBaseCmd(root), "hook", "agent-lifecycle", "observe"], {
		env,
		stdin: JSON.stringify({ session_id: session, hook_event_name: phase?.event, tool_use_id: phase?.toolUseId, cwd: env ? cwd : undefined }),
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

function observeToolPhase(root: string, session: string, phase?: ToolPhase, cwd?: string): Promise<void> {
	return withRootLock(root, async () => {
		await engineEnsureStarted(root, session, cwd);
		await engineObserve(root, session, phase, cwd);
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
	handlerBudgetMs,
	isReadOnlyTool,
	kitV1,
	ledgerSession,
	observeToolPhase,
	readRuntimeState,
	runtimeStatePath,
	sessionLedgerPrefix,
	settleWithin,
	slopKitV1,
	stopInFlight,
	trackStop,
	withRootLock,
};
export type { OwnershipStatus, SessionContext };
