import type { ExtensionAPI } from "@oh-my-pi/pi-coding-agent";
import { writeRuntimeState } from "./identity";
import { blockedToolResult, registerGateTool, runRestructureTransaction } from "./transactions";

function registerRestructureTool(pi: ExtensionAPI): void {
	const parameters = pi.typebox.Type.Object(
		{
			op: pi.typebox.Type.String({ description: "split | describe | squash" }),
			revision: pi.typebox.Type.String({
				description: "change or commit id of a session-authored commit",
			}),
			message: pi.typebox.Type.String({
				description: "Conventional Commit message for the primary result",
			}),
			message2: pi.typebox.Type.Optional(
				pi.typebox.Type.String({ description: "optional message for the split remainder" }),
			),
			into: pi.typebox.Type.Optional(
				pi.typebox.Type.String({ description: "squash destination change id (session-authored)" }),
			),
			paths: pi.typebox.Type.Optional(
				pi.typebox.Type.Array(pi.typebox.Type.String(), {
					description: "paths moved into the first split commit",
				}),
			),
		},
		{ additionalProperties: false },
	);
	registerGateTool(
		pi,
		{
			name: "substrate_restructure",
			label: "Substrate restructure",
			description:
				"Reshape agent session-authored jj commits with one atomic gated operation: split by paths, describe, or squash. Recoverable via jj op revert. Never pushes.",
			parameters,
			blockedPrefix: "restructure",
			checkouts: "pending",
		},
		async (root, session, params, io) => {
			const input = (params && typeof params === "object" ? params : {}) as Record<string, unknown>;
			const op = typeof input.op === "string" ? input.op : "";
			const revision = typeof input.revision === "string" ? input.revision : "";
			const message = typeof input.message === "string" ? input.message : "";
			const message2 = typeof input.message2 === "string" ? input.message2 : "";
			const into = typeof input.into === "string" ? input.into : "";
			const paths = Array.isArray(input.paths)
				? input.paths.filter((path): path is string => typeof path === "string")
				: [];
			if (!op || !revision || !message) {
				return blockedToolResult("restructure blocked: op, revision, and message are required");
			}
			// The engine validates the revision against session-authored commits
			// (read from the ledger via --session) and updates the ledger post-op.
			const args = [
				"--op",
				op,
				"--revision",
				revision,
				"--message",
				message,
				"--session",
				session,
				...(message2 ? ["--message2", message2] : []),
				...(into ? ["--into", into] : []),
				...paths.flatMap((path) => ["--path", path]),
			];
			const result = await runRestructureTransaction(root, args, io);
			if (!result.ok) return blockedToolResult(result.summary);
			const receipt = result.receipt;
			if (!receipt) return blockedToolResult("restructure failed: transaction returned no valid receipt");
			writeRuntimeState(root, { lastRestructure: receipt });
			const operations = Array.isArray(receipt.operations) ? receipt.operations : [];
			const undo = operations.map((id) => `jj op revert ${String(id).slice(0, 12)}`).join(" && ");
			return {
				content: [
					{
						type: "text" as const,
						text: `Restructure ${op} applied to ${String(receipt.changeId).slice(0, 12)}.${undo ? ` Undo with: ${undo}.` : ""} No push performed.\n${result.summary}`,
					},
				],
				details: receipt,
			};
		},
	);
}

export { registerRestructureTool };
