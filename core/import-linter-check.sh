#!/usr/bin/env bash
set -uo pipefail
source "$SUBSTRATE_DIR/gate-lib.sh"

[ -n "$(profile_files python | head -n 1)" ] || exit 0
[ -e "$REPO_ROOT/.importlinter" ] || [ -L "$REPO_ROOT/.importlinter" ] || exit 0
config=$([ -f "$REPO_ROOT/.importlinter" ] && tr '\r' '\n' < "$REPO_ROOT/.importlinter") || die_infra "could not read .importlinter: the gate cannot pass blind"
config=$'\n'${config#$'\xef\xbb\xbf'}
active=$'\n[[:space:]]*[^#;[:space:]]'
[[ $config =~ $active ]] || exit 0

require_bin lint-imports "pipx install import-linter"
require_bin python3 "import-linter needs Python"

view=$(mktemp -d) || die_infra "could not create a directory for import-linter: the gate cannot pass blind"
trap 'rm -rf "$view"' EXIT
search=$(python3 -I -c '
import configparser
import os
import sys

root, view = sys.argv[1:]
config = configparser.ConfigParser()
with open(os.path.join(root, ".importlinter")) as source:
    config.read_file(source)
options = config["importlinter"] if "importlinter" in config else {}
names = {name.split(".")[0] for name in options.get("root_packages", options.get("root_package", "")).split()}
if not names:
    sys.exit(1)
search = os.environ.get("PYTHONPATH", "")
entries = ["", *(search.split(os.pathsep) if search else [])]
root = os.path.realpath(root)
for index, entry in enumerate(entries):
    path = os.path.realpath(os.path.join(root, entry))
    shown = os.path.join(view, str(index))
    if os.path.commonpath([root, path]) != root:
        os.symlink(path, shown)
        continue
    os.mkdir(shown)
    for name in names:
        for candidate in (name, name + ".py"):
            if os.path.exists(os.path.join(path, candidate)):
                os.symlink(os.path.join(path, candidate), os.path.join(shown, candidate))
print(os.pathsep.join(os.path.join("..", str(index)) for index in range(1, len(entries))))
' "$REPO_ROOT" "$view") || die_infra "could not read the root packages from .importlinter: set root_packages, or comment out every line to turn the check off"

linter=$(type -P lint-imports)
[[ $linter == /* ]] || linter=$PWD/$linter
export COLUMNS=200
out=""
contract_types=$'\n[[:space:]]*contract_types[[:space:]]*[=:]'
if ! [[ ${config,,} =~ $contract_types ]]; then
    out=$(cd "$view/0" && PYTHONPATH=$search "$linter" --no-cache --config "$REPO_ROOT/.importlinter" 2>&1)
    rc=$?
fi
if ! grep -qE 'Contracts: [0-9]+ kept' <<< "$out"; then
    out=$("$linter" --no-cache --config "$REPO_ROOT/.importlinter" 2>&1)
    rc=$?
fi
if [ "$rc" -eq 0 ] && grep -qE 'Contracts: [0-9]+ kept, 0 broken' <<< "$out"; then
    exit 0
fi
if [ "$rc" -eq 1 ] && grep -q 'Broken contracts' <<< "$out"; then
    printf '%s\n' "$out"
    exit 1
fi
printf '%s\n' "$out"
die_infra "lint-imports failed (rc=$rc, no contract report) — fix .importlinter or the package layout"
