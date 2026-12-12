import { appendFileSync, lstatSync, readFileSync, readlinkSync, realpathSync } from "node:fs";
import { posix as path } from "node:path";
import { parseMarkdown, type ParsedMarkdown } from "./docs-markdown";

type Check = "links" | "navigation";
type Diagnostic = { path: string; line: number; message: string };
type Classification = { included: boolean; except: Set<Check> };
type Match = (file: string) => boolean;
type PathInspection = { file: string } | { error: string };
type TrackedTree = {
  files: Set<string>;
  casing: Map<string, string>;
  dirs: Set<string>;
  directoryCase: Map<string, string>;
  inspect(file: string): PathInspection;
  read(file: string): string;
};
type Policy = {
  docs: Map<string, Classification>;
  dialect: string;
  directory: "reject" | "index";
  ratcheted: boolean;
  standalone: Map<string, string>;
  entrypoints: Set<string>;
  unclassified: string[];
};

const configPath = "substrate.json";
const control = /[\u0000-\u001f\u007f]/u;
const markdown = /\.md$/i;

function compare(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0;
}

class Infra extends Error {}

function invalid(message: string): never {
  throw new Infra(`${configPath} - ${message}`);
}

function isObject(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function entries(value: unknown, field: string): unknown[] {
  if (value === undefined) return [];
  if (!Array.isArray(value)) invalid(`docs.${field} must be an array`);
  return value;
}

function repoPath(value: unknown, field: string, allowGlob = false): string {
  if (typeof value !== "string" || !value || control.test(value) || value.includes("\\") ||
      (!allowGlob && /[*?]/.test(value)) || value.split("/").some(p => p === "" || p === "." || p === "..")) {
    invalid(`docs.${field} must use a repository-relative ${allowGlob ? "glob" : "path"} without traversal`);
  }
  return value;
}

function glob(value: unknown, field: string): Match {
  const segments = repoPath(value, field, true).split("/");
  let expression = "^";
  for (const [i, segment] of segments.entries()) {
    if (segment === "**") {
      expression += i === segments.length - 1 ? ".*" : "(?:[^/]+/)*";
      continue;
    }
    for (const ch of segment) {
      if (ch === "*") expression += "[^/]*";
      else if (ch === "?") expression += "[^/]";
      else expression += /[\\^$.[\]()+{}|]/.test(ch) ? `\\${ch}` : ch;
    }
    if (i < segments.length - 1) expression += "/";
  }
  const regex = new RegExp(`${expression}$`, "u");
  return file => regex.test(file);
}

function policy(raw: unknown, inventory: ReadonlySet<string>): Policy {
  if (!isObject(raw)) invalid("active docs profile requires a docs object");
  const dialect = raw.dialect === undefined ? "gfm-v1" : raw.dialect;
  if (typeof dialect !== "string" || !dialect.trim() || control.test(dialect)) invalid("docs.dialect must name a dialect");
  const directory = raw.directory_links === undefined ? "reject" : raw.directory_links;
  if (directory !== "reject" && directory !== "index") invalid('docs.directory_links must be "reject" or "index"');
  const navigation = raw.navigation === undefined ? {} : raw.navigation;
  if (!isObject(navigation) || (navigation.mode !== undefined && navigation.mode !== "advisory" && navigation.mode !== "ratcheted")) {
    invalid('docs.navigation.mode must be "advisory" or "ratcheted"');
  }
  const ratcheted = navigation.mode === "ratcheted";
  const include = entries(raw.include, "include").map(value => glob(value, "include"));
  const entrypoints = new Set<string>();
  const standalone = new Map<string, string>();
  const checkedPath = (value: unknown, field: string) => {
    const file = repoPath(value, field);
    if (!markdown.test(file) || !inventory.has(file)) invalid(`docs.${field}: ${file} is not tracked Markdown`);
    return file;
  };
  for (const rawPath of entries(raw.entrypoints, "entrypoints")) {
    const file = checkedPath(rawPath, "entrypoints");
    if (entrypoints.has(file)) invalid(`duplicate docs.entrypoints path ${file}`);
    entrypoints.add(file);
  }
  if (ratcheted && (dialect !== "gfm-v1" || entrypoints.size === 0)) {
    invalid("ratcheted docs navigation requires gfm-v1 and declared entrypoints");
  }
  for (const entry of entries(raw.standalone, "standalone")) {
    if (!isObject(entry) || typeof entry.reason !== "string" || !entry.reason.trim() || control.test(entry.reason)) {
      invalid("every docs.standalone entry requires a nonempty reason");
    }
    const file = checkedPath(entry.path, "standalone");
    if (standalone.has(file)) invalid(`duplicate docs.standalone path ${file}`);
    standalone.set(file, entry.reason.trim());
  }
  const exceptions = entries(raw.exceptions, "exceptions").map(entry => {
    if (!isObject(entry) || typeof entry.reason !== "string" || !entry.reason.trim() || control.test(entry.reason)) {
      invalid("every docs.exceptions entry requires a nonempty reason");
    }
    const match = glob(entry.glob, "exceptions.glob");
    const checks = new Set<Check>();
    for (const check of entries(entry.checks, "exceptions.checks")) {
      if (check !== "links" && check !== "navigation") invalid('docs.exceptions.checks accepts "links" and "navigation"');
      if (checks.has(check)) invalid("duplicate docs.exceptions check");
      checks.add(check);
    }
    if (checks.size === 0) invalid("every docs.exceptions entry requires at least one check");
    return { match, checks, label: entry.glob, matched: false };
  });
  const docs = new Map<string, Classification>();
  const unclassified: string[] = [];
  for (const file of inventory) {
    const isMarkdown = markdown.test(file);
    const except = new Set<Check>();
    for (const exception of exceptions) {
      if (!exception.match(file)) continue;
      exception.matched = true;
      if (!isMarkdown) continue;
      for (const check of exception.checks) {
        if (except.has(check)) invalid(`conflicting docs.exceptions for ${file} (${check})`);
        except.add(check);
      }
    }
    if (!isMarkdown) continue;
    const included = include.some(match => match(file));
    if (entrypoints.has(file) && !included) invalid(`docs.entrypoints path ${file} must match docs.include`);
    if (except.has("navigation") && (entrypoints.has(file) || standalone.has(file))) {
      invalid(`conflicting navigation exception and entrypoint or standalone classification for ${file}`);
    }
    if (included || standalone.has(file) || except.size > 0) docs.set(file, { included, except });
    else unclassified.push(file);
  }
  for (const exception of exceptions) {
    if (!exception.matched) invalid(`docs.exceptions glob ${exception.label} matches no tracked path`);
  }
  return { docs, dialect, directory, ratcheted, standalone, entrypoints, unclassified };
}

function ioCode(error: unknown): unknown {
  return isObject(error) ? error.code : undefined;
}

function trackedTree(root: string, inventory: readonly string[]): TrackedTree {
  let base: string;
  try {
    base = realpathSync(root);
    if (!lstatSync(base).isDirectory()) throw new Infra("docs scanner requires REPO_ROOT to be a directory");
  } catch {
    throw new Infra("docs scanner cannot open REPO_ROOT");
  }
  const files = new Set<string>();
  const casing = new Map<string, string>();
  const dirs = new Set<string>();
  for (const file of [...inventory].sort(compare)) {
    if (!file || control.test(file) || file.split("/").some(p => p === "" || p === "." || p === "..")) {
      throw new Infra("docs scanner inventory contains an invalid repository-relative path");
    }
    files.add(file);
    if (!casing.has(file.toLowerCase())) casing.set(file.toLowerCase(), file);
    for (let slash = file.lastIndexOf("/"); slash >= 0; slash = file.lastIndexOf("/", slash - 1)) {
      const dir = file.slice(0, slash);
      if (dirs.has(dir)) break;
      dirs.add(dir);
    }
  }
  dirs.add("");
  const directoryCase = new Map<string, string>();
  for (const dir of dirs) if (!directoryCase.has(dir.toLowerCase())) directoryCase.set(dir.toLowerCase(), dir);
  const resolved = new Map<string, PathInspection>();
  function inspect(file: string): PathInspection {
    let result = resolved.get(file);
    if (result !== undefined) return result;
    result = follow(file);
    resolved.set(file, result);
    return result;
  }
  function follow(file: string): PathInspection {
    let remaining = file.split("/").reverse();
    const prefix: string[] = [];
    let links = 0;
    while (remaining.length > 0) {
      const segment = remaining.pop()!;
      if (!segment || segment === ".") continue;
      if (control.test(segment)) return { error: `target ${file} has an unsupported symlink destination` };
      if (segment === "..") {
        if (prefix.length === 0) return { error: `target ${file} escapes the repository through a symlink` };
        prefix.pop();
        continue;
      }
      prefix.push(segment);
      const current = prefix.join("/");
      const full = path.join(base, current);
      let info;
      try {
        info = lstatSync(full);
      } catch (error) {
        if (["ENOENT", "ENOTDIR"].includes(String(ioCode(error)))) return { error: `tracked target ${file} is missing from the working tree` };
        throw new Infra(`${file} - could not inspect tracked target (${String(ioCode(error) ?? "filesystem error")})`);
      }
      if (info.isSymbolicLink()) {
        if (++links > 40) return { error: `target ${file} has a symlink loop or exceeds 40 symlink hops` };
        let dest: string;
        try {
          dest = readlinkSync(full);
        } catch {
          throw new Infra(`${file} - could not read tracked symlink`);
        }
        prefix.pop();
        if (path.isAbsolute(dest)) {
          if (dest !== base && !dest.startsWith(`${base === "/" ? "" : base}/`)) {
            return { error: `target ${file} escapes the repository through a symlink` };
          }
          prefix.length = 0;
          dest = dest.slice(base.length);
        }
        remaining = remaining.concat(dest.split("/").reverse());
      } else if (remaining.length > 0 ? !info.isDirectory() : !info.isFile()) {
        return { error: `target ${file} is not a regular tracked file` };
      }
    }
    const target = prefix.join("/");
    if (!files.has(target)) return { error: `target ${file} resolves to untracked path ${target || "."}` };
    return { file: target };
  }
  function read(file: string): string {
    try {
      return readFileSync(path.join(base, file), "utf8");
    } catch (error) {
      throw new Infra(`${file} - could not read tracked document (${String(ioCode(error) ?? "filesystem error")})`);
    }
  }
  return { files, casing, dirs, directoryCase, inspect, read };
}

function resolveLink(source: string, raw: string, allowDirectories: boolean, tree: TrackedTree):
    { target: string; fragment: string } | { error: string } | { unsupported: string } | undefined {
  if (/^(?:https?:|mailto:|\/\/)/i.test(raw)) return;
  if (/^[a-z][a-z\d+.-]*:/i.test(raw)) return { unsupported: "URL scheme outside the supported syntax" };
  if (/&(?:#\w+|[a-z]+);/i.test(raw)) return { unsupported: "entity-encoded destination" };
  const hash = raw.indexOf("#");
  const fragmentRaw = hash < 0 ? "" : raw.slice(hash + 1);
  const beforeHash = hash < 0 ? raw : raw.slice(0, hash);
  const query = beforeHash.indexOf("?");
  let dest: string;
  let fragment: string;
  try {
    dest = decodeURIComponent(query < 0 ? beforeHash : beforeHash.slice(0, query));
    fragment = decodeURIComponent(fragmentRaw);
  } catch {
    return { unsupported: "invalid percent encoding" };
  }
  if (control.test(dest) || control.test(fragment) || dest.includes("\\")) return { unsupported: "destination uses unsupported characters" };
  if (!dest) return { target: source, fragment };
  const parts = dest.startsWith("/") ? [] : source.split("/").slice(0, -1);
  for (const segment of dest.split("/")) {
    if (!segment || segment === ".") continue;
    if (segment === "..") {
      if (parts.length === 0) return { error: "local target escapes the repository" };
      parts.pop();
    } else {
      parts.push(segment);
    }
  }
  let target = parts.join("/");
  if (!tree.files.has(target)) {
    const exactFileCase = tree.casing.get(target.toLowerCase());
    const exactDirectoryCase = tree.directoryCase.get(target.toLowerCase());
    const actual = exactFileCase ?? exactDirectoryCase;
    if (actual !== undefined && actual !== target) return { error: `target ${target} exists as ${actual}; path casing differs` };
  }
  if (tree.dirs.has(target)) {
    if (!allowDirectories) return { error: `local directory target ${target || "."} requires docs.directory_links=index` };
    target = target ? `${target}/README.md` : "README.md";
  } else if (dest.endsWith("/")) {
    return { error: `local directory target ${target} is not tracked` };
  }
  if (!tree.files.has(target)) {
    const actual = tree.casing.get(target.toLowerCase());
    return { error: actual !== undefined ? `target ${target} exists as ${actual}; path casing differs` : `local target ${target} is not tracked` };
  }
  const checked = tree.inspect(target);
  if ("error" in checked) return checked;
  return { target, fragment };
}

function analyze(tree: TrackedTree, configured: Policy, scope?: ReadonlySet<string>) {
  const findings: Diagnostic[] = [];
  const coverage: Diagnostic[] = [];
  const graph = new Map<string, Set<string>>();
  const allLinks = new Map<string, Set<string>>();
  if (configured.dialect !== "gfm-v1") {
    coverage.push({ path: configPath, line: 0, message: `unknown docs dialect ${configured.dialect}; links and fragments not validated` });
    return { findings, coverage, graph, allLinks };
  }
  const parsed = new Map<string, ParsedMarkdown>();
  function load(actual: string) {
    let doc = parsed.get(actual);
    if (doc === undefined) {
      doc = parseMarkdown(tree.read(actual));
      parsed.set(actual, doc);
    }
    return doc;
  }
  for (const [file, classification] of configured.docs) {
    if ((scope && !scope.has(file)) || classification.except.has("links")) continue;
    const actual = tree.inspect(file);
    if ("error" in actual) {
      findings.push({ path: file, line: 0, message: actual.error });
      continue;
    }
    const doc = load(actual.file);
    for (const { line, form } of doc.coverage) {
      coverage.push({ path: file, line, message: `${form} not validated by docs dialect gfm-v1` });
    }
    for (const { line, target: raw, image } of doc.edges) {
      const outcome = resolveLink(file, raw, configured.directory === "index", tree);
      if (outcome === undefined) continue;
      if ("unsupported" in outcome) {
        coverage.push({ path: file, line, message: `${outcome.unsupported} not validated by docs dialect gfm-v1` });
        continue;
      }
      if ("error" in outcome) {
        findings.push({ path: file, line, message: outcome.error });
        continue;
      }
      const { target, fragment } = outcome;
      if (/\.mdx$/i.test(target)) {
        coverage.push({ path: file, line, message: `MDX target ${target} is outside docs dialect gfm-v1` });
        continue;
      }
      if (fragment && markdown.test(target)) {
        const resolved = tree.inspect(target);
        if ("error" in resolved) throw new Infra(`${target} - ${resolved.error}`);
        const targetDoc = load(resolved.file);
        if (!targetDoc.anchors.has(fragment)) {
          if (targetDoc.uncertainAnchors) {
            coverage.push({ path: file, line, message: `fragment #${fragment} in ${target} may depend on unsupported heading or anchor syntax` });
          } else {
            findings.push({ path: file, line, message: `fragment #${fragment} does not exist in ${target}` });
          }
          continue;
        }
      } else if (fragment) {
        coverage.push({ path: file, line, message: `fragment in non-Markdown target ${target} not validated by docs dialect gfm-v1` });
      }
      let targets = allLinks.get(file);
      if (targets === undefined) allLinks.set(file, targets = new Set());
      targets.add(target);
      if (image || classification.except.has("navigation") || configured.docs.get(target)?.except.has("navigation") || !configured.docs.get(target)?.included) continue;
      let edges = graph.get(file);
      if (edges === undefined) graph.set(file, edges = new Set());
      edges.add(target);
    }
  }
  return { findings, coverage, graph, allLinks };
}

export function localLinkEdges(root: string, inventory: readonly string[], docsConfig: unknown): Map<string, Set<string>> {
  const tree = trackedTree(root, inventory);
  return analyze(tree, policy(docsConfig, tree.files)).allLinks;
}

function navigation(graph: Map<string, Set<string>>, configured: Policy, explain: boolean) {
  const pending = Array.from(configured.entrypoints).sort(compare);
  const roots = pending.join(", ") || "no declared entrypoints";
  const visited = new Set(pending);
  while (pending.length > 0) {
    for (const target of graph.get(pending.pop()!) ?? []) {
      if (visited.has(target)) continue;
      visited.add(target);
      pending.push(target);
    }
  }
  let count = 0;
  const lines: string[] = [];
  const candidates = new Map<string, string[]>();
  for (const [file, classification] of configured.docs) {
    const reason = configured.standalone.get(file);
    if (reason !== undefined) {
      if (explain) lines.push(`${file} - standalone: ${reason}`);
    } else if (configured.dialect === "gfm-v1" && classification.included && !classification.except.has("navigation") && !visited.has(file)) {
      count++;
      if (!explain) continue;
      lines.push(`${file} - unreachable under the supported navigation graph rooted at ${roots}`);
      candidates.set(file, []);
    }
  }
  if (!explain) return { count, lines };
  for (const [file, targets] of graph) {
    const neighbors = candidates.get(file);
    if (neighbors === undefined) continue;
    for (const target of targets) {
      const inbound = candidates.get(target);
      if (inbound === undefined || file === target) continue;
      neighbors.push(target);
      inbound.push(file);
    }
  }
  const grouped = new Set<string>();
  for (const file of candidates.keys()) {
    if (grouped.has(file)) continue;
    const island = [file];
    grouped.add(file);
    for (let i = 0; i < island.length; i++) {
      for (const neighbor of candidates.get(island[i])!) {
        if (grouped.has(neighbor)) continue;
        grouped.add(neighbor);
        island.push(neighbor);
      }
    }
    if (island.length > 1) lines.push(`disconnected island under the supported navigation graph: ${island.sort(compare).join(", ")}`);
  }
  return { count, lines };
}

function diagnostics(items: Diagnostic[], prefix = ""): void {
  items.sort((a, b) => compare(a.path, b.path) || a.line - b.line || compare(a.message, b.message));
  let previous: string | undefined;
  for (const item of items) {
    const text = `${prefix}${item.path}${item.line ? `:${item.line}` : ""} - ${item.message}`;
    if (text !== previous) console.log(text);
    previous = text;
  }
}

function readInput(name: "CONFIG" | "INVENTORY" | "SUBSTRATE_FULL_INVENTORY"): string {
  const location = process.env[name];
  if (!location) throw new Infra(`docs scanner requires ${name}`);
  try {
    return readFileSync(location, "utf8");
  } catch {
    throw new Infra(`docs scanner cannot read ${name}`);
  }
}

function readInventory(name: "INVENTORY" | "SUBSTRATE_FULL_INVENTORY"): string[] {
  const text = readInput(name).replace(/\n$/, "");
  return text ? text.split("\n") : [];
}

function main(): number {
  const mode = process.argv[2];
  const gate = process.argv[3] === "--gate" && process.argv.length === 4 && mode !== "report";
  if ((mode !== "inventory" && mode !== "links" && mode !== "report") || (process.argv.length !== 3 && !gate)) {
    throw new Infra("usage: docs-scan.ts inventory|links|report");
  }
  const root = process.env.REPO_ROOT;
  if (!root || !path.isAbsolute(root)) throw new Infra("docs scanner requires an absolute REPO_ROOT");
  const configText = readInput("CONFIG");
  let config: unknown;
  try {
    config = JSON.parse(configText);
  } catch {
    invalid("invalid JSON");
  }
  if (!isObject(config)) invalid("expected a JSON object");
  const full = gate && process.env.SUBSTRATE_FULL_INVENTORY;
  const inventory = readInventory(full ? "SUBSTRATE_FULL_INVENTORY" : "INVENTORY");
  const scope = full && full !== process.env.INVENTORY ? new Set(readInventory("INVENTORY")) : undefined;
  const tree = trackedTree(root, inventory);
  const configured = policy(config.docs, tree.files);
  for (const file of new Set([...configured.entrypoints, ...configured.standalone.keys()])) {
    const actual = tree.inspect(file);
    if ("error" in actual) invalid(`configured docs path ${file}: ${actual.error}`);
  }
  const missing = [];
  for (const file of configured.unclassified) {
    if (!scope || scope.has(file)) missing.push({ path: file, line: 0, message: "tracked Markdown has no docs policy" });
  }
  if (mode === "inventory") {
    diagnostics(missing);
    return missing.length > 0 ? (gate ? 10 : 1) : 0;
  }
  let { findings, coverage, graph } = analyze(tree, configured, configured.ratcheted ? undefined : scope);
  if (scope && configured.ratcheted) {
    findings = findings.filter(item => scope.has(item.path));
    coverage = coverage.filter(item => scope.has(item.path));
  }
  if (mode === "report") {
    console.log("## Documentation\n");
    console.log(`Tracked Markdown: ${configured.docs.size + missing.length}; classified: ${configured.docs.size}.`);
    diagnostics(missing.concat(findings), "[review] ");
    diagnostics(coverage, "[coverage] ");
    for (const line of navigation(graph, configured, true).lines) console.log(line);
    return 0;
  }
  if (configured.ratcheted) {
    const metrics = process.env.METRICS;
    if (!metrics) throw new Infra("ratcheted docs navigation requires METRICS");
    const { count } = navigation(graph, configured, false);
    try {
      appendFileSync(metrics, `${JSON.stringify({ name: "docs_unreachable_candidates", value: count, dir: "lo" })}\n`);
    } catch {
      throw new Infra("docs scanner cannot emit the navigation metric");
    }
  }
  diagnostics(findings);
  diagnostics(coverage, "[coverage] ");
  return findings.length > 0 ? (gate ? 10 : 1) : 0;
}

if (import.meta.main) {
  try {
    process.exitCode = main();
  } catch (error) {
    console.error(error instanceof Infra ? error.message : "docs scanner encountered an unexpected infrastructure error");
    process.exitCode = 2;
  }
}
