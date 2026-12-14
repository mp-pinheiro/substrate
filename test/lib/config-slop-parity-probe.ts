import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { bootProbe } from "./pi-probe";

const [kit, intentRepo, repairRepo] = process.argv.slice(2);
const probe = await bootProbe(join(kit, "core/omp/substrate-quality.ts"));

function assert(ok: unknown, detail: string): asserts ok {
	if (!ok) throw new Error(detail);
}

type HookRun = { status: number | null; stdout: string; stderr: string };

function engineHook(repo: string, name: string, payload: object, ...args: string[]): HookRun {
	const r = Bun.spawnSync([process.env.SUBSTRATE_ENGINE_BIN!, "hook", name, ...args], {
		cwd: repo,
		stdin: new TextEncoder().encode(JSON.stringify({ ...payload, cwd: repo })),
		stdout: "pipe", stderr: "pipe",
	});
	const stdout = r.stdout.toString();
	const stderr = r.stderr.toString().trimEnd();
	return { status: r.exitCode, stdout, stderr };
}

type Level = "allow" | "ask" | "warn" | "block";
type Verdict = { level: Level; reason: string };
let callID = 0;

function claudeVerdict(label: string, result: HookRun): Verdict {
	if (result.status === 2 && !result.stdout && result.stderr) return { level: "block", reason: result.stderr };
	if (result.status === 0 && !result.stdout && !result.stderr) return { level: "allow", reason: "" };
	if (result.status === 0 && result.stdout) {
		const output = JSON.parse(result.stdout);
		const ask = output.hookSpecificOutput?.permissionDecisionReason;
		if (output.hookSpecificOutput?.permissionDecision === "ask" && typeof ask === "string" && !result.stderr) {
			return { level: "ask", reason: ask };
		}
		const reason = output.hookSpecificOutput?.additionalContext;
		assert(typeof reason === "string" && !output.hookSpecificOutput.permissionDecision &&
			(!result.stderr || result.stderr === reason), `${label}: unexpected Claude warning ${JSON.stringify(result)}`);
		return { level: "warn", reason };
	}
	throw new Error(`${label}: unexpected Claude verdict ${JSON.stringify(result)}`);
}

function compare(label: string, claude: Verdict, omp: Verdict, level: Level, contains: string) {
	assert(claude.level === level && claude.reason.includes(contains), `${label}: Claude verdict ${JSON.stringify(claude)}`);
	assert(omp.level === claude.level && omp.reason === claude.reason,
		`${label}: omp ${JSON.stringify(omp)} differs from Claude ${JSON.stringify(claude)}`);
}

function fixture(repo: string) {
	const ctx = probe.context(repo, { hasUI: true, approve: true }, `config-slop-${repo}`);
	const configPath = join(repo, "substrate.json");
	const config = JSON.parse(readFileSync(configPath, "utf8"));
	const js = readFileSync(join(repo, "lib.js"), "utf8");
	const langmapPath = join(repo, ".substrate", "langmap.json");
	const langmap = JSON.parse(readFileSync(langmapPath, "utf8"));

	async function pre(label: string, target: string, content: string, level: Level, contains: string) {
		const claude = claudeVerdict(label, engineHook(repo, "protect-paths", {
			hook_event_name: "PreToolUse", permission_mode: "default", tool_name: "Write",
			tool_input: { file_path: join(repo, target), content },
		}));
		const numPrompts = probe.prompts.length;
		const numNotices = probe.notifications.length;
		const results = await probe.callAll("tool_call", {
			toolName: "write", toolCallId: `config-slop-${callID++}`, input: { path: target, content },
		}, ctx) as { block?: boolean; reason?: string; additionalContext?: string }[];
		const blocks = results.filter((value) => value.block);
		const asks = probe.prompts.slice(numPrompts);
		const warnings = probe.notifications.slice(numNotices).filter(({ type }) => type === "warning");
		assert(asks.length + blocks.length + warnings.length <= 1,
			`${label}: unexpected omp prompts, warnings or blocks: ${JSON.stringify({ asks, blocks, warnings })}`);
		const omp: Verdict = blocks.length ? { level: "block", reason: blocks[0].reason ?? "" } :
			asks.length ? { level: "ask", reason: asks[0].message } :
			warnings.length ? { level: "warn", reason: warnings[0].message } : { level: "allow", reason: "" };
		compare(`${label} before write`, claude, omp, level, contains);
	}

	async function post(label: string, target: string, content: string, level: Level, contains: string) {
		const path = join(repo, target);
		const before = readFileSync(path);
		const session = `config-slop-post-${callID++}`;
		const claudeSession = `${session}-claude`;
		const started = engineHook(repo, "agent-lifecycle", { session_id: claudeSession, hook_event_name: "SessionStart" }, "start");
		assert(started.status === 0, `${label}: could not start the Claude session: ${started.stderr}`);
		const postCtx = probe.context(repo, { hasUI: true, approve: true }, session);
		const event = { ...probe.writeEvent(session, target), toolName: "bash", input: { command: "sh render" } };
		await probe.callAll("before_agent_start", { systemPrompt: [] }, postCtx);
		await probe.callAll("tool_call", event, postCtx);
		writeFileSync(path, content);
		try {
			const claude = claudeVerdict(label, engineHook(repo, "changed-files-scan", {
				hook_event_name: "PostToolUse", session_id: claudeSession, tool_name: "Bash", tool_input: { command: "sh render" },
			}));
			const report = await probe.resultAll(event, postCtx) as
				{ content?: { text: string }[] } | null;
			const notices = report?.content?.slice(1).map(({ text }) => text) ?? [];
			const [banner, ...body] = notices[0]?.trimStart().split("\n") ?? [];
			const ompLevel = banner === "[substrate — fix before proceeding]" ? "block" :
				banner === "[substrate — non-blocking warning]" ? "warn" : "allow";
			assert(notices.length === (ompLevel === "allow" ? 0 : 1), `${label}: unexpected omp report ${JSON.stringify(report)}`);
			compare(`${label} after write`, claude, { level: ompLevel, reason: body.join("\n") }, level, contains);
		} finally {
			writeFileSync(path, before);
		}
	}

	async function blocked(label: string, target: string, text: string, finding: string) {
		await pre(label, target, text, "block", finding);
		await post(label, target, text, "block", finding);
	}

	return { config, configPath, js, langmap, langmapPath, pre, post, blocked };
}

const intent = fixture(intentRepo);
const artifact = "/**\n *\n * The trace contains oaicite.\n */\n";
const docFinding = "lib.js:3: prose/artifacts: chat-citation: oaicite";
const guide = "The revised output references oaicite again.\n";
const guideFinding = "guide.md:1: prose/artifacts: chat-citation: oaicite";
const rationale = (js: string) => "//" + " Driver timeout is in milliseconds.\n" + js;
await intent.blocked("doc comment source location", "lib.js", artifact + intent.js, docFinding);

writeFileSync(intent.configPath, JSON.stringify({ ...intent.config, comment: { policy: "directives", doc_comments: "allowed" } }));
await intent.pre("same-change policy switch", "lib.js", rationale(intent.js), "allow", "");
await intent.post("same-change policy switch", "lib.js", rationale(intent.js), "allow", "");
await intent.blocked("same-change policy switch", "lib.js", artifact + intent.js, docFinding);

writeFileSync(intent.configPath, JSON.stringify({ ...intent.config, scopes: { "lib.js": { profiles: ["docs"] } } }));
await intent.blocked("same-change scope exclusion", "lib.js", artifact + intent.js, docFinding);
const markedSource = "//" + " The API retries after a deploy. gate:allow-comment\n" + intent.js;
await intent.pre("marker in a newly excluded scope", "lib.js", markedSource, "ask", "new gate:allow-comment at lib.js:1");
await intent.post("marker in a newly excluded scope", "lib.js", markedSource, "warn", "Warning: new gate:allow-comment at lib.js:1");
writeFileSync(intent.configPath, JSON.stringify(intent.config));

writeFileSync(intent.langmapPath, JSON.stringify({
	...intent.langmap, ".js": { mode: "exempt", profile: "base" }, ".md": { mode: "exempt", profile: "docs" },
}));
await intent.blocked("same-change source claim exemption", "lib.js", artifact + intent.js, docFinding);
await intent.blocked("same-change Markdown claim exemption", "guide.md", guide, guideFinding);
const markedGuide = "The revised output references oaicite again. <!-- gate:allow-prose -->\n";
await intent.pre("marker in a newly exempt claim", "guide.md", markedGuide, "ask", "new gate:allow-prose at guide.md:1");
await intent.post("marker in a newly exempt claim", "guide.md", markedGuide, "warn", "Warning: new gate:allow-prose at guide.md:1");

writeFileSync(intent.langmapPath, JSON.stringify({
	...intent.langmap,
	".sh": { ...intent.langmap[".sh"], markers: ["//"] },
	".md": { mode: "line", profile: "docs", markers: ["%%"] },
}));
const script = readFileSync(join(intentRepo, "target.sh"), "utf8") + "#" + " TODO: wire the retry hack later\n";
await intent.blocked("same-change source markers", "target.sh", script, "target.sh:2: todo-chatter:");
await intent.blocked("same-change Markdown claim mode", "guide.md", guide, guideFinding);
writeFileSync(intent.langmapPath, JSON.stringify(intent.langmap));

writeFileSync(intent.configPath, JSON.stringify({ ...intent.config, prose: { includes: ["guide.md"] } }));
await intent.blocked("invalid candidate prose key", "guide.md", guide, 'prose: unknown key "includes"');

writeFileSync(intent.configPath, JSON.stringify({ ...intent.config, comment: { ...intent.config.comment, task_format: "^(TODO --|FIXME —) " } }));
await intent.blocked("invalid reference-free task separator", "target.sh", script.replace("TODO:", "TODO --"),
	"comment.task_format must require a task reference");

const repair = fixture(repairRepo);
writeFileSync(repair.configPath, JSON.stringify({ ...repair.config, comment: { policy: "intent" } }));
await repair.pre("invalid committed configuration", "lib.js", rationale(repair.js), "warn", "committed substrate.json is invalid");
await repair.post("invalid committed configuration", "lib.js", rationale(repair.js), "warn", "committed substrate.json is invalid");
await repair.blocked("candidate still judges a repair against invalid policy", "lib.js", artifact + repair.js, docFinding);
