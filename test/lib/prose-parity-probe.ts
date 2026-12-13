import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { bootProbe } from "./pi-probe";

const [kit, root, scenario] = process.argv.slice(2);
const probe = await bootProbe(join(kit, "core/omp/substrate-quality.ts"));
const context = probe.context(root, { hasUI: true, approve: true }, `prose-${scenario}`);
const headless = probe.context(root, { hasUI: false, approve: false }, `prose-${scenario}-headless`);
const engine = process.env.SUBSTRATE_ENGINE_BIN!;
const decoder = new TextDecoder();
const marker = "<!-- gate:allow-prose -->";
const citation = ":contentReference[oaicite:7]{index=2}";
const technicalMessages = [
	"fix(fhir): follow contentReference when expanding",
	"feat(hook): flag the session as an AI agent",
	"fix(router): pick the replica based on available information",
	"docs(contributing): tell readers to feel free to open drafts",
	"fix(router): pick the replica by latency\n\nThe router picks the replica with the lowest latency\nbased on available information from the health checks.",
	"fix(router): pick the replica by latency\n\nThe router picks the replica with the lowest latency, based on available information from the health checks.",
	"docs(contributing): explain drafts\n\nTell contributors that they can\nfeel free to open a draft pull request before review.",
	"fix(hook): label the session\n\nThe extension runs the tool\nas an AI agent, so the read note names the policy.",
];

const boundaryMessages: [string, string][] = [
	["fix: keep retries\n\n- adjust the retry count\nCertainly! The parser now handles tabs.", "prose/chatbot-voice: opener"],
	["fix: keep retries\n\nNotes for reviewers:\nFeel free to ask for a revision.", "prose/chatbot-voice: offer"],
	["fix: keep retries\nAs an AI assistant, I cannot run the tests.", "prose/chatbot-voice: assistant-identity"],
];

type HookResult = { code: number | null; stdout: string; stderr: string };
type OmpOutcome = { blocks: unknown[]; warnings: unknown[]; asks: string[] };

function assert(ok: unknown, label: string): asserts ok {
	if (!ok) throw new Error(label);
}

function run(args: string[], payload?: object): HookResult {
	const result = Bun.spawnSync([engine, ...args], {
		cwd: root,
		stdout: "pipe", stderr: "pipe",
		stdin: payload === undefined ? "ignore" : new TextEncoder().encode(JSON.stringify(payload)),
	});
	return { code: result.exitCode, stdout: decoder.decode(result.stdout), stderr: decoder.decode(result.stderr) };
}

function claude(hook: string, tool: string, input: object, mode = "default") {
	return run(["hook", hook], { hook_event_name: "PreToolUse", tool_name: tool, tool_input: input, permission_mode: mode, cwd: root });
}

let sequence = 0;
async function omp(toolName: string, input: object, ctx = context): Promise<OmpOutcome> {
	const start = probe.prompts.length;
	const output = await probe.callAll("tool_call", { toolName, toolCallId: `prose-call-${++sequence}`, input }, ctx);
	const blocks = output.flatMap((item) => item && typeof item === "object" && "block" in item && item.block === true
		? ["reason" in item ? item.reason : undefined] : []);
	const warnings = output.filter((item) => item && typeof item === "object" && "additionalContext" in item);
	return { blocks, warnings, asks: probe.prompts.slice(start).map(({ message }) => message) };
}

function pairedBlock(label: string, hook: HookResult, other: OmpOutcome, ...details: string[]) {
	assert(hook.code === 2 && hook.stdout === "" && details.every((detail) => hook.stderr.includes(detail)),
		`${label}: expected Claude refusal with ${JSON.stringify(details)}, got ${JSON.stringify(hook)}`);
	assert(other.blocks[0] === hook.stderr.trimEnd() && other.asks.length === 0 && other.warnings.length === 0,
		`${label}: Claude stderr differs from omp block: ${JSON.stringify({ hook, other })}`);
}

if (scenario === "markdown") {
	const guide = join(root, "guide.md");
	const original = readFileSync(guide, "utf8");
	async function check(label: string, text: string, details: string[] = [], edit = false) {
		const input = edit ? { old_string: readFileSync(guide, "utf8"), new_string: text } : { content: text };
		const hook = claude("protect-paths", edit ? "Edit" : "Write", { ...input, file_path: guide });
		const other = await omp(edit ? "edit" : "write", { ...input, path: guide });
		if (details.length > 0) {
			pairedBlock(label, hook, other, ...details);
		} else {
			assert(hook.code === 0 && hook.stderr === "" && hook.stdout === "", `${label}: Claude did not silently allow: ${JSON.stringify(hook)}`);
			assert(!other.blocks.length && !other.asks.length && !other.warnings.length, `${label}: omp did not silently allow: ${JSON.stringify(other)}`);
		}
	}
	const hit = (line: number, rule = "chat-citation") => `guide.md:${line}: prose/artifacts: ${rule}:`;
	await check("literal unclosed inline comment", `Type <!-- to start.\n\nThe entry contains ${citation}.\n`, [hit(3)], true);
	await check("literal inline comment before heading", `Text <!-- ${citation}\n# Heading\n${citation} --> and more.\n`, [hit(1), hit(3)]);
	await check("list-item indented code and inert marker", `1. Install:\n\n        curl /{{VERSION}} ${marker}\n`);
	await check("indented code after heading, fence, or break", "# Install\n    curl /{{VERSION}}\n```\nexample\n```\n    curl /{{VERSION}}\nInstall below.\n***\n    curl /{{VERSION}}\n");
	await check("bare identifier", "The contentReference element points at another element.\n");
	await check("one-token footnote body", `The entry stops here.[^1]\n\n[^1]: ${citation}\n`, [hit(3)]);
	await check("undefined adjacent references", "Read [3†source][5†source].\n", [`${hit(1)} [3†source]`, `${hit(1)} [5†source]`]);
	await check("resolved forward reference", "Read [the entry][OAICITE].\n\n[oaicite]: /entry\n");
	await check("placeholder spanning an inline code span", "TBD, see `release.md`.\n", [hit(1, "placeholder")]);
	await check("another raw end tag closes a raw block", `<pre>\n${citation}\n</script>\nThe entry has ${citation}.\n`, [hit(4)]);
	await check("unescaped table pipe breaks a code span", `| a | b |\n| - | - |\n| \`x | ${citation} | y\` |\n`, [hit(3)]);
	await check("list context survives a lazy line", `- Read the file.\nThe next step follows.\n  \`\`\`\n  ${citation}\nOutside the list ${citation}.\n`, [hit(5)]);
	await check("documented Markdown citation label", "The entry shows [oai_citation:0‡IMDb](https://www.imdb.com/name/nm0947835/).\n", [`${hit(1)} oai_citation:0‡IMDb`]);
	await check("indented list and fence stay in a lazy quote", `> The reply had sources:\n    - turn0search3 shows the latency.\n    \`\`\`\n    ${citation}\n`);
	const artifacts = [
		`^[See the entry.]({"attribution":{"attributableIndex":"1009-1"}})`,
		"【29†L582-L589】", "[attached_file:1]", "[web:1]", "\uEA010\uEA02",
	];
	for (const token of artifacts) {
		await check(`documented citation ${token}`, `The entry contains ${token}.\n`, [hit(1)]);
	}
	try {
		writeFileSync(guide, `|Read|Entry|\n|-|-|\n|Parse|${citation}|\n`);
		await check("table padding does not create a finding", `| Read | Entry |\n| - | - |\n| Parse | ${citation} |\n`, [], true);
		await check("edited table row is new", `| Read | Entry |\n| - | - |\n| Write | ${citation} |\n`, [hit(3)], true);
		const referenced = `See [the guide.] The entry contains ${citation}.`;
		const definition = "\n\n[the guide.]: /guide\n";
		writeFileSync(guide, referenced + "\n");
		await check("new link definition leaves the grandfathered sentence unchanged", referenced + definition, [], true);
		writeFileSync(guide, `${referenced} ${marker}\n`);
		await check("new link definition does not re-ask for a marker", `${referenced} ${marker}` + definition, [], true);
		const row = `| Parse | ${citation} | old |\n`;
		writeFileSync(guide, "| Step | Entry | Note |\n| - | - | - |\n" + row);
		await check("fewer columns do not make an unchanged row new", "| Step | Entry |\n| - | - |\n" + row, [], true);
	} finally {
		writeFileSync(guide, original);
	}
	async function checkMarker(content: string, line: number) {
		const answer = claude("protect-paths", "Write", { file_path: guide, content });
		assert(answer.code === 0 && answer.stderr === "" && answer.stdout, `Claude did not ask to approve the marker: ${JSON.stringify(answer)}`);
		const ask = JSON.parse(answer.stdout).hookSpecificOutput;
		const other = await omp("write", { path: guide, content });
		assert(ask?.permissionDecision === "ask" && String(ask.permissionDecisionReason).includes(`new gate:allow-prose at guide.md:${line}`) &&
			other.asks.length === 1 && other.asks[0] === ask.permissionDecisionReason && !other.blocks.length,
			`marker ask differs: ${JSON.stringify({ answer, other })}`);
		pairedBlock("marker with no approval surface", claude("protect-paths", "Write", { file_path: guide, content }, "dontAsk"),
			await omp("write", { path: guide, content }, headless), ask.permissionDecisionReason, "This session cannot ask the user");
	}
	await checkMarker(`The entry has ${citation}. ${marker}\n`, 1);
	await checkMarker(`| Step | Entry |\n| --- | --- |\n| Parse | ${citation} | ${marker}\n`, 3);
} else if (scenario === "checkpoint") {
	const path = join(root, "target.sh");
	for (const [i, message] of technicalMessages.entries()) {
		writeFileSync(path, `printf "cli-${i}\\n"\n`);
		const result = run(["checkpoint", "--message", message, "--path", "target.sh"]);
		assert(result.code === 0 && (result.stdout + result.stderr).includes("checkpoint complete:"), `CLI refused an ordinary commit: ${JSON.stringify(result)}`);
	}
	await probe.callAll("session_start", {}, context);
	async function own(i: number) {
		await probe.runTool(probe.writeEvent(`checkpoint-${i}`, path), context, () => writeFileSync(path, `printf "pair-${i}\\n"\n`));
	}
	const rejected: [string, string][] = [
		["fix(parser)!: Certainly! The parser has a length limit.", "prose/chatbot-voice: opener: Certainly!"],
		...boundaryMessages,
	];
	await own(0);
	for (const [i, [message, detail]] of rejected.entries()) {
		const hook = run(["checkpoint", "--message", message, "--path", "target.sh"]);
		assert(hook.code === 2 && hook.stderr.includes(detail), `CLI checkpoint did not refuse ${JSON.stringify(message)}: ${JSON.stringify(hook)}`);
		const request = await probe.tools.substrate_checkpoint.execute(`blocked-${i}`, { message }, undefined, undefined, context);
		const text = Array.isArray(request.content) ? request.content[0]?.text : undefined;
		assert(request.isError === true && text === hook.stderr.trimEnd(), `checkpoint refusal differs: ${JSON.stringify({ hook, request })}`);
	}
	for (let i = 0; i < technicalMessages.length; i++) {
		await own(i + 1);
		const result = await probe.tools.substrate_checkpoint.execute(`allowed-${i}`, { message: technicalMessages[i] }, undefined, undefined, context);
		const receipt = result.details;
		assert(!result.isError && receipt && typeof receipt === "object" && "status" in receipt && receipt.status === "passed",
			`omp refused an ordinary commit: ${JSON.stringify(result)}`);
	}
} else {
	const inspect = (message: string) => ({ command: `jj describe -m '${message}'` });
	const messages: [string, string][] = scenario === "strict"
		? [
			["fix(api): leverage the cache for retries", "prose/vocabulary: ai-word"],
			["fix(api): retry once — not twice", "prose/typography: em-dash"],
			["fix(api): TBD, see `release.md`.", "prose/artifacts: placeholder"],
		]
		: [
			["fix(parser): Certainly! The parser has a length limit.", "prose/chatbot-voice: opener"],
			["fix(api): As an AI, I cannot read the logs.", "prose/chatbot-voice: assistant-identity"],
			["fix(api): Based on available information, the parser stopped.", "prose/chatbot-voice: availability"],
			["fix(api): Feel free to ask for a revision.", "prose/chatbot-voice: offer"],
			["fix: keep retries\n\nAs an AI assistant, I cannot run the tests.", "prose/chatbot-voice: assistant-identity"],
			["fix: keep retries\n\nI am sorry, but as an AI, I cannot run the tests.", "prose/chatbot-voice: assistant-identity"],
			["fix: keep retries\n\nAs an AI developed by OpenAI, I cannot run the tests.", "prose/chatbot-voice: assistant-identity"],
			["fix: keep retries\n\nAs an AI model, I do not have access to the logs.", "prose/chatbot-voice: assistant-identity"],
			["fix: keep retries\n\nIf you have any questions, feel free to reach out.", "prose/chatbot-voice: offer"],
			["fix: keep retries\n\nThe timeout, based on available information, is 30 seconds.", "prose/chatbot-voice: availability"],
			...boundaryMessages,
		];
	for (const [message, detail] of messages) {
		const input = inspect(message);
		const convention = claude("enforce-conventional-commits", "Bash", input);
		assert(convention.code === 0 && convention.stdout === "" && convention.stderr === "",
			`${message}: Claude's message hook duplicated the protect-command refusal: ${JSON.stringify(convention)}`);
		pairedBlock(message, claude("protect-command", "Bash", input), await omp("bash", input), "checkpoint transaction", detail);
	}
	if (scenario === "bash") {
		for (const message of technicalMessages) {
			const input = inspect(message);
			const convention = claude("enforce-conventional-commits", "Bash", input);
			assert(convention.code === 0 && convention.stdout === "" && convention.stderr === "",
				`message policy refused an ordinary commit: ${JSON.stringify(convention)}`);
			const guard = claude("protect-command", "Bash", input);
			assert(!guard.stderr.includes("prose/"), `command guard refused ordinary message wording: ${JSON.stringify(guard)}`);
			pairedBlock(message, guard, await omp("bash", input), "checkpoint transaction");
		}
	}
}
