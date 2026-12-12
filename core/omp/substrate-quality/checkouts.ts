import { existsSync, readdirSync, readFileSync, realpathSync, statSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { findGateRoot, firstVcsInvocation, leadingCommand, toolPath } from "./policy";
import type { VcsInvocation } from "./policy";
import { engineStatus, kitV1, ledgerSession, sessionLedgerPrefix, withRootLock } from "./runtime";
import type { OwnershipStatus, SessionContext } from "./runtime";

type Ledger = {
	repoRoot?: string;
	ownedPaths?: string[];
	observed?: { fingerprint?: string };
	checkpointRed?: { id?: string };
};
type SessionCheckouts = { ledgers: Map<string, string>; lastWritten?: string; bound?: string };
type ToolInput = { toolName: string; input: object };
type FileTarget = { root: string; path: string };
type BashRoute = {
	sessionRoot: string | null;
	root: string | null;
	cwd: string;
	command: string;
	routed: boolean;
	invocation: VcsInvocation | null;
};
type CheckoutSelection = { root: string; status: OwnershipStatus | null; otherPending: string[] };

const sessions = new Map<string, SessionCheckouts>();
const bashRoutes = new WeakMap<object, BashRoute>();

function canonical(path: string): string {
	try {
		return realpathSync(path);
	} catch {
		return resolve(path);
	}
}

function checkoutRoot(cwd: string): string | null {
	const root = findGateRoot(cwd);
	if (root) return kitV1(root) ? canonical(root) : root;
	const resolved = canonical(cwd);
	const linked = resolved !== cwd ? findGateRoot(resolved) : null;
	return linked && kitV1(linked) ? canonical(linked) : null;
}

function gitDir(root: string): string | null {
	const path = join(root, ".git");
	if (!existsSync(path)) return null;
	if (statSync(path).isDirectory()) return path;
	const pointer = readFileSync(path, "utf8").trim();
	return pointer.startsWith("gitdir: ") ? resolve(root, pointer.slice("gitdir: ".length)) : null;
}

function metadataDir(root: string, shared = kitV1(root)): string | null {
	const jj = join(root, ".jj");
	if (!shared) {
		const git = gitDir(root);
		if (git) return git;
		const store = join(jj, "repo", "store", "git");
		for (const dir of [store, jj]) {
			if (existsSync(dir) && statSync(dir).isDirectory()) return dir;
		}
		return null;
	}
	for (let dir = root; ; dir = dirname(dir)) {
		const git = gitDir(dir);
		if (git) {
			const common = join(git, "commondir");
			return canonical(existsSync(common) ? resolve(git, readFileSync(common, "utf8").trim()) : git);
		}
		if (dirname(dir) === dir) break;
	}
	if (!existsSync(jj) || !statSync(jj).isDirectory()) return null;
	const repo = join(jj, "repo");
	if (existsSync(repo) && !statSync(repo).isDirectory()) {
		return canonical(dirname(resolve(jj, readFileSync(repo, "utf8").trim())));
	}
	return canonical(jj);
}

function sessionState(ctx: SessionContext): SessionCheckouts {
	const id = ctx.sessionManager.getSessionId();
	let state = sessions.get(id);
	if (!state) {
		state = { ledgers: new Map() };
		sessions.set(id, state);
	}
	return state;
}

function readLedger(path: string): Ledger | null {
	try {
		return JSON.parse(readFileSync(path, "utf8")) as Ledger | null;
	} catch {
		return null;
	}
}

function rememberCheckout(ctx: SessionContext, root: string, metadata?: string): string | undefined {
	const state = sessionState(ctx);
	const known = state.ledgers.get(root);
	if (known) return known;
	const shared = metadata ?? metadataDir(root, true);
	if (!shared) return;
	const session = ledgerSession(ctx, root);
	const dir = join(shared, "substrate", "agent-sessions");
	const checkoutDir = dirname(shared) === root ? dir : join(dir, session.slice(-16));
	const path = join(checkoutDir, `${session}.json`);
	state.ledgers.set(root, path);
	return path;
}

function restoreCheckouts(ctx: SessionContext, root: string): void {
	const metadata = metadataDir(root, true);
	if (!metadata) return;
	if (kitV1(root)) rememberCheckout(ctx, canonical(root), metadata);
	const dir = join(metadata, "substrate", "agent-sessions");
	if (!existsSync(dir)) return;
	const prefix = sessionLedgerPrefix(ctx);
	const state = sessionState(ctx);
	const visit = (folder: string, top: boolean) => {
		for (const entry of readdirSync(folder, { withFileTypes: true })) {
			if (top && entry.isDirectory() && /^[0-9a-f]{16}$/.test(entry.name)) {
				visit(join(folder, entry.name), false);
			} else if (entry.isFile() && entry.name.startsWith(prefix) && /^[0-9a-f]{16}\.json$/.test(entry.name.slice(prefix.length))) {
				const path = join(folder, entry.name);
				const saved = readLedger(path)?.repoRoot;
				if (saved && kitV1(saved)) state.ledgers.set(canonical(saved), path);
			}
		}
	};
	visit(dir, true);
}

function checkoutRoots(ctx: SessionContext, base: string | null): string[] {
	const roots = base ? [base] : [];
	const known = sessions.get(ctx.sessionManager.getSessionId())?.ledgers;
	if (!known) return roots;
	for (const root of known.keys()) {
		if (root !== base && kitV1(root)) roots.push(root);
	}
	return roots;
}

function markWritten(ctx: SessionContext, root: string): void {
	sessionState(ctx).lastWritten = root;
}

function bindCheckout(ctx: SessionContext, root: string): void {
	sessionState(ctx).bound = root;
	if (kitV1(root)) rememberCheckout(ctx, root);
}

function observedFingerprint(path: string | undefined): string | undefined {
	return path ? readLedger(path)?.observed?.fingerprint : undefined;
}

function checkoutForReceipt(ctx: SessionContext, roots: string[], receipt: string): string | null {
	for (const root of roots) {
		if (!kitV1(root)) continue;
		const path = rememberCheckout(ctx, root);
		if (path && readLedger(path)?.checkpointRed?.id === receipt) return root;
	}
	return null;
}

function mayNeedCheckoutRail(ctx: SessionContext, route: BashRoute): boolean {
	if (!route.root || route.invocation?.program !== "jj") return false;
	const metadata = metadataDir(route.root, true);
	if (!metadata) return false;
	const prefix = join(metadata, "substrate", "agent-sessions") + "/";
	for (const [root, path] of sessionState(ctx).ledgers) {
		if (root !== route.root && path.startsWith(prefix) && readLedger(path)?.ownedPaths?.length) return true;
	}
	return false;
}

function bashCheckout(event: { input: object }, cwd: string): BashRoute {
	const cached = bashRoutes.get(event);
	if (cached) return cached;
	const command = "command" in event.input ? String(event.input.command ?? "") : "";
	const sessionRoot = checkoutRoot(cwd);
	const leading = leadingCommand(command, cwd);
	const invocation = leading.unresolved ? null : firstVcsInvocation(leading.command, leading.cwd);
	const effectiveCwd = invocation ? invocation.cwd ?? cwd : leading.cwd;
	const target = effectiveCwd === cwd ? sessionRoot : checkoutRoot(effectiveCwd);
	const routed = target ? kitV1(target) : kitV1(sessionRoot);
	const route = routed
		? { sessionRoot, root: target, cwd: leading.cwd, command: leading.command, routed, invocation }
		: { sessionRoot, root: sessionRoot, cwd, command, routed, invocation };
	bashRoutes.set(event, route);
	return route;
}

function fileTargets(event: ToolInput, cwd: string): FileTarget[] {
	const primary = toolPath(event.input);
	const targets: FileTarget[] = [];
	const add = (path: string, extra: boolean) => {
		if (!path || (extra && /^[a-z][a-z0-9+.-]*:\/\//i.test(path))) return;
		const abs = resolve(cwd, path);
		const root = findGateRoot(dirname(abs));
		if (!root) return;
		const v1 = kitV1(root);
		if (extra && !v1) return;
		const resolved = v1 ? canonical(root) : root;
		const target = resolved === root ? abs : join(resolved, relative(root, abs));
		if (!targets.some((item) => item.path === target)) targets.push({ root: resolved, path: target });
	};
	add(primary, false);
	if (event.toolName === "edit" || event.toolName === "write") {
		const input = event.input;
		if ("file_path" in input && typeof input.file_path === "string" && input.file_path !== primary) add(input.file_path, true);
		if ("paths" in input && Array.isArray(input.paths)) {
			for (const path of input.paths) if (typeof path === "string") add(path, true);
		}
		const patch = "input" in input && typeof input.input === "string" ? input.input :
			"_input" in input && typeof input._input === "string" ? input._input : "";
		if (/^\*\*\* Begin Patch\r?\n/.test(patch)) {
			const headers = /^(?:\[([^\r\n#]+)#[0-9a-f]{4}\][ \t]*|[ \t]*(?:MV|\*\*\* (?:Add File|Update File|Delete File|Move to):)[ \t]+([^\r\n]+))\r?$/gim;
			for (const match of patch.matchAll(headers)) {
				const path = (match[1] ?? match[2]).trim().replace(/^(['"])(.*)\1$/, "$2");
				add(path, true);
			}
		}
	}
	return targets;
}

async function chooseCheckout(
	ctx: SessionContext,
	base: string,
	roots: string[],
	explicit?: string,
): Promise<CheckoutSelection | null> {
	if (!roots.some(kitV1)) return null;
	const statuses = await Promise.all(roots.map((root) =>
		withRootLock(root, async () => ({ root, status: await engineStatus(root, ledgerSession(ctx, root)) })),
	));
	const pending = statuses.filter(({ status }) => status?.pendingOwned.length);
	const state = sessionState(ctx);
	const fallback = state.bound && kitV1(state.bound) ? state.bound : base;
	const root = explicit ?? pending.find((item) => item.root === state.lastWritten)?.root ??
		(pending.length === 1 ? pending[0].root : fallback);
	return {
		root,
		status: statuses.find((item) => item.root === root)?.status ?? null,
		otherPending: pending.map((item) => item.root).filter((item) => item !== root).sort(),
	};
}

function checkpointCall(root: string, message: string): string {
	return `substrate_checkpoint(${JSON.stringify({ message, checkout: root })})`;
}

function bashPrefix(root: string): string {
	return `cd -- '${root.replace(/'/g, "'\\''")}' &&`;
}

export {
	bashCheckout,
	bashPrefix,
	bindCheckout,
	checkpointCall,
	checkoutForReceipt,
	checkoutRoot,
	checkoutRoots,
	chooseCheckout,
	fileTargets,
	markWritten,
	mayNeedCheckoutRail,
	metadataDir,
	observedFingerprint,
	rememberCheckout,
	restoreCheckouts,
};
export type { CheckoutSelection, ToolInput };
