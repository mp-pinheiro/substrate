// User-scoped OMP enforcement installed by `substrate bootstrap`. Repository
// behavior comes from the target repo's vendored scripts and substrate.json.
import { existsSync, realpathSync } from "node:fs";
import { dirname, isAbsolute, join, resolve } from "node:path";
import type { ExtensionAPI } from "@oh-my-pi/pi-coding-agent";
import {
	bashCheckout,
	bashPrefix,
	checkpointCall,
	checkoutRoot,
	checkoutRoots,
	chooseCheckout,
	fileTargets,
	markWritten,
	observedFingerprint,
	rememberCheckout,
	toolOperand,
} from "./substrate-quality/checkouts";
import type { ToolInput } from "./substrate-quality/checkouts";
import { initializeRuntime, writeRuntimeState } from "./substrate-quality/identity";
import { registerBlockedTool, registerSessionLifecycle } from "./substrate-quality/lifecycle";
import {
	applyPolicyDecision,
	commandTargetCwd,
	hasDirectCommit,
	hasGitMutation,
	hasRawGitPush,
	hasPush,
	findGateRoot,
	findJjRoot,
	hookDecision,
	legacyTargetDirectories,
	pathPolicyPayload,
	runCommand,
	SUBSTRATE_POLICY,
	toolPath,
} from "./substrate-quality/policy";
import type { PolicyDecision } from "./substrate-quality/policy";
import { registerReadNote } from "./substrate-quality/read-note";
import { registerRestructureTool } from "./substrate-quality/restructure";
import {
	engineBaseCmd,
	engineEnsureStarted,
	engineHookEnv,
	engineObserve,
	engineStatus,
	handlerBudgetMs,
	isReadOnlyTool,
	isSubagent,
	kitV1,
	ledgerSession,
	observeToolPhase,
	sessionLedgerPrefix,
	settleWithin,
	slopKitV1,
	stopInFlight,
	withRootLock,
} from "./substrate-quality/runtime";
import type { SessionContext } from "./substrate-quality/runtime";
import {
	blockedToolResult,
	confirmRegressionAcceptance,
	parseRegressionAcceptance,
	registerGateTool,
	registerWorkspaceTool,
	runCheckpointTransaction,
	runUpdateTransaction,
} from "./substrate-quality/transactions";

const GATE_TOOLS: Record<string, true> = {
	substrate_checkpoint: true,
	substrate_restructure: true,
	substrate_update: true,
	substrate_blocked: true,
	substrate_workspace: true,
};
const DIRECT_COMMIT = "BLOCKED: use the substrate_checkpoint tool after direct verification. It enforces ownership, runs the gate, tightens the baseline, and commits locally. A commit in a repository outside Substrate runs normally when the command names it with git -C <path>.";

type ScanTarget = { root: string; primary: boolean; paths?: string[]; modern?: boolean };
type ToolObservation = ScanTarget & { ledger?: string; before?: string; changed?: boolean };
const bashRoutes = new WeakMap<object, string[] | null>();
const modernBash = new WeakSet<object>();
const bashCapabilities = new Map<string, Promise<boolean>>();
const pinnedBashCapabilities = new Map<string, Promise<boolean>>();

function blockedBash(reason: string): { block: true; reason: string } {
	return { block: true, reason };
}

function runBashHook(cwd: string, engine: string, args: string[], stdin: string) {
	return runCommand(cwd, [engine, "hook", ...args], { env: { PATH: process.env.PATH ?? "" }, stdin });
}

async function advertisedBashPolicy(cwd: string, engine: string): Promise<boolean> {
	let supported = bashCapabilities.get(engine);
	if (!supported) {
		supported = runCommand(cwd, [engine, "capabilities"]).then((result) => {
			if (result.exitCode !== 0) {
				throw new Error(result.stderr.trim() || `Substrate capability check exited ${result.exitCode}`);
			}
			return result.stdout.split(/\r?\n/).includes("hook.bash-policy");
		});
		bashCapabilities.set(engine, supported);
		supported.catch(() => bashCapabilities.delete(engine));
	}
	return supported;
}

function pathBashEngine(cwd: string): string | null {
	return Bun.which("substrate-engine", { PATH: process.env.PATH ?? "", cwd });
}

async function bashPolicyEngine(cwd: string): Promise<string | null> {
	const engine = pathBashEngine(cwd);
	if (!engine) return null;
	if (await advertisedBashPolicy(cwd, engine)) return engine;

	const session = checkoutRoot(cwd);
	if (!session || !await slopKitV1(session)) return null;
	const root = realpathSync(session);

	const key = `${engine}\0${root}`;
	let pinned = pinnedBashCapabilities.get(key);
	if (!pinned) {
		pinned = runBashHook(cwd, engine, ["bash-policy", "--targets"],
			JSON.stringify({ tool_name: "Bash", cwd, tool_input: { command: "pwd" } })).then((result) => {
			if (result.exitCode !== 0) return false;
			const roots: unknown = JSON.parse(result.stdout);
			return Array.isArray(roots) && roots.includes(root);
		});
		pinnedBashCapabilities.set(key, pinned);
		pinned.catch(() => pinnedBashCapabilities.delete(key));
	}
	return await pinned ? engine : null;
}

function legacyJjBlock(command: string, cwd: string) {
	if (hasGitMutation(command, cwd)) {
		return blockedBash("BLOCKED: this repo is jj-managed, so VCS changes go through substrate_checkpoint after direct verification (see docs/jj-workflow.md). Git aimed at another repository runs normally when the command names it with git -C <path>.");
	}
	if (hasRawGitPush(command, cwd) && !/(--tags|\sv\d)/.test(command)) {
		return blockedBash("BLOCKED: use 'jj git push', not 'git push', in this jj-managed repo (release tags are the exception: 'git push origin vX.Y.Z'). See docs/jj-workflow.md.");
	}
}

function legacyPush(command: string): boolean {
	return hasPush(command) && !/\s-R\s/.test(command);
}

async function legacyPushBlock(root: string) {
	const result = await runCommand(root, [".substrate/push-gate.sh"]);
	if (result.exitCode === 0) return;
	const report = [result.stdout, result.stderr].join("\n").trim().split("\n").slice(-25).join("\n");
	return blockedBash(`blocked: push guard rejected this state\n${report}`);
}

async function legacySessionBash(cwd: string, engine: string, stdin: string) {
	let chosen: PolicyDecision | undefined;
	for (const hook of ["protect-command", "enforce-jj", "enforce-conventional-commits", "gate-before-push"]) {
		const result = await runBashHook(cwd, engine, [hook], stdin);
		const decision = hookDecision(result, "BLOCKED: Bash governance guard failed");
		if (decision.level === "block") return decision;
		if (decision.level === "ask" || (decision.level === "warn" && !chosen)) chosen = decision;
	}
	return chosen;
}

async function legacyTouchesModern(event: ToolInput, cwd: string, session: string | null): Promise<boolean> {
	if (session && await slopKitV1(session)) return true;
	const checked = new Set([session]);
	const input = event.input as { cwd?: unknown; command?: unknown };
	const shellCwd = typeof input.cwd === "string" ? resolve(cwd, input.cwd) : cwd;
	for (const target of legacyTargetDirectories(String(input.command ?? ""), shellCwd)) {
		const root = findGateRoot(target);
		if (!root || checked.has(root)) continue;
		checked.add(root);
		if (await slopKitV1(root)) return true;
	}
	return false;
}

async function trackingTargets(event: ToolInput, ctx: SessionContext): Promise<ScanTarget[]> {
	if (GATE_TOOLS[event.toolName] || isReadOnlyTool(event.toolName, event.input)) return [];
	if (event.toolName === "bash") {
		let roots = bashRoutes.get(event);
		if (roots === undefined) {
			const engine = await bashPolicyEngine(ctx.cwd);
			roots = null;
			if (engine) {
				const route = await runBashHook(ctx.cwd, engine, ["bash-policy", "--targets"],
					JSON.stringify({ tool_name: "Bash", cwd: ctx.cwd, tool_input: event.input }));
				if (route.exitCode === 0) roots = JSON.parse(route.stdout) as string[];
				else if (route.exitCode !== 3) throw new Error(route.stderr.trim() || `Substrate Bash routing exited ${route.exitCode}`);
			}
			bashRoutes.set(event, roots);
		}
		if (roots !== null) return roots.map((root) => ({ root, primary: true, modern: true }));
		const { root, sessionRoot } = bashCheckout(event, ctx.cwd);
		if (pathBashEngine(ctx.cwd) && !await bashPolicyEngine(ctx.cwd) && await legacyTouchesModern(event, ctx.cwd, sessionRoot)) {
			return sessionRoot ? [{ root: sessionRoot, primary: true }] : [];
		}
		return checkoutRoots(ctx, root).map((checkout) => ({ root: checkout, primary: checkout === root }));
	}
	const pathsByRoot = new Map<string, ScanTarget & { paths: string[] }>();
	for (const { root, path, modern } of await fileTargets(event, ctx.cwd)) {
		if (!modern && /^file:\/\//i.test(toolPath(event.input))) continue;
		const target = pathsByRoot.get(root);
		if (target) target.paths.push(path);
		else pathsByRoot.set(root, { root, paths: [path], primary: true, modern });
	}
	if (pathsByRoot.size > 0) return [...pathsByRoot.values()];
	const operand = toolPath(event.input);
	if (operand && !/^conflict:\/\//i.test(operand)) return [];
	for (const path of "paths" in event.input && Array.isArray(event.input.paths) ? event.input.paths : []) {
		const root = checkoutRoot(dirname(resolve(ctx.cwd, `${String(path).split(/[*?[{]/, 1)[0]}x`)));
		if (root && kitV1(root)) rememberCheckout(ctx, root);
	}
	const session = checkoutRoot(ctx.cwd);
	return checkoutRoots(ctx, session).map((root) => ({ root, primary: root === session }));
}

export default function substrateQuality(pi: ExtensionAPI): void {
	if (!initializeRuntime(pi)) return;

	const checkpointParameters = pi.typebox.Type.Object(
		{
			message: pi.typebox.Type.String({
				description: "Conventional Commit message: type(scope): subject",
			}),
			checkout: pi.typebox.Type.Optional(
				pi.typebox.Type.String({ description: "Path to a 1.x checkout root, absolute or relative to the session. Omit to checkpoint the most recently written checkout with pending owned work." }),
			),
			acceptRegression: pi.typebox.Type.Optional(
				pi.typebox.Type.Array(pi.typebox.Type.String(), {
					description:
						"Ratcheted metric keys whose regression the user reviewed and accepted. Omit unless the gate reported that exact key regressed.",
				}),
			),
			acceptRegressionReason: pi.typebox.Type.Optional(
				pi.typebox.Type.String({
					description:
						"Why the ceiling must move, >=20 chars, no ; & | < > $ ` or newline. Required whenever acceptRegression is set; it is committed to substrate-baseline.json and reviewed in the diff. State the cheaper alternative you rejected and why.",
				}),
			),
		},
		{ additionalProperties: false },
	);
	// mirrors: enforce-conventional-commits.sh
	registerGateTool(
		pi,
		{
			name: "substrate_checkpoint",
			label: "Substrate checkpoint",
			description:
				"After direct verification, gate the exact agent-owned working paths, tighten improved metrics, and create a local commit. Pass acceptRegression only for a metric regression the user reviewed; it requires acceptRegressionReason. Never pushes.",
			parameters: checkpointParameters,
			blockedPrefix: "checkpoint",
			checkouts: "explicit",
		},
		async (root, session, params, io) => {
			if (
				!params ||
				typeof params !== "object" ||
				!("message" in params) ||
				typeof params.message !== "string"
			) {
				return blockedToolResult("checkpoint blocked: message must be a string");
			}
			const message = params.message;
			const acceptance = parseRegressionAcceptance(params as Record<string, unknown>, "checkpoint");
			if ("content" in acceptance) return acceptance;
			const declined = await confirmRegressionAcceptance(io, acceptance, "This checkpoint");
			if (declined) return declined;
			const status = io.selection ? io.selection.status : await withRootLock(root, () => engineStatus(root, session));
			const pendingOwned = status?.pendingOwned ?? [];
			const dirtyPaths = status?.dirtyPaths ?? [];
			const leftover = dirtyPaths.filter((p) => !pendingOwned.includes(p)).sort();
			const scoped = kitV1(root);
			const others = io.selection?.otherPending ?? [];
			const remaining = others.length > 0 ? `\nOther checkouts still have pending agent-owned work: ${others.join(", ")}` : "";
			if (pendingOwned.length === 0) {
				if (scoped && others.length > 0) {
					const calls = others.map((checkout) => checkpointCall(checkout, message)).join("\n");
					return blockedToolResult(`No pending agent-owned changes in ${root}. After direct verification, run the checkpoint for the checkout with the work.\n${calls}`);
				}
				return blockedToolResult(
					leftover.length > 0
						? `[substrate — hand to user] policy.protected: no pending agent-owned changes; unowned pending paths stay in place: ${leftover.join(", ")}`
						: "[substrate — hand to user] policy.protected: no pending agent-owned changes; preserve the work and ask the user to handle it",
				);
			}
			const result = await runCheckpointTransaction(root, session, message, acceptance.keys, acceptance.reason, io);
			const summary = result.summary;
			if (!result.receipt) {
				writeRuntimeState(root, {
					lastCheckpoint: { status: "fail", at: new Date().toISOString() },
				});
				return blockedToolResult(
					(result.ok ? `${summary}\ncheckpoint failed: transaction returned no valid receipt` : summary) + remaining,
				);
			}
			const receipt = result.receipt;
			writeRuntimeState(root, { lastCheckpoint: receipt });
			return {
				content: [
					{
						type: "text" as const,
						text: `Checkpoint ${receipt.commit.slice(0, 12)} passed and committed locally${scoped ? ` in ${root}` : ""}. No push performed.${leftover.length > 0 ? `\nUnowned pending paths left in place: ${leftover.join(", ")}` : ""}\n${summary}${remaining}`,
					},
				],
				details: receipt,
			};
		},
	);

	const updateParameters = pi.typebox.Type.Object(
		{
			message: pi.typebox.Type.Optional(
				pi.typebox.Type.String({
					description: "Conventional Commit message for the vendor commit; defaults to the maintenance transaction's own message.",
				}),
			),
			fromWorktree: pi.typebox.Type.Optional(
				pi.typebox.Type.Boolean({
					description: "Vendor the kit from this worktree's core/ instead of the pinned kit source. Only meaningful inside the substrate kit repository.",
				}),
			),
			acceptRegression: pi.typebox.Type.Optional(
				pi.typebox.Type.Array(pi.typebox.Type.String(), {
					description: "Ratcheted metric keys whose regression the candidate gate reported; the user is asked to approve before the ceiling moves.",
				}),
			),
			acceptRegressionReason: pi.typebox.Type.Optional(
				pi.typebox.Type.String({
					description: "Why the ceiling must move, >=20 chars, no ; & | < > $ ` or newline. Required whenever acceptRegression is set; committed to substrate-baseline.json.",
				}),
			),
		},
		{ additionalProperties: false },
	);
	registerGateTool(
		pi,
		{
			name: "substrate_update",
			label: "Substrate update",
			description:
				"Vendor the Substrate kit into .substrate/ through the maintenance transaction and commit the result locally (the sanctioned way to land kit changes; never edit .substrate/ directly). Runs the gate on a candidate first. The user's home harness is left alone. Pass acceptRegression only for a metric the candidate gate reported as regressed; the user is asked to approve it. Never pushes.",
			parameters: updateParameters,
			blockedPrefix: "update",
		},
		async (root, _session, params, io) => {
			const input = (params && typeof params === "object" ? params : {}) as Record<string, unknown>;
			if (input.message !== undefined && typeof input.message !== "string") {
				return blockedToolResult("update blocked: message must be a string");
			}
			if (input.fromWorktree !== undefined && typeof input.fromWorktree !== "boolean") {
				return blockedToolResult("update blocked: fromWorktree must be a boolean");
			}
			const acceptance = parseRegressionAcceptance(input, "update");
			if ("content" in acceptance) return acceptance;
			const declined = await confirmRegressionAcceptance(io, acceptance, "This update");
			if (declined) return declined;
			const result = await withRootLock(root, () =>
				runUpdateTransaction(root, { message: input.message as string | undefined, fromWorktree: input.fromWorktree === true, acceptance }, io),
			);
			if (!result.ok) return blockedToolResult(result.summary);
			const receipt = result.receipt;
			if (!receipt) {
				return blockedToolResult(`${result.summary}\nupdate finished but left no readable maintenance receipt for this run`);
			}
			const outcome =
				receipt.status === "committed" && receipt.commit
					? `Update ${receipt.commit.slice(0, 12)} committed locally (${receipt.changedPaths.length} vendored path(s) changed). No push performed.`
					: `Update finished with repository status "${receipt.status}"; nothing was committed.`;
			return {
				content: [{ type: "text" as const, text: `${outcome}\n${result.summary}` }],
				details: receipt,
			};
		},
	);

	registerRestructureTool(pi);
	let blockedRegistered = false;
	let workspaceRegistered = false;
	const registerCheckoutTools = (root: string, candidates: string[]) => {
		if (!blockedRegistered && candidates.some(kitV1)) {
			registerBlockedTool(pi, root);
			blockedRegistered = true;
		}
		if (!workspaceRegistered && kitV1(root)) {
			registerWorkspaceTool(pi, root);
			workspaceRegistered = true;
		}
	};
	const startup = checkoutRoot(process.cwd());
	if (startup) registerCheckoutTools(startup, [startup]);
	pi.on("session_start", (_event, ctx) => {
		const root = checkoutRoot(ctx.cwd);
		if (root) registerCheckoutTools(root, checkoutRoots(ctx, root));
	});

	pi.on("before_agent_start", async (event, ctx) => {
		const root = checkoutRoot(ctx.cwd);
		if (!root) return;
		const roots = checkoutRoots(ctx, root);
		registerCheckoutTools(root, roots);
		const scoped = roots.some(kitV1);
		const stopping = roots.map(stopInFlight).filter((work) => work !== undefined);
		if (stopping.length > 0) {
			ctx.ui.notify("Substrate is finishing the session-stop checkpoint before this turn starts.", "info");
			await settleWithin(Promise.all(stopping), handlerBudgetMs());
		}
		if (!scoped && event.systemPrompt.some((part) => part.includes(SUBSTRATE_POLICY))) return;
		const initialStatus = await withRootLock(root, async () => {
			const session = ledgerSession(ctx, root);
			await engineEnsureStarted(root, session, ctx.cwd);
			await engineObserve(root, session, undefined, ctx.cwd);
			writeRuntimeState(root, { loadedAt: new Date().toISOString() });
			return scoped ? null : engineStatus(root, session);
		});
		const selection = scoped ? await chooseCheckout(ctx, root, roots) : null;
		const status = selection ? selection.status : initialStatus;
		const dirtyPaths = status?.dirtyPaths ?? [];
		const owned = status?.ownedPaths ?? [];
		const unowned = dirtyPaths.filter((p) => !owned.includes(p)).sort();
		const ownership = status?.trackingError
			? `Automatic checkpoint disabled: ownership tracking failed (${status.trackingError}). Tracking re-baselines at the next clean tool boundary.`
			: unowned.length > 0
				? `The working copy carries changes the agent does not own (${unowned.join(", ")}). substrate_checkpoint commits only agent-owned paths and leaves those in place.`
				: "Automatic local checkpoint is available after direct verification. No automatic push.";
		const routing = selection && kitV1(selection.root)
			? `\nsubstrate_checkpoint currently commits in ${selection.root}. For Bash there, start the command with ${bashPrefix(selection.root)}`
			: "";
		const others = selection?.otherPending ?? [];
		const pending = others.length > 0 ? `\nOther checkouts still have pending agent-owned work: ${others.join(", ")}` : "";
		const shared = isSubagent(ctx)
			? "\nThis session is a subagent and shares one ownership record with the session that started it. Leave changes uncommitted unless the task asks for a commit, because a checkpoint commits every pending path that the whole session owns in that checkout, including files of other subagents."
			: "";
		const prompt = scoped ? event.systemPrompt.filter((part) => !part.startsWith(`${SUBSTRATE_POLICY}\n`)) : event.systemPrompt;
		return { systemPrompt: [...prompt, `${SUBSTRATE_POLICY}\n${ownership}${routing}${pending}${shared}`] };
	});
	registerReadNote(pi);

	// mirrors: agent-lifecycle.sh
	registerSessionLifecycle(pi);

	// mirrors: protect-paths.sh
	pi.on("tool_call", async (event, ctx) => {
		if (event.toolName !== "write" && event.toolName !== "edit" && event.toolName !== "apply_patch") return;
		const targets = (await fileTargets(event, ctx.cwd)).filter(({ modern }) => event.toolName !== "apply_patch" || modern);
		if (targets.length === 0) return;
		const primary = toolOperand(event.toolName, toolPath(event.input));
		const operand = primary ? isAbsolute(primary) ? primary : resolve(ctx.cwd, primary) : undefined;
		const hashlineDisplay = event.toolName === "write" && targets.some(({ modern }) => modern) &&
			"content" in event.input && typeof event.input.content === "string" &&
			/^\s*(?:[\[>+*\-.…]|\p{Nd})/u.test(event.input.content) &&
			pi.getActiveTools?.().includes("edit") &&
			pi.getAllTools?.().some(({ name, description, sourceInfo }) =>
				name === "edit" && sourceInfo?.source === "builtin" && description.startsWith("Hashline patches"));
		const decisions = await Promise.all(targets.map(async ({ root, path, modern }) => {
			const result = await runCommand(root, [...engineBaseCmd(root), "hook", "protect-paths"], {
				env: engineHookEnv(root, modern),
				stdin: pathPolicyPayload(path, event, ctx.cwd, { operand, hashlineDisplay, noUI: !ctx.hasUI, modern }),
			});
			return hookDecision(result, "blocked: protected-path guard failed");
		}));
		for (const level of ["block", "ask", "warn"] as const) {
			const matching = decisions.filter((decision) => decision.level === level);
			if (matching.length === 0) continue;
			const outcome = await applyPolicyDecision({ level, reason: matching.map(({ reason }) => reason).join("\n") }, ctx);
			if (outcome) return outcome;
		}
	});

	// mirrors: protect-command.sh — shared Bash governance policy backs Claude PreToolUse.
	pi.on("tool_call", async (event, ctx) => {
		if (event.toolName !== "bash") return;
		const engine = await bashPolicyEngine(ctx.cwd);
		const modern = engine && await runBashHook(ctx.cwd, engine, ["bash-policy", "--omp"], JSON.stringify({
			hook_event_name: "PreToolUse",
			tool_input: event.input,
			cwd: ctx.cwd,
			substrate_no_ui: !ctx.hasUI,
			tool_name: "Bash",
			session_id: sessionLedgerPrefix(ctx),
		}));
		if (modern && modern.exitCode !== 3) {
			modernBash.add(event);
			if (modern.exitCode !== 0) {
				return applyPolicyDecision(hookDecision(modern, "BLOCKED: Bash governance guard failed"), ctx);
			}
			const { targets, decision } = JSON.parse(modern.stdout) as { targets: string[] | null; decision?: object };
			bashRoutes.set(event, targets);
			const result = { ...modern, stdout: decision ? JSON.stringify(decision) : "" };
			return applyPolicyDecision(hookDecision(result, "BLOCKED: Bash governance guard failed"), ctx);
		}
		bashRoutes.set(event, null);
		const route = bashCheckout(event, ctx.cwd);
		const legacyEngine = !engine && pathBashEngine(ctx.cwd);
		if (legacyEngine && await legacyTouchesModern(event, ctx.cwd, route.sessionRoot)) {
			modernBash.add(event);
			if (!route.sessionRoot) return;
			const decision = await legacySessionBash(ctx.cwd, legacyEngine, JSON.stringify({
				hook_event_name: "PreToolUse",
				tool_input: event.input,
				cwd: ctx.cwd,
				tool_name: "Bash",
			}));
			return decision && applyPolicyDecision(decision, ctx);
		}
		const root = route.root ?? route.sessionRoot;
		if (!root) return;
		const env = engineHookEnv(root);
		const stdin = JSON.stringify({
			hook_event_name: "PreToolUse",
			tool_input: event.input,
			cwd: ctx.cwd,
			substrate_no_ui: !ctx.hasUI,
			session_id: env ? ledgerSession(ctx, root) : undefined,
		});
		const result = await runCommand(root, [...engineBaseCmd(root), "hook", "protect-command"], {
			env, stdin,
		});
		return applyPolicyDecision(hookDecision(result, "BLOCKED: Bash governance guard failed"), ctx);
	});

	// mirrors: enforce-jj.sh — substrate-managed jj repos only (plain jj repos
	// keep their own hooks); `jj git push` is sanctioned and flows to the gate.
	pi.on("tool_call", async (event, ctx) => {
		if (event.toolName !== "bash" || modernBash.has(event)) return;
		const { root, sessionRoot, cwd, command, routed } = bashCheckout(event, ctx.cwd);
		const guarded = root ?? sessionRoot;
		if (!guarded) return;
		if (routed ? !existsSync(join(guarded, ".jj")) : !findJjRoot(ctx.cwd)) return;
		return legacyJjBlock(command, cwd);
	});

	// Commits are a transaction, not an arbitrary shell command.
	pi.on("tool_call", async (event, ctx) => {
		if (event.toolName !== "bash" || modernBash.has(event)) return;
		const { routed, root, command } = bashCheckout(event, ctx.cwd);
		if (routed || !root || !hasDirectCommit(command, ctx.cwd)) return;
		return blockedBash(DIRECT_COMMIT);
	});

	// mirrors: gate-before-push.sh
	pi.on("tool_call", async (event, ctx) => {
		if (event.toolName !== "bash" || modernBash.has(event)) return;
		const cmd = String(event.input.command ?? "");
		if (!legacyPush(cmd)) return;
		const route = bashCheckout(event, ctx.cwd);
		const root = route.routed ? route.root : findGateRoot(commandTargetCwd(cmd, ctx.cwd));
		if (!root) return;
		return legacyPushBlock(root);
	});

	const scans = new Map<string, ToolObservation[]>();
	const scanKey = (session: string, tool: string) => `${session}\0${tool}`;
	const observed = async (key: string, event: ToolInput, ctx: SessionContext): Promise<ToolObservation[]> =>
		(scans.get(key) ?? await trackingTargets(event, ctx)).filter(({ root }) => existsSync(root));

	pi.on("tool_call", async (event, ctx) => {
		const targets: ToolObservation[] = await trackingTargets(event, ctx);
		if (targets.length === 0) return;
		if (targets.some(({ root, modern }) => modern ?? kitV1(root))) {
			if (scans.size >= 64) {
				const oldest = scans.keys().next();
				if (!oldest.done) scans.delete(oldest.value);
			}
			scans.set(scanKey(ctx.sessionManager.getSessionId(), event.toolCallId), targets);
		}
		const phase = { event: "PreToolUse" as const, toolUseId: event.toolCallId };
		await settleWithin(Promise.all(targets.map(async (target) => {
			const { root } = target;
			if (kitV1(root)) target.ledger = rememberCheckout(ctx, root);
			await observeToolPhase(root, ledgerSession(ctx, root), target.primary ? phase : undefined, ctx.cwd, target.modern);
			target.before = observedFingerprint(target.ledger);
		})), handlerBudgetMs());
	});
	// mirrors: agent-lifecycle.sh observe — feed the engine ledger after each
	// non-read-only tool call; the engine owns snapshot/fingerprint/reconcile.
	pi.on("tool_result", async (event, ctx) => {
		const key = scanKey(ctx.sessionManager.getSessionId(), event.toolCallId);
		const targets = await observed(key, event, ctx);
		if (targets.length === 0) return;
		await settleWithin(Promise.all(targets.map(async (target) => {
			const paths = event.isError ? undefined : target.paths;
			const phase = target.primary ? { event: "PostToolUse" as const, toolUseId: event.toolCallId, paths } : undefined;
			await observeToolPhase(target.root, ledgerSession(ctx, target.root), phase, ctx.cwd, target.modern);
			const after = observedFingerprint(target.ledger);
			target.changed = Boolean(after && target.before && after !== target.before);
		})).then(() => {
			const written = targets.find(({ changed }) => changed);
			if (written) markWritten(ctx, written.root);
		}), handlerBudgetMs());
	});

	// mirrors: changed-files-scan.sh — only proven read-only tools/actions skip scanning, so unknown tools stay covered
	pi.on("tool_result", async (event, ctx) => {
		const key = scanKey(ctx.sessionManager.getSessionId(), event.toolCallId);
		const targets = await observed(key, event, ctx);
		scans.delete(key);
		const eligible = targets.filter((target: ToolObservation) => target.primary || target.changed);
		if (eligible.length === 0) return;
		const deadline = AbortSignal.timeout(handlerBudgetMs());
		const reports = await Promise.all(eligible.map(async ({ root, paths, modern }) => {
			const result = await runCommand(root, [...engineBaseCmd(root), "hook", "changed-files-scan"], {
				env: engineHookEnv(root, modern),
				signal: deadline,
				stdin: JSON.stringify({
					hook_event_name: "PostToolUse",
					session_id: ledgerSession(ctx, root),
					tool_name: event.toolName,
					tool_failed: event.isError,
					tool_input: paths ? { ...event.input, file_path: paths[0], ...(paths.length > 1 ? { paths } : {}) } : event.input,
					cwd: ctx.cwd,
				}),
			});
			if (deadline.aborted) return null;
			const decision = hookDecision(result, "the changed-files scan failed");
			const status = decision.level === "block" ? "fail" : "pass";
			writeRuntimeState(root, { lastScan: { status, at: new Date().toISOString() } });
			const output = decision.reason;
			const report = output && eligible.length > 1 ? `Checkout ${root}\n${output}` : output;
			return { blocking: status === "fail" ? report : "", warning: status === "pass" ? report : "" };
		}));
		const blocking = reports.map((report) => report?.blocking).filter(Boolean).join("\n");
		const warnings = reports.map((report) => report?.warning).filter(Boolean).join("\n");
		if (!blocking && !warnings) return;
		const content = [...event.content];
		const combineBashReport = blocking && warnings && event.toolName === "bash" && eligible.every(({ modern }) => modern);
		if (blocking) {
			const report = combineBashReport ? `${blocking}\n${warnings}` : blocking;
			content.push({ type: "text", text: `\n[substrate — fix before proceeding]\n${report}` });
		}
		if (warnings && !combineBashReport) content.push({ type: "text", text: `\n[substrate — non-blocking warning]\n${warnings}` });
		return { content };
	});
}
