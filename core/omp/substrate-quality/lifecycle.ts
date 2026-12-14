import type { ExtensionAPI } from "@oh-my-pi/pi-coding-agent";
import { checkpointCall, checkoutRoot, checkoutRoots } from "./checkouts";
import { writeRuntimeState } from "./identity";
import { runCommand } from "./policy";
import {
	engineBaseCmd,
	engineHookEnv,
	engineObserve,
	engineStatus,
	handlerBudgetMs,
	kitV1,
	readRuntimeState,
	ledgerSession,
	settleWithin,
	trackStop,
	withRootLock,
} from "./runtime";
import { blockedToolResult, registerGateTool, runCheckpointTransaction } from "./transactions";

async function pendingPathsForHook(
	root: string,
	cwd: string,
	paths: string[],
	hook: "check-hard" | "protect-paths",
): Promise<string[]> {
	const blocked: string[] = [];
	const env = engineHookEnv(root);
	for (const path of paths) {
		const result = await runCommand(root, [...engineBaseCmd(root), "hook", hook], {
			env,
			stdin: JSON.stringify({ tool_input: { file_path: path }, cwd: env ? cwd : undefined }),
		});
		if (result.exitCode !== 0) blocked.push(path);
	}
	return blocked;
}


function registerBlockedTool(pi: ExtensionAPI, registrationRoot: string): void {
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
			checkouts: "receipt",
		},
		async (root, session, params, { signal }) => {
			if (!kitV1(root)) return blockedToolResult("Blocked outcomes require a v1 or newer evaluated Substrate kit.");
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
				], { signal, env: engineHookEnv(root) }),
			);
			if (result.exitCode !== 0) return blockedToolResult(result.stderr.trim() || "Blocked outcome could not be recorded.");
			return {
				content: [{ type: "text", text: `Blocked outcome recorded for ${check} (red receipt ${receipt}). Decision needed: ${decision.trim()}. Leave the work uncommitted and end the turn.` }],
				details: { status: "blocked", check, receipt, decision: decision.trim() },
			};
		},
		registrationRoot,
	);
}

type StopContext = { cwd: string; ui: { notify(message: string, level: "info" | "warning" | "error"): void } };
type StopBlock = { continue: true; additionalContext: string; decision: "block"; reason: string };

function stopBlock(reason: string): StopBlock {
	return { continue: true, additionalContext: reason, decision: "block", reason };
}

async function evaluateStop(
	root: string,
	session: string,
	stopHookActive: boolean,
	released: AbortSignal,
	ctx: StopContext,
): Promise<StopBlock | undefined> {
	const scoped = kitV1(root);
	const inCheckout = (reason: string) => scoped ? `Checkout ${root}\n${reason}` : reason;
	await withRootLock(root, async () => {
		await engineObserve(root, session, undefined, ctx.cwd);
	});
	const status = await engineStatus(root, session);
	if (status?.blockedOutcomePending && scoped) {
		const outcome = await withRootLock(root, () =>
			runCommand(root, [...engineBaseCmd(root), "hook", "agent-lifecycle", "blocked-stop", session], { env: engineHookEnv(root) }),
		);
		if (outcome.exitCode !== 3) {
			if (outcome.exitCode === 0) {
				const record: unknown = JSON.parse(outcome.stdout);
				if (record && typeof record === "object" && "systemMessage" in record && typeof record.systemMessage === "string") {
					ctx.ui.notify(inCheckout(record.systemMessage), "warning");
					return;
				}
			}
			return stopBlock(inCheckout(outcome.stderr.trim() || "Could not finalize the blocked outcome."));
		}
	}
	if (!status) {
		const reason = inCheckout("[substrate — completion blocked]\nOwnership status unavailable; retry the session stop hook.");
		if (stopHookActive) {
			ctx.ui.notify(reason, "warning");
			return;
		}
		return stopBlock(reason);
	}
	const pendingOwned = status?.pendingOwned ?? [];
	const dirtyPaths = status?.dirtyPaths ?? [];
	const uncommittable = await pendingPathsForHook(root, ctx.cwd, pendingOwned, "check-hard");
	if (pendingOwned.length > 0 && uncommittable.length === pendingOwned.length) {
		const reason = inCheckout(`[substrate — hand to user] pending paths are policy-protected and can never be agent-committed: ${pendingOwned.join(", ")}. Ask the user to commit them; no checkpoint retry will succeed.`);
		if (scoped && !stopHookActive) return stopBlock(reason);
		ctx.ui.notify(reason, "warning");
		return;
	}
	const protectedPending = await pendingPathsForHook(root, ctx.cwd, pendingOwned, "protect-paths");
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
			const publication = scoped && receipt.publicationWarning ? `\n${receipt.publicationWarning}` : "";
			ctx.ui.notify(
				`Substrate auto-checkpoint ${receipt.commit.slice(0, 12)} committed agent-owned work${scoped ? ` in ${root}` : ""}. No push performed.${handoff}${publication}`,
				"info",
			);
			return;
		}
		if (result.report?.owner === "user" || result.report?.status === "incomplete") {
			writeRuntimeState(root, {
				lastCheckpoint: { status: "pending", at: new Date().toISOString() },
			});
			if (scoped) return stopBlock(inCheckout(result.summary));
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
	const reason = inCheckout([
		"[substrate — completion blocked]",
		...details,
		scoped
			? `Run the required direct verification, then call ${checkpointCall(root, "chore(agent): checkpoint owned work")}. Do not push.`
			: "Run the required direct verification, then call substrate_checkpoint. Do not push.",
	].join("\n"));
	writeRuntimeState(root, {
		lastCheckpoint: { status: "pending", at: new Date().toISOString() },
		driftBlocked: driftOnly ? { notice: driftNotice, revision } : null,
	});
	if (stopHookActive || driftAlreadySurfaced) {
		ctx.ui.notify(reason, "warning");
		return;
	}
	return stopBlock(reason);
}

function registerSessionLifecycle(pi: ExtensionAPI): void {
	pi.on("session_stop", async (event, ctx) => {
		const roots = checkoutRoots(ctx, checkoutRoot(ctx.cwd));
		if (roots.length === 0) return;
		const release = new AbortController();
		const released = event.signal ? AbortSignal.any([event.signal, release.signal]) : release.signal;
		let previous: Promise<void> | undefined;
		const checks = roots.map((root) => {
			const prior = previous;
			const session = ledgerSession(ctx, root);
			const work = trackStop(root, async () => {
				await prior;
				return evaluateStop(root, session, event.stop_hook_active, released, ctx);
			});
			previous = work.then(() => undefined, () => undefined);
			return work;
		});
		const stop = checks.length === 1 ? checks[0] : Promise.all(checks).then((results) => {
			const reason = results.map((item) => item?.reason).filter(Boolean).join("\n\n");
			return reason ? stopBlock(reason) : undefined;
		});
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
