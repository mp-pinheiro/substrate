import type { ExtensionAPI } from "@oh-my-pi/pi-coding-agent";
import { writeRuntimeState } from "./identity";
import { engineVersion, findGateRoot, runCommand } from "./policy";
import {
	engineBaseCmd,
	engineObserve,
	engineStatus,
	handlerBudgetMs,
	readRuntimeState,
	ledgerSession,
	settleWithin,
	trackStop,
	withRootLock,
} from "./runtime";
import { blockedToolResult, registerGateTool, runCheckpointTransaction } from "./transactions";

async function pendingPathsForHook(
	root: string,
	paths: string[],
	hook: "check-hard" | "protect-paths",
): Promise<string[]> {
	const blocked: string[] = [];
	for (const path of paths) {
		const result = await runCommand(root, [...engineBaseCmd(root), "hook", hook], {
			stdin: JSON.stringify({ tool_input: { file_path: path } }),
		});
		if (result.exitCode !== 0) blocked.push(path);
	}
	return blocked;
}

async function uncommittablePending(root: string, paths: string[]): Promise<string[]> {
	return pendingPathsForHook(root, paths, "check-hard");
}

async function policyProtectedPending(root: string, paths: string[]): Promise<string[]> {
	return pendingPathsForHook(root, paths, "protect-paths");
}

function blockedEnabled(root: string): boolean {
	return /^0*[1-9][0-9]*(?:\.|$)/.test(engineVersion(root));
}

function registerBlockedTool(pi: ExtensionAPI): void {
	const root = findGateRoot(process.cwd());
	if (!root || !blockedEnabled(root)) return;
	const { Type } = pi.typebox;
	registerGateTool(
		pi,
		{
			name: "substrate_blocked",
			label: "Record a blocked Substrate turn",
			description:
				"When a failing checkpoint check needs the user's decision, record its exact check name, current red receipt and decision needed. Ends this turn with work uncommitted, not verified or approved.",
			parameters: Type.Object(
				{
					check: Type.String({ description: "Exact failing check name reported by the session checkpoint" }),
					receipt: Type.String({ description: "Red receipt ID reported by the session checkpoint" }),
					decision: Type.String({ description: "Decision needed from the user" }),
				},
				{ additionalProperties: false },
			),
			blockedPrefix: "blocked outcome",
		},
		async (root, session, params, { signal }) => {
			if (!blockedEnabled(root)) return blockedToolResult("Blocked outcomes require a v1 or newer evaluated Substrate kit.");
			if (!params || typeof params !== "object" ||
				!("check" in params && "receipt" in params && "decision" in params) ||
				typeof params.check !== "string" || typeof params.receipt !== "string" || typeof params.decision !== "string") {
				return blockedToolResult("A blocked outcome requires the failing check, red receipt, and decision needed.");
			}
			const { check, receipt, decision } = params;
			const result = await withRootLock(root, () =>
				runCommand(root, [
					...engineBaseCmd(root), "hook", "agent-lifecycle", "blocked", session,
					"--check", check, "--receipt", receipt, "--decision", decision,
				], { signal }),
			);
			if (result.exitCode !== 0) return blockedToolResult(result.stderr.trim() || "Blocked outcome could not be recorded.");
			return {
				content: [{ type: "text", text: `Blocked outcome recorded for ${check} (red receipt ${receipt}). Decision needed: ${decision.trim()}. Leave the work uncommitted and end the turn.` }],
				details: { status: "blocked", check, receipt, decision: decision.trim() },
			};
		},
	);
}

type StopContext = { ui: { notify(message: string, level: "info" | "warning" | "error"): void } };
type StopBlock = { continue: true; additionalContext: string; decision: "block"; reason: string };

async function evaluateStop(
	root: string,
	session: string,
	stopHookActive: boolean,
	released: AbortSignal,
	ctx: StopContext,
): Promise<StopBlock | undefined> {
	await withRootLock(root, async () => {
		await engineObserve(root, session);
	});
	const status = await engineStatus(root, session);
	if (status?.blockedOutcomePending && blockedEnabled(root)) {
		const outcome = await withRootLock(root, () =>
			runCommand(root, [...engineBaseCmd(root), "hook", "agent-lifecycle", "blocked-stop", session]),
		);
		if (outcome.exitCode !== 3) {
			if (outcome.exitCode === 0) {
				const record: unknown = JSON.parse(outcome.stdout);
				if (record && typeof record === "object" && "systemMessage" in record && typeof record.systemMessage === "string") {
					ctx.ui.notify(record.systemMessage, "warning");
					return;
				}
			}
			const reason = outcome.stderr.trim() || "Could not finalize the blocked outcome.";
			return { continue: true, additionalContext: reason, decision: "block", reason };
		}
	}
	if (!status) {
		const reason = "[substrate — completion blocked]\nOwnership status unavailable; retry the session stop hook.";
		if (stopHookActive) {
			ctx.ui.notify(reason, "warning");
			return;
		}
		return { continue: true, additionalContext: reason, decision: "block" as const, reason };
	}
	const pendingOwned = status?.pendingOwned ?? [];
	const dirtyPaths = status?.dirtyPaths ?? [];
	const uncommittable = await uncommittablePending(root, pendingOwned);
	if (pendingOwned.length > 0 && uncommittable.length === pendingOwned.length) {
		ctx.ui.notify(
			`[substrate — hand to user] pending paths are policy-protected and can never be agent-committed: ${pendingOwned.join(", ")}. Ask the user to commit them; no checkpoint retry will succeed.`,
			"warning",
		);
		return;
	}
	const protectedPending = await policyProtectedPending(root, pendingOwned);
	const fixableProtected = protectedPending.filter((path) => !uncommittable.includes(path));
	const trackingError = status?.trackingError ?? null;
	const driftNotice = status?.driftNotice ?? null;
	let autoFailure = "";
	const autoEligible = pendingOwned.length > 0 && !stopHookActive && !trackingError;
	const autoSkipped = autoEligible && released.aborted;
	if (autoEligible && !autoSkipped) {
		const result = await runCheckpointTransaction(
			root,
			session,
			"chore(agent): checkpoint owned work at session stop",
		);
		const receipt = result.receipt;
		if (receipt) {
			writeRuntimeState(root, { lastCheckpoint: receipt });
			const handoff =
				uncommittable.length > 0 ? ` Left for the user to review and commit: ${uncommittable.join(", ")}.` : "";
			ctx.ui.notify(
				`Substrate auto-checkpoint ${receipt.commit.slice(0, 12)} committed agent-owned work. No push performed.${handoff}`,
				"info",
			);
			return;
		}
		if (result.report?.owner === "user" || result.report?.status === "incomplete") {
			writeRuntimeState(root, {
				lastCheckpoint: { status: "pending", at: new Date().toISOString() },
			});
			ctx.ui.notify(result.summary, "warning");
			return;
		}
		autoFailure = result.summary;
	}
	const contested = status?.contestedPaths ?? [];
	const unowned = dirtyPaths.filter((path) => !pendingOwned.includes(path) && !contested.includes(path)).sort();
	const blockingOwnership =
		pendingOwned.length > 0 || (Boolean(trackingError) && dirtyPaths.length > 0);
	const revision = status?.revision ?? "";
	const priorDrift = readRuntimeState(root).driftBlocked as
		| { notice?: string; revision?: string }
		| undefined;
	const driftOnly = !blockingOwnership && Boolean(driftNotice);
	const driftAlreadySurfaced =
		driftOnly && priorDrift?.notice === driftNotice && priorDrift?.revision === revision;
	if (!blockingOwnership && !driftNotice) {
		if (priorDrift) writeRuntimeState(root, { driftBlocked: null });
		return;
	}
	const details = [
		pendingOwned.length > 0 ? `Agent-owned pending paths: ${pendingOwned.join(", ")}` : "",
		fixableProtected.length > 0
			? `Policy-protected pending paths require policy repair: ${fixableProtected.join(", ")}`
			: "",
		unowned.length > 0 ? `Unowned pending paths (left in place): ${unowned.join(", ")}` : "",
		contested.length > 0 ? `Paths another agent session's tool calls changed (left in place): ${contested.join(", ")}` : "",
		driftNotice ? driftNotice : "",
		trackingError ? `Ownership tracking error: ${trackingError}` : "",
		autoSkipped ? "Automatic checkpoint skipped because the session settled before the stop check finished." : "",
		autoFailure ? `Automatic checkpoint failed:\n${autoFailure}` : "",
	].filter(Boolean);
	const reason = [
		"[substrate — completion blocked]",
		...details,
		"Run the required direct verification, then call substrate_checkpoint. Do not push.",
	].join("\n");
	writeRuntimeState(root, {
		lastCheckpoint: { status: "pending", at: new Date().toISOString() },
		driftBlocked: driftOnly ? { notice: driftNotice, revision } : null,
	});
	if (stopHookActive || driftAlreadySurfaced) {
		ctx.ui.notify(reason, "warning");
		return;
	}
	return {
		continue: true,
		additionalContext: reason,
		decision: "block" as const,
		reason,
	};
}

function registerSessionLifecycle(pi: ExtensionAPI): void {
	pi.on("session_stop", async (event, ctx) => {
		const root = findGateRoot(ctx.cwd);
		if (!root) return;
		const release = new AbortController();
		const released = event.signal ? AbortSignal.any([event.signal, release.signal]) : release.signal;
		const session = ledgerSession(ctx, root);
		const stop = trackStop(root, () => evaluateStop(root, session, event.stop_hook_active, released, ctx));
		const outcome = await settleWithin(stop, handlerBudgetMs(), released);
		if (outcome.settled) return outcome.value;
		release.abort();
		ctx.ui.notify("Substrate is still checking this session's owned work in the background.", "info");
		void stop.then(
			(late) => {
				if (!late) return;
				ctx.ui.notify(late.reason, "warning");
				pi.sendMessage(
					{ customType: "substrate-quality", content: late.reason, display: false },
					{ deliverAs: "nextTurn" },
				);
			},
			(error: unknown) => {
				ctx.ui.notify(
					`[substrate — completion blocked] the session stop check failed: ${error instanceof Error ? error.message : String(error)}`,
					"warning",
				);
			},
		);
	});
}

export { registerBlockedTool, registerSessionLifecycle };
