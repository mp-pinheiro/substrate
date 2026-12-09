import { posix } from "node:path";
import { localLinkEdges } from "./docs-scan";
import { object, patterns, repoPath, TrackedTree, words } from "./docs-extras-input";

const providers = ["github-workflows", "justfile", "package-json", "literal-shell-source", "docs-local-links"];
const shells = ["bash", "sh"];
const interpreters = [...shells, "node", "bun", "python", "python3", "ruby", "perl"];

function directory(path: string): string {
	const parent = posix.dirname(path);
	return parent === "." ? "" : parent;
}

function* literalLines(body: string) {
	if (body.includes("<<")) return;
	let quote = "";
	let continued = false;
	for (const line of body.split(/\r?\n/)) {
		const independent = !quote && !continued;
		continued = false;
		for (let i = 0; i < line.length; i++) {
			const ch = line[i];
			if (ch === quote) quote = "";
			else if (quote !== "'" && ch === "\\") {
				if (++i === line.length) continued = true;
			} else if (!quote && ch === "#" && (i === 0 || /\s/.test(line[i - 1]))) break;
			else if (!quote && (ch === "'" || ch === '"' || ch === "`")) quote = ch;
		}
		if (independent && !quote && !continued) yield line;
	}
}

function literalTarget(command: string, dir: string, sourceOnly: boolean): string | undefined {
	const args = words(command.trim(), true);
	if (!args?.length) return;
	const name = args[0];
	if (name === "." || name === "source") {
		const path = args[args[1] === "--" ? 2 : 1];
		if (path?.includes("/") && !path.startsWith("-")) return repoPath(path, dir);
	} else if (!sourceOnly) {
		if (name.includes("/")) return repoPath(name, dir);
		if (interpreters.includes(name)) {
			const script = args[args[1] === "--" ? 2 : 1];
			if (script && !script.startsWith("-")) return repoPath(script, dir);
		}
	}
}

function addCommands(body: string, dir: string, add: (path: string | undefined) => void) {
	for (const line of literalLines(body)) {
		if (/\b(?:cd|pushd|popd)\s/.test(line)) break;
		add(literalTarget(line, dir, false));
	}
}

function workflow(body: string, add: (path: string | undefined) => void) {
	const config = object(Bun.YAML.parse(body));
	const root = object(object(config?.defaults)?.run);
	for (const jobValue of Object.values(object(config?.jobs) ?? {})) {
		const job = object(jobValue);
		const defaults = object(object(job?.defaults)?.run);
		if (!Array.isArray(job?.steps)) continue;
		for (const stepValue of job.steps) {
			const step = object(stepValue);
			if (typeof step?.run !== "string") continue;
			const shell = step.shell ?? defaults?.shell ?? root?.shell ?? "bash";
			const dir = step["working-directory"] ?? defaults?.["working-directory"] ?? root?.["working-directory"] ?? ".";
			if (typeof shell !== "string" || !shells.includes(shell) || typeof dir !== "string" || /[$`{}]/.test(dir)) continue;
			const base = repoPath(dir);
			if (base) addCommands(step.run, base === "." ? "" : base, add);
		}
	}
}

function recipes(body: string, dir: string, add: (path: string | undefined) => void) {
	if (/^\s*set\s+(?:windows-)?shell\b/m.test(body)) return;
	for (const part of body.split(/^(?=\S)/m)) {
		const eol = part.indexOf("\n");
		if (eol < 0 || !/^[\w-]+(?:\s+[^:=]+)?:(?!=)/.test(part.slice(0, eol))) continue;
		const recipe = part.slice(eol + 1);
		if (/^\s*#!/.test(recipe)) continue;
		for (const line of literalLines(recipe)) {
			if (/^\s/.test(line)) add(literalTarget(line.trimStart().replace(/^[@-](?=\S)/, ""), dir, false));
		}
	}
}

export function artifactReport(tree: TrackedTree, scripts: unknown, docs: Record<string, unknown> | undefined) {
	const rules = object(scripts);
	if (!rules) throw new Error("scripts must be an object");
	const include = patterns(rules.include, "scripts.include");
	if (!Array.isArray(rules.providers) || !rules.providers.every(name => typeof name === "string" && providers.includes(name))) {
		throw new Error("scripts.providers contains an unsupported provider");
	}
	const enabled = new Set(rules.providers);
	if (!Array.isArray(rules.roots)) throw new Error("scripts.roots must be an array of paths with reasons");
	const reached = new Set<string>();
	const pending: string[] = [];
	const add = (path: unknown) => {
		if (typeof path === "string" && tree.paths.has(path) && !reached.has(path)) {
			reached.add(path);
			pending.push(path);
		}
	};
	for (const item of rules.roots) {
		const path = object(item)?.path;
		const reason = object(item)?.reason;
		if (typeof path !== "string" || !tree.paths.has(path) || reached.has(path) || typeof reason !== "string" || !reason.trim()) {
			throw new Error("scripts.roots needs unique tracked paths with nonempty reasons");
		}
		add(path);
	}

	console.log("\n## Script and artifact reachability\n");
	console.log("Candidates are paths not reached from a modeled root. This does not establish whether a path is used.\n");
	for (const path of tree.paths) {
		const isWorkflow = enabled.has("github-workflows") && /^\.github\/workflows\/[^/]+\.ya?ml$/.test(path);
		const isPackage = enabled.has("package-json") && posix.basename(path) === "package.json";
		const isJustfile = enabled.has("justfile") && /^\.?justfile$/i.test(posix.basename(path));
		if (!isWorkflow && !isPackage && !isJustfile) continue;
		try {
			const content = tree.read(path);
			if (content === undefined) throw new Error();
			if (isWorkflow) workflow(content, add);
			else if (isJustfile) recipes(content, directory(path), add);
			else {
				const entries = object(object(JSON.parse(content))?.scripts);
				for (const script of Object.values(entries ?? {})) {
					if (typeof script === "string") addCommands(script, directory(path), add);
				}
			}
		} catch {
			console.log(`- ${path} - UNVERIFIABLE provider input`);
		}
	}

	let links: Map<string, Set<string>> | undefined;
	if (enabled.has("docs-local-links")) {
		try {
			links = localLinkEdges(tree.root, [...tree.paths], docs);
			if (Array.isArray(docs?.entrypoints)) for (const path of docs.entrypoints) add(path);
			if (Array.isArray(docs?.standalone)) for (const entry of docs.standalone) add(object(entry)?.path);
		} catch {
			console.log("- docs-local-links - UNVERIFIABLE provider input");
		}
	}
	for (let i = 0; i < pending.length; i++) {
		const path = pending[i];
		for (const target of links?.get(path) ?? []) add(target);
		if (!enabled.has("literal-shell-source") || !["", ".sh", ".bash"].includes(posix.extname(path))) continue;
		const content = tree.read(path);
		if (content === undefined || (!/\.(?:ba)?sh$/.test(path) && !/^#![^\n]*\b(?:ba)?sh\b/.test(content))) continue;
		for (const line of literalLines(content)) {
			if (/\b(?:cd|pushd|popd)\s/.test(line)) break;
			add(literalTarget(line, "", true));
		}
	}
	let count = 0;
	for (const path of tree.paths) {
		if (!reached.has(path) && include.some(glob => glob.match(path))) {
			console.log(`- ${path} - no supported inbound reference observed from a modeled root`);
			count++;
		}
	}
	if (!count) console.log("No candidates under the configured providers and roots.");
}
