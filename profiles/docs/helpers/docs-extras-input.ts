import { copyFileSync, lstatSync, mkdirSync, readFileSync, realpathSync } from "node:fs";
import { posix } from "node:path";

export function object(value: unknown): Record<string, unknown> | undefined {
	return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
}

export function words(line: string, comments = false): string[] | undefined {
	const result: string[] = [];
	let word = "";
	let started = false;
	let quote = "";
	for (let i = 0; i < line.length; i++) {
		const ch = line[i];
		if (ch === "\n" || ch === "\r" || ch === "\0") return;
		if (ch === quote) {
			quote = "";
		} else if (quote === "'") {
			word += ch;
		} else if (ch === "\\") {
			const next = line[++i];
			if (!next || next === "\n" || next === "\r" || next === "\0") return;
			word += quote && !'"\\$`'.includes(next) ? `\\${next}` : next;
			started = true;
		} else if (ch === "$" || ch === "`") {
			return;
		} else if (quote) {
			word += ch;
		} else if (ch === '"' || ch === "'") {
			quote = ch;
			started = true;
		} else if (ch === " " || ch === "\t") {
			if (started) result.push(word);
			word = "";
			started = false;
		} else if (comments && ch === "#" && !started) {
			break;
		} else if (";|&<>()[*?~".includes(ch)) {
			return;
		} else {
			word += ch;
			started = true;
		}
	}
	if (quote) return;
	if (started) result.push(word);
	return result;
}

export function repoPath(path: string, dir = ""): string | undefined {
	if (!path || /[\\\x00-\x1f\x7f:]/.test(path) || path.startsWith("/")) return;
	const normalized = posix.normalize(dir ? `${dir}/${path}` : path).replace(/\/$/, "");
	if (normalized !== ".." && !normalized.startsWith("../") && !normalized.split("/").includes(".git")) return normalized;
}

export function patterns(value: unknown, label: string) {
	if (!Array.isArray(value) || !value.every(v => typeof v === "string" && v === repoPath(v) && v !== ".")) {
		throw new Error(`${label} must be an array of repository-relative globs`);
	}
	return value.map(v => new Bun.Glob(v));
}

export class TrackedTree {
	readonly root: string;
	readonly paths: Set<string>;

	constructor(root: string, inventory: string) {
		this.root = realpathSync(root);
		this.paths = new Set(readFileSync(inventory, "utf8").split("\n").filter(Boolean).sort());
		for (const path of this.paths) {
			if (path !== repoPath(path) || path === ".") throw new Error("invalid repository path in docs inventory");
		}
	}

	regularFile(path: string): string | undefined {
		if (!this.paths.has(path)) return;
		const file = posix.join(this.root, path);
		if (lstatSync(file, { throwIfNoEntry: false })?.isFile() && realpathSync(file) === file) return file;
	}

	read(path: string): string | undefined {
		const file = this.regularFile(path);
		if (file) return readFileSync(file, "utf8");
	}

	copyTo(destination: string) {
		for (const path of this.paths) {
			const file = this.regularFile(path);
			if (!file) continue;
			const target = posix.join(destination, path);
			mkdirSync(posix.dirname(target), { recursive: true });
			copyFileSync(file, target);
		}
	}
}
