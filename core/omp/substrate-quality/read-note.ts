import { readFileSync } from "node:fs";
import { dirname, isAbsolute, join, resolve } from "node:path";
import type { ExtensionAPI } from "@oh-my-pi/pi-coding-agent";
import { checkoutRoot } from "./checkouts";
import { runCommand, toolPath } from "./policy";
import { engineBaseCmd, engineHookEnv, handlerBudgetMs, kitV1 } from "./runtime";

const INTENT = "Under this repository's comment policy, a comment states a reason, invariant, unit or external constraint the code cannot show; the hooks refuse new comments that narrate, restate or annotate the edit.";
const DIRECTIVES = "This repository allows no authored comments except machine directives, and the hooks refuse any other new comment.";

function record(value: unknown): value is Record<string, unknown> {
	return value !== null && typeof value === "object" && !Array.isArray(value);
}

function policySentence(root: string): string | undefined {
	try {
		const config: unknown = JSON.parse(readFileSync(join(root, "substrate.json"), "utf8"));
		if (!record(config)) return;
		const comment = config.comment;
		if (comment == null) return INTENT;
		if (!record(comment)) return;
		const policy = comment.policy;
		if (policy === "directives") return DIRECTIVES;
		if (policy == null || policy === "intent") return INTENT;
	} catch (error) {
		if (record(error) && error.code === "ENOENT") return INTENT;
	}
}

export function registerReadNote(pi: ExtensionAPI): void {
	pi.on("tool_result", async (event, ctx) => {
		if (event.toolName !== "read" || event.isError) return;
		const operand = toolPath(event.input);
		if (!operand) return;
		const details = "details" in event && event.details;
		const resolved = record(details) ? details.resolvedPath : undefined;
		const path = typeof resolved === "string" && isAbsolute(resolved) ? resolved : null;
		if (/^[a-z][a-z0-9+.-]*:\/\//i.test(operand) && !(path && operand.startsWith("file://"))) return;
		const root = checkoutRoot(dirname(resolve(ctx.cwd, path ?? operand)));
		if (!root || !kitV1(root)) return;

		const deadline = AbortSignal.timeout(handlerBudgetMs());
		try {
			const result = await runCommand(root, [...engineBaseCmd(root), "hook", "read-note"], {
				env: engineHookEnv(root),
				signal: deadline,
				stdin: JSON.stringify({
					hook_event_name: "PostToolUse",
					session_id: ctx.sessionManager.getSessionId(),
					tool_name: "Read",
					tool_input: path ? { file_path: path } : { path: operand },
					cwd: ctx.cwd,
				}),
			});
			if (deadline.aborted || result.exitCode !== 0 || !result.stdout) return;
			const output = JSON.parse(result.stdout)?.hookSpecificOutput;
			const note = output?.additionalContext;
			if (output?.hookEventName !== "PostToolUse" || typeof note !== "string" || !note) return;
			return { content: [...event.content, { type: "text", text: `\n[substrate comment debt]\n${note}` }] };
		} catch {
			return;
		}
	});

	pi.on("before_agent_start", (event, ctx) => {
		const root = checkoutRoot(ctx.cwd);
		if (!root || !kitV1(root)) return;
		const sentence = policySentence(root);
		if (!sentence) return;
		const prompt = event.systemPrompt.filter((part) => part !== INTENT && part !== DIRECTIVES);
		return { systemPrompt: [...prompt, sentence] };
	});
}
