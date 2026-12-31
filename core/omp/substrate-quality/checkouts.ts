import { existsSync, readdirSync, readFileSync, realpathSync, statSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, isAbsolute, join, resolve, win32 } from "node:path";
import { fileURLToPath } from "node:url";
import { findGateRoot, firstVcsInvocation, leadingCommand, physicalPath, toolPath } from "./policy";
import type { VcsInvocation } from "./policy";
import { engineStatus, gitDir, kitV1, ledgerSession, sessionLedgerPrefix, slopKitV1, taskSession, withRootLock } from "./runtime";
import type { OwnershipStatus, SessionContext, SlopKitMemo } from "./runtime";

type Ledger = {
	repoRoot?: string;
	ownedPaths?: string[];
	observed?: { fingerprint?: string };
	checkpointRed?: { id?: string };
};
type SessionCheckouts = { ledgers: Map<string, string>; lastWritten?: string; bound?: string };
type ToolInput = { toolName: string; input: object };
type FileTarget = { path: string; root: string; modern: boolean };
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
const writeTargets = new WeakMap<object, Promise<FileTarget[]>>();

function canonical(path: string, preserve = false): string {
	try {
		return preserve ? physicalPath(path) : realpathSync(path);
	} catch {
		return preserve ? path : resolve(path);
	}
}

function checkoutRoot(cwd: string): string | null {
	const root = findGateRoot(cwd);
	if (root) return kitV1(root) ? canonical(root) : root;
	const resolved = canonical(cwd);
	const linked = resolved !== cwd ? findGateRoot(resolved) : null;
	return linked && kitV1(linked) ? canonical(linked) : null;
}

async function slopCheckoutRoot(cwd: string, memo?: SlopKitMemo, follow = true): Promise<string | null> {
	for (let dir = isAbsolute(cwd) ? cwd : resolve(cwd); ; dir = dirname(dir)) {
		if (follow) dir = canonical(dir, true);
		const known = existsSync(join(dir, ".substrate", "VERSION"));
		if (known || existsSync(join(dir, ".git")) || existsSync(join(dir, ".jj"))) {
			if (await slopKitV1(dir, memo)) return dir;
			if (known) return null;
		}
		if (dirname(dir) === dir) return null;
	}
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

function sessionState(ctx: SessionContext, id = ctx.sessionManager.getSessionId()): SessionCheckouts {
	let state = sessions.get(id);
	if (!state) {
		const starter = taskSession(ctx);
		state = { ledgers: starter === id ? new Map() : sessionState(ctx, starter).ledgers };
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
	for (const root of sessionState(ctx).ledgers.keys()) {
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

const URI_LIKE_WRITE = /^[a-z][a-z0-9+.-]*:\//i;
const HIERARCHICAL_URI = /^[a-z][a-z0-9+.-]*:\/\//i;
const OMP_SCHEME = /^(?:skill|rule|memory|out|agent|history|session|proc|cfg|ssh|security|vault|issue|pr|mr|git|mcp|omp|help|attachment|conflict):\/\//i;
const OMP_LOCAL = /^local:\//i;
const NON_DRIVE_SCHEME = /^(?![a-z]:[/\\])[a-z][a-z0-9+.-]*:/i;
const HASHLINE_HEADER = /^\[(?:([\s\S]+)#[0-9a-f]{4}|([^#]+))\]$/i;
const HASHLINE_SECTION = /^\[(?:([\s\S]+)#[0-9a-f]{4}\p{White_Space}*|([\s\S]+))\]$/iu;
const HASHLINE_PREFIX = /^\*{0,3}\s*(?:(?:update|add|delete|move)[^a-z0-9]*(?:file|to)?[^a-z0-9]*:)?\s*\*{0,3}\s*/i;
const PATCH_FILE = /^\*\*\*[ \t]+(?:Add|Update|Delete|Edit)[ \t]+File:[ \t]*(.+)$/;

function registeredOperand(path: string): boolean {
	return OMP_SCHEME.test(path) || OMP_LOCAL.test(path) ||
		(!NON_DRIVE_SCHEME.test(path) && /[/\\]local:\/\/(?=[^/]|$)/i.test(path));
}

function toolOperand(toolName: string, path: string): string | null {
	return ompOperand(toolName === "write" ? unwrapped(path) : path);
}

function unwrapped(path: string): string {
	const header = HASHLINE_HEADER.exec(path.trimEnd());
	return header?.[1] ?? header?.[2] ?? path;
}

function ompOperand(path: string, write = true): string | null {
	if (write) {
		path = unwrapped(path);
		const raw = path.trim();
		if (URI_LIKE_WRITE.test(raw) && !win32.isAbsolute(raw) && !/^file:\/\//i.test(raw)) return null;
	}
	path = path.replace(/^:(?=[/\\~]|\.\.?[/\\]|[a-z]:)/i, "");
	if (path.startsWith("@")) {
		const withoutAt = path.slice(1);
		if (win32.isAbsolute(withoutAt) || withoutAt === "~" || withoutAt.startsWith("~/") || registeredOperand(withoutAt)) {
			path = withoutAt;
		}
	}
	path = path.replace(/[\u00a0\u2000-\u200a\u202f\u205f\u3000]/g, " ");
	if (/^file:\/\//i.test(path)) {
		try {
			path = fileURLToPath(path);
		} catch {
			return null;
		}
	} else if (registeredOperand(path) || !write && HIERARCHICAL_URI.test(path) && !win32.isAbsolute(path)) {
		return null;
	}
	if (path.startsWith("~")) {
		const home = homedir();
		path = path.startsWith("~/") || path.startsWith("~\\") ? home + path.slice(1) : join(home, path.slice(1));
	}
	if (process.env.WSL_DISTRO_NAME || process.env.WSL_INTEROP) {
		const drive = /^([a-z]):[/\\](.*)$/i.exec(win32.normalize(path.trim()));
		if (drive) return join("/mnt", drive[1].toLowerCase(), drive[2].replace(/\\/g, "/"));
	}
	return path;
}

function trimmed(text: string): string {
	return text.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, "");
}

function patchPath(raw: string): string {
	const path = trimmed(raw);
	return path.replace(/^(['"])([\s\S]*)\1$/, "$2");
}

function sloppyPaths(rows: string[]): string[] {
	const paths: string[] = [];
	for (const row of rows) {
		if (row === "@@:end") break;
		if (!row.startsWith("@@:open ")) continue;
		let path = trimmed(row.slice(8));
		if (path.startsWith('"')) {
			try {
				path = JSON.parse(path);
			} catch {
				continue;
			}
		}
		if (path) paths.push(path);
	}
	return paths;
}

function freeformPaths(patch: string): string[] {
	const rows = patch.replace(/^\uFEFF/, "").replace(/\r\n/g, "\n").split("\n");
	const first = rows.find((row) => trimmed(row) !== "") ?? "";
	if (/^@@:(?:begin$|open )/.test(first)) return sloppyPaths(rows);
	const paths: string[] = [];
	let fenced = false;
	let dialect: "magic" | "patch" | "hashline" | undefined;
	for (const row of rows) {
		const line = row.trim();
		if (!dialect) {
			if (!trimmed(line) || /^\*\*\*[ \t]+Begin Patch$/.test(line)) continue;
			if (row.startsWith("# ")) dialect = "magic";
			else if (HASHLINE_SECTION.test(trimmed(row))) dialect = "hashline";
			else if (PATCH_FILE.test(line)) dialect = "patch";
			else break;
		}
		let path: string | undefined;
		switch (dialect) {
			case "magic":
				if (!fenced) path = /^# +(\S.*?)\s*$/.exec(row)?.[1];
				if (/^\s*```/.test(row)) fenced = !fenced;
				break;
			case "patch":
				path = PATCH_FILE.exec(line)?.[1] ?? /^\*\*\*[ \t]+Move[ \t]+to:[ \t]*([\s\S]+)$/.exec(row.trimStart())?.[1];
				break;
			case "hashline": {
				const directive = trimmed(row);
				const header = HASHLINE_SECTION.exec(directive);
				const move = /^MV(?=[\p{White_Space}:])([\s\S]+)$/u.exec(directive)?.[1];
				const file = header?.[1] ?? header?.[2];
				path = file ? patchPath(file).replace(HASHLINE_PREFIX, "") : move && patchPath(move);
				break;
			}
		}
		if (path) paths.push(path);
	}
	return paths;
}

function fileTargets(event: ToolInput, cwd: string): Promise<FileTarget[]> {
	const cached = writeTargets.get(event);
	if (cached) return cached;
	const targets = resolveFileTargets(event, cwd);
	writeTargets.set(event, targets);
	return targets;
}

async function resolveFileTargets(event: ToolInput, cwd: string): Promise<FileTarget[]> {
	const primary = toolPath(event.input);
	const writes = event.toolName === "edit" || event.toolName === "write" || event.toolName === "apply_patch";
	const targets: FileTarget[] = [];
	const memo: SlopKitMemo = new Map();
	let session: Promise<string | null> | undefined;
	const add = async (raw: string, extra: boolean) => {
		if (!raw) return;
		const normalized = writes ? toolOperand(event.toolName, raw) : raw;
		if (normalized) {
			const path = writes && isAbsolute(normalized) ? normalized : resolve(cwd, normalized);
			const parent = dirname(path);
			let root = writes ? await slopCheckoutRoot(parent, memo) : findGateRoot(parent);
			if (writes && !root) {
				const lexical = findGateRoot(parent);
				if (lexical) {
					if (await slopKitV1(lexical, memo)) root = canonical(lexical);
					else if (normalized !== raw && await (session ??= slopCheckoutRoot(cwd, memo))) {
						if (!targets.some((item) => item.path === path)) targets.push({ path, root: lexical, modern: false });
						return;
					}
				} else {
					root = await slopCheckoutRoot(parent, memo, false) ?? await (session ??= slopCheckoutRoot(cwd, memo));
				}
			}
			if (root && (writes || kitV1(root))) {
				if (!targets.some((item) => item.path === path)) targets.push({ path, root: canonical(root), modern: true });
				return;
			}
		}
		if (extra) return;
		const abs = resolve(cwd, raw);
		const root = findGateRoot(dirname(abs));
		if (root && !kitV1(root) && (normalized !== null || !await slopKitV1(root, memo))) {
			targets.push({ root, path: abs, modern: false });
		}
	};
	await add(primary, false);
	if (writes) {
		const input = event.input;
		if ("file_path" in input && typeof input.file_path === "string" && input.file_path !== primary) await add(input.file_path, true);
		if ("paths" in input && Array.isArray(input.paths)) {
			for (const path of input.paths) if (typeof path === "string") await add(path, true);
		}
		if ("edits" in input && Array.isArray(input.edits)) {
			for (const edit of input.edits) if (edit && typeof edit.rename === "string") await add(edit.rename, true);
		}
		const patch = "input" in input && typeof input.input === "string" ? input.input :
			"_input" in input && typeof input._input === "string" ? input._input : "";
		if (patch) for (const path of freeformPaths(patch)) await add(path, true);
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
	ompOperand,
	fileTargets,
	markWritten,
	metadataDir,
	observedFingerprint,
	rememberCheckout,
	restoreCheckouts,
	slopCheckoutRoot,
	toolOperand,
};
export type { CheckoutSelection, ToolInput };
