import { appendFileSync, mkdtempSync, readFileSync, realpathSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { posix } from "node:path";
import { artifactReport } from "./docs-artifacts";
import { object, patterns, repoPath, TrackedTree, words } from "./docs-extras-input";

const adapterModes = ["disabled", "advisory", "ratcheted", "required"] as const;
type AdapterMode = typeof adapterModes[number];
type Run = {
	label: string;
	args: string[];
	mode: Exclude<AdapterMode, "disabled">;
	config?: string;
	metric?: string;
	findingExit?: number;
	findingPattern?: RegExp;
};
const adapters = ["rumdl", "vale", "lychee", "knip"];

function command(run: unknown, label: string): string[] {
	const args = typeof run === "string" ? words(run) : Array.isArray(run) ? run : undefined;
	if (!args?.length || !args.every(a => typeof a === "string" && !/[\x00-\x1f\x7f]/.test(a)) || !args[0] || args[0].startsWith("-")) {
		throw new Error(`${label}: expected one literal command (no shell expressions or ambiguous selectors)`);
	}
	return [...args];
}

function verifiers(value: unknown): Run[] {
	if (!Array.isArray(value)) throw new Error("docs.verifiers must be an array of required verifiers");
	const names = new Set<string>();
	return value.map(entry => {
		const verifier = object(entry);
		const name = verifier?.name;
		if (typeof name !== "string" || !/^[a-zA-Z0-9][\w.-]*$/.test(name) || verifier?.mode !== "required" || verifier.selector !== undefined) {
			throw new Error("docs.verifiers needs a name, literal run command and required mode; implicit selectors are unsupported");
		}
		if (names.has(name)) throw new Error(`docs example '${name}': ambiguous verifier name`);
		names.add(name);
		const label = `docs example '${name}'`;
		return { label, args: command(verifier.run, label), mode: "required" };
	});
}

function adapterRuns(value: unknown): Run[] {
	const config = object(value);
	if (!config) throw new Error("docs.adapters must be an object keyed by adapter name");
	const runs: Run[] = [];
	for (const name of Object.keys(config).sort()) {
		const label = `docs adapter '${name}'`;
		const entry = object(config[name]);
		const mode = entry?.mode as AdapterMode;
		if (!entry || !adapters.includes(name) || !adapterModes.includes(mode)) throw new Error(`${label}: unsupported adapter or mode`);
		if (mode === "disabled") continue;
		if (name === "lychee" && (mode !== "advisory" || entry.network !== true)) {
			throw new Error(`${label}: network checking requires advisory mode and network: true`);
		}
		const configPath = entry.config;
		if (typeof configPath !== "string" || configPath !== repoPath(configPath)) throw new Error(`${label}: expected an explicit tracked config path`);
		const args = command(entry.run, label);
		if (args[0] !== name || !args.slice(1).includes("{config}")) throw new Error(`${label}: run must start with ${name} and pass {config} as a separate argument`);
		const findingExit = entry.finding_exit ?? 1;
		if (typeof findingExit !== "number" || !Number.isInteger(findingExit) || findingExit < 1 || findingExit > 125) {
			throw new Error(`${label}: finding_exit must be an integer from 1 through 125`);
		}
		let findingPattern: RegExp | undefined;
		if (mode === "ratcheted") {
			if (typeof entry.finding_pattern !== "string" || !entry.finding_pattern.trim()) {
				throw new Error(`${label}: ratcheted mode requires finding_pattern matching one finding per output line`);
			}
			findingPattern = new RegExp(entry.finding_pattern);
			if (findingPattern.test("")) throw new Error(`${label}: finding_pattern must not match empty lines`);
		}
		runs.push({ label, args, mode, config: configPath, metric: `docs_${name}_candidates`, findingExit, findingPattern });
	}
	return runs;
}

function resolveCommand(tree: TrackedTree, root: string, program: string, path: string): string | undefined {
	if (program.includes("/")) {
		const tracked = program.replace(/^\.\//, "");
		if (tracked === repoPath(tracked) && tree.regularFile(tracked)) return posix.join(root, tracked);
	} else if (path) {
		const executable = Bun.which(program, { PATH: path, cwd: root });
		if (executable && !realpathSync(executable).startsWith(`${tree.root}/`)) return executable;
	}
}

function runCheck(tree: TrackedTree, run: Run, reporting: boolean): number {
	const unavailable = (reason: string) => {
		console.log(`${run.label}: UNVERIFIABLE — ${reason}`);
		return reporting ? 0 : 2;
	};
	if (run.config && !tree.regularFile(run.config)) return unavailable("configured file is not a tracked regular file");
	const temporaryRoot = realpathSync(tmpdir());
	if (temporaryRoot === tree.root || temporaryRoot.startsWith(`${tree.root}/`)) {
		return unavailable("temporary directory must be outside the evaluated repository");
	}
	const scratch = mkdtempSync(posix.join(temporaryRoot, "substrate-docs-"));
	try {
		const env: Record<string, string | undefined> = { ...process.env, LC_ALL: "C" };
		for (const name of ["BASH_ENV", "ENV", "REPO_ROOT", "SUBSTRATE_DIR", "CONFIG", "INVENTORY", "SUBSTRATE_FULL_INVENTORY",
			"SUBSTRATE_FILE_LIST", "METRICS", "CLAIMS", "LANGMAP", "BASELINE", "PWD", "OLDPWD", "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR"]) delete env[name];
		env.PATH = (process.env.PATH ?? "").split(":").filter(path => {
			if (!path.startsWith("/")) return false;
			try {
				const canonical = realpathSync(path);
				return tree.root !== canonical && !canonical.startsWith(`${tree.root}/`);
			} catch {
				return false;
			}
		}).join(":");
		const [program, ...args] = run.args;
		const executable = resolveCommand(tree, scratch, program, env.PATH ?? "");
		if (!executable) return unavailable(`required executable '${program}' is unavailable`);
		tree.copyTo(scratch);
		const argv = run.config ? args.map(arg => arg === "{config}" ? `./${run.config}` : arg) : args;
		const result = (() => {
			try {
				return Bun.spawnSync([executable, ...argv], { cwd: scratch, env, stdin: "ignore", stdout: "pipe", stderr: "pipe" });
			} catch {
				return undefined;
			}
		})();
		if (!result) return unavailable(`could not start '${program}'`);
		let candidates = 0;
		for (const stream of [result.stdout, result.stderr]) {
			const output = stream?.toString().trimEnd().replaceAll(`${scratch}/`, "").replaceAll(scratch, ".");
			if (output) console.log(output);
			if (output && run.findingPattern) {
				for (const line of output.split(/\r?\n/)) if (run.findingPattern.test(line)) candidates++;
			}
		}
		const status = result.exitCode;
		const finding = status === (run.findingExit ?? 1);
		if (result.signalCode || (!result.success && !finding)) return unavailable(`command exited ${result.signalCode ?? status}`);
		if (run.findingPattern && finding !== (candidates > 0)) return unavailable("finding_pattern does not agree with the command verdict");
		if (reporting) console.log(`${run.label}: ${finding ? "candidates reported" : "no candidates reported"}`);
		if (run.mode === "ratcheted" && !reporting) {
			const metrics = process.env.METRICS;
			if (!metrics) return unavailable("shared gate metrics path is missing");
			appendFileSync(metrics, `${JSON.stringify({ name: run.metric, value: candidates, dir: "lo" })}\n`);
			return 0;
		}
		if (finding && !reporting) {
			console.log(`${run.label}: ${run.config ? "findings reported" : "assertion failed"}`);
			return 1;
		}
		return 0;
	} finally {
		rmSync(scratch, { recursive: true, force: true });
	}
}

function surfaceReport(tree: TrackedTree, docs: Record<string, unknown>, value: unknown) {
	const budget = object(value);
	const maxFiles = budget?.max_files;
	const maxLines = budget?.max_file_lines;
	if (budget?.mode !== "review" || typeof maxFiles !== "number" || !Number.isSafeInteger(maxFiles) || maxFiles < 0 ||
		typeof maxLines !== "number" || !Number.isSafeInteger(maxLines) || maxLines < 0) {
		throw new Error("docs.surface_budget requires review mode and nonnegative max_files/max_file_lines");
	}
	const include = patterns(docs.include ?? [], "docs.include");
	const files = [...tree.paths].filter(path => /\.md$/i.test(path) && include.some(glob => glob.match(path)));
	console.log("\n## Documentation surface review\n");
	let exceeded = files.length > maxFiles;
	if (exceeded) console.log(`- Documentation surface grew beyond the reviewed file budget: ${files.length} files, budget ${maxFiles}.`);
	for (const path of files) {
		const content = tree.read(path);
		if (content === undefined) {
			console.log(`- ${path} - UNVERIFIABLE line count`);
			continue;
		}
		let count = content.length && !content.endsWith("\n") ? 1 : 0;
		for (let i = 0; i < content.length; i++) if (content[i] === "\n") count++;
		if (count > maxLines) {
			console.log(`- ${path} - documentation surface grew beyond the reviewed line budget: ${count} lines, budget ${maxLines}.`);
			exceeded = true;
		}
	}
	console.log(exceeded ? "Consolidate into an existing canonical page or explicitly approve a new budget." : `No budget growth reported (${files.length} included Markdown files).`);
}

function main(): number {
	const [action, root, configPath, inventory, flag, extra] = process.argv.slice(2);
	const gate = action === "verify" && flag === "--gate";
	if ((action !== "verify" && action !== "report") || !root || !configPath || !inventory ||
		(flag !== undefined && !gate) || extra !== undefined) {
		throw new Error("usage: docs-extras.ts verify|report REPO_ROOT CONFIG INVENTORY [--gate]");
	}
	const config = object(JSON.parse(readFileSync(configPath, "utf8")));
	if (!config) throw new Error("expected a repository configuration object");
	const docs = object(config.docs);
	if (config.docs !== undefined && !docs) throw new Error("docs must be an object");
	const reporting = action === "report";
	const adapter = docs?.adapters === undefined ? [] : adapterRuns(docs.adapters);
	const runs = reporting ? adapter : [
		...(docs?.verifiers === undefined ? [] : verifiers(docs.verifiers)),
		...adapter.filter(run => run.mode !== "advisory"),
	];
	const surface = docs?.surface_budget;
	if (!runs.length && (!reporting || (config.scripts === undefined && surface === undefined))) return 0;
	const tree = new TrackedTree(root, inventory);
	if (reporting) {
		if (config.scripts !== undefined) artifactReport(tree, config.scripts, docs);
		if (surface !== undefined && docs) surfaceReport(tree, docs, surface);
		if (runs.length) console.log("\n## Documentation adapters\n");
	}
	let rc = 0;
	for (const run of runs) rc = Math.max(rc, runCheck(tree, run, reporting));
	return gate && rc === 1 ? 10 : rc;
}

try {
	process.exitCode = main();
} catch (error) {
	console.error(`docs extras: ${error instanceof Error ? error.message : String(error)}`);
	process.exitCode = 2;
}
