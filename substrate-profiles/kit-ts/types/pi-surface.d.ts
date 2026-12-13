// RECORDED omp SDK surface — used ONLY when the installed
// @oh-my-pi/pi-coding-agent package is not resolvable (e.g. CI). A green run
// against this file means "internally consistent with the recorded surface",
// NOT "conforms to the installed omp API"; 71-kit-tsc prints which mode ran.
declare module "@oh-my-pi/pi-coding-agent" {
	export type ToolContent =
		| { type: "text"; text: string }
		| { type: "image"; data: string; mimeType: string };
	export type ToolResult = { content: ToolContent[]; details?: unknown; isError?: boolean };
	export type ToolEvent = {
		toolName: string;
		toolCallId: string;
		input: Record<string, unknown>;
		isError?: boolean;
		content: ToolContent[];
	};
	export type ToolCtx = {
		cwd: string;
		hasUI: boolean;
		sessionManager: { getSessionId(): string };
		ui: {
			notify(message: string, level: "info" | "warning" | "error"): void;
			confirm(title: string, message: string): Promise<boolean>;
		};
	};
	export type BeforeAgentStartEvent = { systemPrompt: string[] };
	export type BeforeAgentStartResult = { systemPrompt: string[] } | undefined;
	export type SessionStopEvent = { stop_hook_active: boolean; signal?: AbortSignal };
	export type SessionStopResult =
		| {
				continue?: boolean;
				additionalContext?: string;
				decision?: "block";
				reason?: string;
		  }
		| undefined;
	export type HookResult =
		| { block: boolean; reason: string }
		| { content: ToolContent[] }
		| { additionalContext: string }
		| undefined;
	export type ExtensionAPI = {
		setLabel(label: string): void;
		getActiveTools(): string[];
		getAllTools(): Array<{ name: string; description: string; sourceInfo: { path: string; source: string } }>;
		typebox: {
			Type: {
				String(options?: Record<string, unknown>): unknown;
				Boolean(options?: Record<string, unknown>): unknown;
				Object(
					shape: Record<string, unknown>,
					options?: Record<string, unknown>,
				): unknown;
				Optional(schema: unknown): unknown;
				Array(items: unknown, options?: Record<string, unknown>): unknown;
			};
		};
		on(
			event: "tool_call" | "tool_result",
			fn: (event: ToolEvent, ctx: ToolCtx) => Promise<HookResult> | HookResult,
		): void;
		on(
			event: "session_start",
			fn: (event: Record<string, never>, ctx: ToolCtx) => Promise<void> | void,
		): void;
		on(
			event: "session_stop",
			fn: (
				event: SessionStopEvent,
				ctx: ToolCtx,
			) => Promise<SessionStopResult> | SessionStopResult,
		): void;
		on(
			event: "before_agent_start",
			fn: (
				event: BeforeAgentStartEvent,
				ctx: ToolCtx,
			) => Promise<BeforeAgentStartResult> | BeforeAgentStartResult,
		): void;
		registerTool(tool: {
			name: string;
			label: string;
			description: string;
			parameters: unknown;
			loadMode?: "essential" | "discoverable";
			approval?: "read" | "write" | "exec";
			execute(
				toolCallId: string,
				params: unknown,
				signal: AbortSignal | undefined,
				onUpdate: ((partial: ToolResult) => void) | undefined,
				ctx: ToolCtx,
			): Promise<ToolResult>;
		}): void;
		registerCommand(
			name: string,
			options: {
				description?: string;
				handler: (args: string, ctx: ToolCtx) => Promise<void> | void;
			},
		): void;
		sendMessage(
			message: { customType: string; content: string; display?: boolean },
			options?: { triggerTurn?: boolean; deliverAs?: "steer" | "followUp" | "nextTurn" | "aside" },
		): void;
	};
}
