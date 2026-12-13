// User-scoped OMP enforcement installed by `substrate bootstrap`. Repository
// behavior comes from the target repo's vendored scripts and substrate.json.
import { existsSync } from "node:fs";
import { join } from "node:path";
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
	mayNeedCheckoutRail,
	observedFingerprint,
	ompOperand,
	rememberCheckout,
} from "./substrate-quality/checkouts";
import type { ToolInput } from "./substrate-quality/checkouts";
import { initializeRuntime, writeRuntimeState } from "./substrate-quality/identity";
import { registerBlockedTool, registerSessionLifecycle } from "./substrate-quality/lifecycle";
import {
	applyPolicyDecision,
	commandArgv,
	commandTargetCwd,
	commandVerbIndex,
	hasDirectCommit,
	hasCommitFormV1,
	hasGitMutation,
	hasRawGitPush,
	hasPush,
	findGateRoot,
	findJjRoot,
	hookDecision,
	pathPolicyPayload,
	runCommand,
	SUBSTRATE_POLICY,
	toolPath,
} from "./substrate-quality/policy";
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
	kitV1,
	ledgerSession,
	observeToolPhase,
	settleWithin,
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

type ScanTarget = { root: string; primary: boolean; paths?: string[] };
type ToolObservation = ScanTarget & { ledger?: string; before?: string; changed?: boolean };

function blockedBash(reason: string): { block: true; reason: string } {
	return { block: true, reason };
}
function trackingTargets(event: ToolInput, ctx: SessionContext): ScanTarget[] {
	if (GATE_TOOLS[event.toolName] || isReadOnlyTool(event.toolName, event.input)) return [];
	if (event.toolName === "bash") {
		const { root } = bashCheckout(event, ctx.cwd);
		return checkoutRoots(ctx, root).map((checkout) => ({ root: checkout, primary: checkout === root }));
	}
	const pathsByRoot = new Map<string, string[]>();
	for (const { root, path, modern } of fileTargets(event, ctx.cwd)) {
		if (!modern && /^file:\/\//i.test(toolPath(event.input))) continue;
		const paths = pathsByRoot.get(root);
		if (paths) paths.push(path);
		else pathsByRoot.set(root, [path]);
	}
	if (pathsByRoot.size > 0) {
		return [...pathsByRoot].map(([root, paths]) => ({ root, paths, primary: true }));
	}
	const root = toolPath(event.input) ? null : checkoutRoot(ctx.cwd);
	return root ? [{ root, primary: true }] : [];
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
		const prompt = scoped ? event.systemPrompt.filter((part) => !part.startsWith(`${SUBSTRATE_POLICY}\n`)) : event.systemPrompt;
		return { systemPrompt: [...prompt, `${SUBSTRATE_POLICY}\n${ownership}${routing}${pending}`] };
	});
	registerReadNote(pi);

	// mirrors: agent-lifecycle.sh
	registerSessionLifecycle(pi);

	// mirrors: protect-paths.sh
	pi.on("tool_call", async (event, ctx) => {
		if (event.toolName !== "write" && event.toolName !== "edit" && event.toolName !== "apply_patch") return;
		const targets = fileTargets(event, ctx.cwd).filter(({ modern }) => event.toolName !== "apply_patch" || modern);
		if (targets.length === 0) return;
		const operand = ompOperand(toolPath(event.input)) ?? undefined;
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
		const route = bashCheckout(event, ctx.cwd);
		const cmd = String(event.input.command ?? "");
		const root = route.root ?? route.sessionRoot;
		if ((!root || !kitV1(root)) && await hasCommitFormV1(cmd, ctx.cwd) && !mayNeedCheckoutRail(ctx, route)) return blockedBash(DIRECT_COMMIT);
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
		if (event.toolName !== "bash") return;
		const { root, sessionRoot, cwd, command, routed } = bashCheckout(event, ctx.cwd);
		const guarded = root ?? sessionRoot;
		if (!guarded) return;
		if (routed ? !existsSync(join(guarded, ".jj")) : !findJjRoot(ctx.cwd)) return;
		if (hasGitMutation(command, cwd)) {
			return blockedBash("BLOCKED: this repo is jj-managed, so VCS changes go through substrate_checkpoint after direct verification (see docs/jj-workflow.md). Git aimed at another repository runs normally when the command names it with git -C <path>.");
		}
		if (hasRawGitPush(command, cwd) && !/(--tags|\sv\d)/.test(command)) {
			return blockedBash("BLOCKED: use 'jj git push', not 'git push', in this jj-managed repo (release tags are the exception: 'git push origin vX.Y.Z'). See docs/jj-workflow.md.");
		}
	});

	// Commits are a transaction, not an arbitrary shell command.
	pi.on("tool_call", async (event, ctx) => {
		if (event.toolName !== "bash") return;
		const { routed, root, command } = bashCheckout(event, ctx.cwd);
		if (routed || !root || !hasDirectCommit(command, ctx.cwd)) return;
		return blockedBash(DIRECT_COMMIT);
	});

	// mirrors: gate-before-push.sh
	pi.on("tool_call", async (event, ctx) => {
		if (event.toolName !== "bash") return;
		const cmd = String(event.input.command ?? "");
		if (!hasPush(cmd)) return;
		const route = bashCheckout(event, ctx.cwd);
		const explicitRepo = /\s-R\s/.test(cmd);
		const root = route.routed ? route.root : findGateRoot(commandTargetCwd(cmd, ctx.cwd));
		if (!root) return;
		if (kitV1(root)) {
			const jj = commandArgv(cmd).some((argv) => {
				const verb = commandVerbIndex(argv);
				return argv[0] === "jj" && verb >= 0 && argv[verb] === "git" && argv[verb + 1] === "push";
			});
			const result = await runCommand(root, [...engineBaseCmd(root), "hook", "gate-before-push"], {
				env: engineHookEnv(root),
				stdin: JSON.stringify({ tool_input: { command: jj ? "jj git push" : "git push" }, cwd: ctx.cwd }),
			});
			return applyPolicyDecision(hookDecision(result, "blocked: push guard failed"), ctx);
		}
		if (explicitRepo) return;
		const result = await runCommand(root, [".substrate/push-gate.sh"]);
		if (result.exitCode === 0) return;
		const report = [result.stdout, result.stderr].join("\n").trim().split("\n").slice(-25).join("\n");
		return blockedBash(`blocked: push guard rejected this state\n${report}`);
	});

	const scans = new Map<string, ToolObservation[]>();
	const scanKey = (session: string, tool: string) => `${session}\0${tool}`;

	pi.on("tool_call", async (event, ctx) => {
		const targets: ToolObservation[] = trackingTargets(event, ctx);
		if (targets.length === 0) return;
		if (targets.some(({ root }) => kitV1(root))) {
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
			await observeToolPhase(root, ledgerSession(ctx, root), phase, ctx.cwd);
			target.before = observedFingerprint(target.ledger);
		})), handlerBudgetMs());
	});
	// mirrors: agent-lifecycle.sh observe — feed the engine ledger after each
	// non-read-only tool call; the engine owns snapshot/fingerprint/reconcile.
	pi.on("tool_result", async (event, ctx) => {
		const key = scanKey(ctx.sessionManager.getSessionId(), event.toolCallId);
		const targets: ToolObservation[] = scans.get(key) ?? trackingTargets(event, ctx);
		if (targets.length === 0) return;
		const phase = { event: "PostToolUse" as const, toolUseId: event.toolCallId };
		await settleWithin(Promise.all(targets.map(async (target) => {
			await observeToolPhase(target.root, ledgerSession(ctx, target.root), phase, ctx.cwd);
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
		const targets = scans.get(key) ?? trackingTargets(event, ctx);
		scans.delete(key);
		const eligible = targets.filter((target: ToolObservation) => target.primary || target.changed);
		if (eligible.length === 0) return;
		const deadline = AbortSignal.timeout(handlerBudgetMs());
		const reports = await Promise.all(eligible.map(async ({ root, paths }) => {
			const result = await runCommand(root, [...engineBaseCmd(root), "hook", "changed-files-scan"], {
				env: engineHookEnv(root),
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
			const status = result.exitCode === 0 ? "pass" : "fail";
			writeRuntimeState(root, { lastScan: { status, at: new Date().toISOString() } });
			const output = result.stderr.trim();
			const report = output && eligible.length > 1 ? `Checkout ${root}\n${output}` : output;
			return { blocking: status === "fail" ? report : "", warning: status === "pass" && kitV1(root) ? report : "" };
		}));
		const blocking = reports.map((report) => report?.blocking).filter(Boolean).join("\n");
		const warnings = reports.map((report) => report?.warning).filter(Boolean).join("\n");
		if (!blocking && !warnings) return;
		const content = [...event.content];
		if (blocking) content.push({ type: "text", text: `\n[substrate — fix before proceeding]\n${blocking}` });
		if (warnings) content.push({ type: "text", text: `\n[substrate — non-blocking warning]\n${warnings}` });
		return { content };
	});
}
