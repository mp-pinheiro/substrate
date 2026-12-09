import { lstatSync, readFileSync } from 'node:fs';
import { dirname, join, relative } from 'node:path';

const sections = ['dependencies', 'devDependencies', 'optionalDependencies', 'peerDependencies'] as const;
type JSONObject = Record<string, unknown>;
type Addition = { section: typeof sections[number]; name: string; spec: string };
type Lock = { name: string; file: string; packages: JSONObject; workspaces: JSONObject };

const [base, lockRevision] = process.argv.slice(2);
const manifests = readFileSync(0, 'utf8').split('\0');
const findings: string[] = [];
const errors: string[] = [];
const decoder = new TextDecoder();

function git(...args: string[]): string {
    const result = Bun.spawnSync(['git', ...args], {
        cwd: process.cwd(), env: process.env, stdin: 'ignore', stdout: 'pipe', stderr: 'pipe',
    });
    if (!result.success) throw new Error(`git ${args[0]} failed: ${decoder.decode(result.stderr).trim()}`);
    return decoder.decode(result.stdout);
}

function gitFile(revision: string, file: string): string | null {
    const literal = `:(literal)${file}`;
    const listing = revision ? git('ls-tree', '-z', revision, '--', literal) : git('ls-files', '--stage', '-z', '--', literal);
    if (!listing) return null;
    const [header] = listing.split('\t', 1);
    const [mode, field, last] = header.split(' ');
    if (listing.indexOf('\0') !== listing.length - 1 || !/^100(644|755)$/.test(mode) || (revision ? field !== 'blob' : last !== '0')) {
        throw new Error(`${file}: expected a tracked regular file`);
    }
    return git('cat-file', 'blob', revision ? last : field);
}

function isObject(value: unknown): value is JSONObject {
    return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function isList(value: unknown): value is unknown[] {
    return Array.isArray(value);
}

function object(value: unknown, label: string): JSONObject {
    if (!isObject(value)) throw new Error(`${label}: expected an object`);
    return value;
}

function parse(text: string, label: string, jsonc: boolean): JSONObject {
    try {
        const value: unknown = jsonc ? Bun.JSONC.parse(text) : JSON.parse(text);
        return object(value, label);
    } catch (error) {
        throw new Error(`${label}: ${error instanceof Error ? error.message : String(error)}`);
    }
}

function additions(prev: JSONObject, next: JSONObject): Addition[] {
    const added: Addition[] = [];
    for (const section of sections) {
        const old = object(prev[section] ?? {}, section);
        for (const [name, spec] of Object.entries(object(next[section] ?? {}, section))) {
            if (Object.hasOwn(old, name)) continue;
            if (typeof spec !== 'string' || !spec) throw new Error(`${section}: invalid specifier for ${name}`);
            added.push({ section, name, spec });
        }
    }
    return added;
}

function packageFile(file: string): JSONObject | null {
    if (lockRevision) {
        const data = gitFile(lockRevision, file);
        return data === null ? null : parse(data, file, true);
    }
    const info = lstatSync(file, { throwIfNoEntry: false });
    if (!info) return null;
    if (!info.isFile()) throw new Error(`${file}: expected a regular file`);
    return parse(readFileSync(file, 'utf8'), file, true);
}

function workspaceIncludes(config: JSONObject, member: string): boolean {
    const workspaces = config.workspaces;
    if (!workspaces) return false;
    const patterns = isObject(workspaces) ? workspaces.packages : workspaces;
    if (!isList(patterns)) throw new Error('workspaces must list package paths');
    let included = false;
    for (const pattern of patterns) {
        if (typeof pattern !== 'string') throw new Error('workspaces must list package paths as strings');
        const excluded = pattern.startsWith('!') && !pattern.startsWith('!(');
        const glob = (excluded ? pattern.slice(1) : pattern).replace(/^\.\//, '').replace(/\/$/, '');
        if (new Bun.Glob(glob).match(member)) included = !excluded;
    }
    return included;
}

function workspace(dir: string, ownConfig: JSONObject) {
    for (let root = dir; root !== '.';) {
        root = dirname(root);
        const config = packageFile(join(root, 'package.json'));
        const member = relative(root, dir);
        if (config && workspaceIncludes(config, member)) return { root, config, member };
    }
    return { root: dir, config: ownConfig, member: '' };
}

const bunLock = 'bun.lock';
const npmLock = 'package-lock.json';
const lockCache = new Map<string, Lock>();

function readLock(root: string, manager: string | undefined): Lock {
    if (manager && !['npm', 'bun'].includes(manager)) throw new Error(`unsupported package manager ${manager}; use bun.lock or npm package-lock.json`);
    const key = `${root}\0${manager ?? ''}`;
    const cached = lockCache.get(key);
    if (cached) return cached;
    const candidates = manager === 'bun' ? [bunLock] : manager === 'npm' ? [npmLock] : [bunLock, npmLock];
    const locks = [];
    for (const name of candidates) {
        const file = join(root, name);
        const raw = gitFile(lockRevision, file);
        if (raw !== null) locks.push({ name, file, raw });
    }
    if (candidates.includes(npmLock) && gitFile(lockRevision, join(root, 'npm-shrinkwrap.json')) !== null) {
        throw new Error(`${root}: npm-shrinkwrap.json takes precedence and is not supported`);
    }
    if (locks.length > 1) throw new Error(`${root}: both supported lockfiles are tracked; set packageManager in the workspace root`);
    const lock = locks[0];
    if (!lock) throw new Error(`${root}: stage or commit a supported lockfile (${candidates.join(' or ')}) for this workspace`);
    const data = parse(lock.raw, lock.file, lock.name === bunLock);
    const versions = lock.name === bunLock ? [0, 1, 2] : [2, 3];
    if (typeof data.lockfileVersion !== 'number' || !versions.includes(data.lockfileVersion)) {
        throw new Error(`${lock.file}: unsupported lockfileVersion ${JSON.stringify(data.lockfileVersion)}`);
    }
    const packages = object(data.packages, `${lock.file}: packages`);
    const workspaces = lock.name === bunLock ? object(data.workspaces, `${lock.file}: workspaces`) : packages;
    const result = { name: lock.name, file: lock.file, packages, workspaces };
    lockCache.set(key, result);
    return result;
}

function resolves(lock: Lock, member: string, row: JSONObject, name: string): boolean {
    if (lock.name === bunLock) {
        const local = member && typeof row.name === 'string' ? `${row.name}/${name}` : '';
        const entry = lock.packages[local && Object.hasOwn(lock.packages, local) ? local : name];
        return isList(entry) && typeof entry[0] === 'string' && entry[0].length > 0;
    }
    for (let dir = member || '.';; dir = dirname(dir)) {
        const key = join(dir, 'node_modules', name);
        if (Object.hasOwn(lock.packages, key)) {
            const entry = lock.packages[key];
            if (!isObject(entry)) return false;
            return entry.link === true ? typeof entry.resolved === 'string' && Object.hasOwn(lock.packages, entry.resolved) :
                typeof entry.version === 'string' || typeof entry.resolved === 'string';
        }
        if (dir === '.') return false;
    }
}

for (let index = 0; index < manifests.length - 1; index += 2) {
    const before = manifests[index];
    const file = manifests[index + 1];
    try {
        const current = packageFile(file);
        if (!current) continue;
        const previous = gitFile(base, before);
        const added = additions(previous === null ? {} : parse(previous, `${base}:${before}`, true), current);
        if (!added.length) continue;
        const { root, config, member } = workspace(dirname(file), current);
        const field = config.packageManager;
        if (field !== undefined && typeof field !== 'string') throw new Error(`${root}: packageManager must be a string`);
        const lock = readLock(root, field?.split('@', 1)[0]);
        const row = Object.hasOwn(lock.workspaces, member) ? lock.workspaces[member] : null;
        for (const { section, name, spec } of added) {
            const declared = isObject(row) ? row[section] : null;
            if (!isObject(row) || (lock.name === bunLock && member && row.name !== current.name) ||
                !isObject(declared) || !Object.hasOwn(declared, name) || declared[name] !== spec || !resolves(lock, member, row, name)) {
                findings.push(`${file}: new ${section} entry ${name} (${spec}) does not resolve for this workspace in ${lock.file}`);
            }
        }
    } catch (error) {
        errors.push(`${file}: ${error instanceof Error ? error.message : String(error)}`);
    }
}

for (const message of [...findings, ...errors]) console.error(message);
process.exitCode = errors.length ? 2 : findings.length ? 1 : 0;
