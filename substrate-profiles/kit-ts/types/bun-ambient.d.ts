// runtime globals for the kit's TS check — Bun host + the node builtins the
// extension imports; the omp SDK itself resolves from the installed package
// (falling back to types/pi-surface.d.ts when absent — see 71-kit-tsc.sh)
// stdout/stderr are required "pipe" literals: real Bun defaults stderr to
// "inherit", which makes Subprocess.stderr undefined at runtime.
declare const Bun: {
	spawn(
		cmd: string[],
		opts: {
			cwd?: string;
			stdin?: "ignore" | "inherit" | "pipe" | ArrayBufferView;
			stdout: "pipe";
			stderr: "pipe";
			signal?: AbortSignal;
			detached?: boolean;
			env?: Record<string, string | undefined>;
		},
	): {
		pid: number;
		stdout: ReadableStream<Uint8Array>;
		stderr: ReadableStream<Uint8Array>;
		exited: Promise<number>;
		kill(): void;
	};
	spawnSync(cmd: string[], opts: {
		cwd: string;
		env?: Record<string, string | undefined>;
		stdin: "ignore" | ArrayBufferView;
		stdout: "pipe";
		stderr: "pipe";
	}): {
		stdout: Uint8Array;
		stderr: Uint8Array;
		exitCode: number;
		success: boolean;
		signalCode?: string | number;
	};
	which(bin: string, opts: { PATH: string; cwd: string }): string | null;
	Glob: new (pattern: string) => { match(path: string): boolean };
	YAML: { parse(source: string): unknown };
	JSONC: { parse(source: string): unknown };
};

declare const process: {
	argv: string[];
	cwd(): string;
	env: Record<string, string | undefined>;
	exitCode: number | undefined;
	exit(code?: number): never;
	pid: number;
	kill(pid: number, signal?: string): boolean;
};

interface ImportMeta {
	readonly main: boolean;
}

declare module "node:fs" {
	export function readFileSync(path: string | number, encoding: string): string;
	export function readFileSync(path: string): Uint8Array;
	export function readdirSync(path: string, options: { withFileTypes: true }): Array<{
		name: string;
		isDirectory(): boolean;
		isFile(): boolean;
	}>;
	interface Stats {
		isDirectory(): boolean;
		isFile(): boolean;
		isSymbolicLink(): boolean;
	}
	export function lstatSync(path: string): Stats;
	export function lstatSync(path: string, options: { throwIfNoEntry: false }): Stats | undefined;
	export function readlinkSync(path: string): string;
	interface BigIntStats extends Stats {
		ino: bigint;
		mtimeNs: bigint;
		ctimeNs: bigint;
	}
	export function statSync(path: string): Stats;
	export function statSync(path: string, options: { throwIfNoEntry: false }): Stats | undefined;
	export function statSync(path: string, options: { bigint: true; throwIfNoEntry: false }): BigIntStats | undefined;
	export function realpathSync(path: string): string;
	export namespace realpathSync {
		function native(path: string): string;
	}
	export function existsSync(path: string): boolean;
	export function mkdirSync(path: string, options?: { recursive?: boolean; mode?: number }): string | undefined;
	export function writeFileSync(path: string, data: string | Uint8Array, options?: { mode?: number }): void;
	export function mkdtempSync(prefix: string): string;
	export function copyFileSync(source: string, destination: string): void;
	export function rmSync(path: string, options: { recursive: boolean; force: boolean }): void;
	export function appendFileSync(path: string, data: string): void;
	export function renameSync(oldPath: string, newPath: string): void;
	export function symlinkSync(target: string, path: string, type?: "dir" | "file" | "junction"): void;
	export function unlinkSync(path: string): void;
	export function chmodSync(path: string, mode: number): void;
}

declare module "node:fs/promises" {
	export function realpath(path: string): Promise<string>;
}

declare module "node:path" {
	export function resolve(...parts: string[]): string;
	export function relative(from: string, to: string): string;
	export function join(...parts: string[]): string;
	export function dirname(path: string): string;
	export function basename(path: string): string;
	export function isAbsolute(path: string): boolean;
	export const posix: {
		join: typeof join;
		dirname: typeof dirname;
		basename: typeof basename;
		isAbsolute: typeof isAbsolute;
		normalize(path: string): string;
		extname(path: string): string;
	};
	export const win32: {
		isAbsolute(path: string): boolean;
		normalize(path: string): string;
	};
}

declare module "node:os" {
	export function tmpdir(): string;
	export function homedir(): string;
}

declare module "node:crypto" {
	type Hash = {
		update(data: string | Uint8Array): Hash;
		digest(encoding: "hex"): string;
	};
	export function createHash(algorithm: string): Hash;
}

declare module "node:url" {
	export function fileURLToPath(url: string): string;
	export function pathToFileURL(path: string): { href: string };
}

