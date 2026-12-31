#!/usr/bin/env bash
set -uo pipefail
# shellcheck source=../gate-lib.sh
source "$SUBSTRATE_DIR/gate-lib.sh"

if ! config_file_exists "$REPO_ROOT/tsconfig.json"; then
    warn "no tsconfig.json — tsc check inactive (substrate init installs a template)"
    exit 0
fi

override=$(cfg_check .command)
if [ -n "$override" ]; then
    if [ -z "$(find . -maxdepth 3 -name node_modules \( -type d -o -type l \) -print -quit 2>/dev/null)" ]; then
        die_infra "node_modules absent — install dependencies before running the gate"
    fi
    errf=$(mktemp)
    out=$(eval "$override" 2>"$errf")
    rc=$?
    err=$(cat "$errf")
    rm -f "$errf"
    [ "$rc" -eq 0 ] && exit 0
    printf '%s\n' "$out"
    if grep -q 'error TS' <<< "$out"; then
        exit 1
    fi
    die_infra "configured tsc command failed (rc=$rc) — ${err:-no stderr output}"
fi

require_bin bun "profile toolchain — https://bun.sh"

work=$(mktemp -d) || die_infra "Could not create a directory for the TypeScript check. Check the temporary directory."
trap 'rm -rf "$work"' EXIT
run=(bunx_locked --yes -p typescript@6.0.3 tsc --noEmit)
if grep -q '"references"' "$REPO_ROOT/tsconfig.json"; then
    cat > "$work/references.mjs" <<'JS'
import ts from "typescript@6.0.3";

const diagnostics = {
    getCanonicalFileName: (name) => name,
    getCurrentDirectory: ts.sys.getCurrentDirectory,
    getNewLine: () => ts.sys.newLine,
};
const report = (diagnostic) => process.stdout.write(ts.formatDiagnostic(diagnostic, diagnostics));
const options = { noEmit: true, noCheck: false, disableSourceOfProjectReferenceRedirect: false };
const configHost = { ...ts.sys, onUnRecoverableConfigFileDiagnostic: report };
const active = new Set();
const checked = new Set();

function checkProject(path) {
    if (checked.has(path)) return;
    if (active.has(path)) {
        console.log(`TypeScript project references form a cycle at ${path}. Remove the circular reference.`);
        process.exitCode = 3;
        return;
    }
    active.add(path);

    const config = ts.getParsedCommandLineOfConfigFile(path, options, configHost);
    if (!config || config.errors.length) {
        config?.errors.forEach(report);
        process.exitCode = 3;
        return;
    }
    for (const reference of config.projectReferences ?? []) {
        checkProject(ts.resolveProjectReferencePath(reference));
        if (process.exitCode === 3) return;
    }

    const host = ts.createCompilerHost(config.options);
    host.useSourceOfProjectReferenceRedirect = () => true;
    const program = ts.createProgram({
        rootNames: config.fileNames,
        options: config.options,
        projectReferences: config.projectReferences,
        host,
    });
    for (const diagnostic of ts.getPreEmitDiagnostics(program)) {
        report(diagnostic);
        if (diagnostic.category === ts.DiagnosticCategory.Error) process.exitCode = 1;
    }
    active.delete(path);
    checked.add(path);
}

checkProject(process.argv[2]);
JS
    run=(bun_locked bun --install=force --prefer-offline run "$work/references.mjs" "$REPO_ROOT/tsconfig.json")
fi
out=$("${run[@]}" 2>"$work/errors")
rc=$?
[ "$rc" -eq 0 ] && exit 0

printf '%s\n' "$out"
if [ "$rc" -ne 3 ] && grep -q 'error TS' <<< "$out"; then
    exit 1
fi
die_infra "The TypeScript check did not finish (rc=$rc). $(cat "$work/errors")"
