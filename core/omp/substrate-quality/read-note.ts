import { realpath } from "node:fs/promises";
import { dirname, isAbsolute, resolve } from "node:path";
import type { ExtensionAPI } from "@oh-my-pi/pi-coding-agent";
import { ompOperand, slopCheckoutRoot } from "./checkouts";
import { runCommand, toolPath } from "./policy";
import { engineBaseCmd, engineHookEnv, handlerBudgetMs } from "./runtime";

function record(value: unknown): value is Record<string, unknown> {
	return value !== null && typeof value === "object" && !Array.isArray(value);
}

async function policySentence(root: string): Promise<string | undefined> {
	try {
		const result = await runCommand(root, [...engineBaseCmd(root), "hook", "read-note", "--policy"], {
			env: engineHookEnv(root, true),
			signal: AbortSignal.timeout(handlerBudgetMs()),
		});
		if (result.exitCode === 0) return result.stdout.trim() || undefined;
	} catch {
		return;
	}
}

export function registerReadNote(pi: ExtensionAPI): void {
	pi.on("tool_result", async (event, ctx) => {
		if (event.toolName !== "read" || event.isError) return;
		const operand = toolPath(event.input);
		if (!operand) return;
		const details = "details" in event && event.details;
		const meta = record(details) && details.meta;
		const source = record(meta) && meta.source;
		if (record(source) && (source.type === "internal" || source.type === "url")) return;
		const resolved = record(source) && source.type === "path" ? source.value :
			record(details) ? details.resolvedPath : undefined;
		const path = typeof resolved === "string" && isAbsolute(resolved) ? resolved : null;
		const normalized = path ?? ompOperand(operand, false);
		if (!normalized) return;
		const absolute = isAbsolute(normalized) ? normalized : resolve(ctx.cwd, normalized);
		const actual = await realpath(absolute).catch(() => absolute);
		const root = await slopCheckoutRoot(dirname(actual));
		if (!root) return;

		const deadline = AbortSignal.timeout(handlerBudgetMs());
		try {
			const result = await runCommand(root, [...engineBaseCmd(root), "hook", "read-note"], {
				env: engineHookEnv(root, true),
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

	const seenSentences = new Set<string>();
	pi.on("before_agent_start", async (event, ctx) => {
		const root = await slopCheckoutRoot(ctx.cwd);
		if (!root) return;
		const sentence = await policySentence(root);
		if (sentence) seenSentences.add(sentence);
		const prompt = event.systemPrompt.filter((part) => !seenSentences.has(part));
		if (sentence) prompt.push(sentence);
		if (sentence || prompt.length !== event.systemPrompt.length) return { systemPrompt: prompt };
	});
}
