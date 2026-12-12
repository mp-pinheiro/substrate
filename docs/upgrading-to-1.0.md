# Upgrading a repository to Substrate 1.0

Installing the 1.0 CLI or user harness leaves repositories vendored at 0.4.x on their existing rules. Keep the 0.4.7 CLI and its `substrate-engine` together in a separate directory until the upgrade is verified. A published 0.4.x kit needs its matching engine on `PATH` or in the engine cache; the first download needs access to the GitHub release.

Run `substrate update` from the consumer root with the 1.0 CLI. The preview lists affected plan items, newly flagged comments, skip and focus markers per file, and tracked verifier paths that will require approval. It uses the candidate's profiles, including the repository's `substrate-profiles/`, and does not run plan commands or change the repository.

- **Audit.** An oracle that exits 3 fails a checked item or a committed plan. For a forge query, put `remote: ` immediately after ` :: ` and return 69 only when remote evidence is unavailable. A reachable forge returning contrary evidence must still fail. A 69 on an unmarked item also fails. The preview finds literal `exit 3` or `return 3` in plan commands; review scripts called by an oracle for the same convention.
- **Shell writes.** The hooks evaluate compound commands and check the resulting tree for governed edits or deletions. Restoring governed files with Git, editing them in place or writing through a pipeline can now block or ask. Use `substrate update` for `.substrate/`, the baseline transaction for ratchet changes, and the approved edit flow for policy. Reading these paths remains allowed. For generated files, edit the source and run the contract's exact `regen` command from the repository root. The post-tool scan reports changes and deletions outside that contract's declared outputs when they belong to another contract.
- **Path rules.** An entry in `protected_paths` or `ask_paths` must be a string glob or an object with a `match` glob and optional `except` list. Replace legacy objects without `match` before applying. For example, `{"match":".env*","except":[".env.example"]}` leaves the root template editable; add the corresponding `**/` rule for nested templates. Each exception applies only to its own entry. Built-in blocks and contract outputs still take precedence.
- **Comment exemptions.** A different rule's `gate:allow-*` marker no longer exempts prose on the same line from the comment classifier. A standalone marker still passes. Remove narration and keep `gate:allow-comment` only where removing it would introduce a finding. `substrate report` lists unused markers it can evaluate. The kit cannot decide whether a repo-local check used its own marker.
- **Verifier edits.** Edits to `.github/workflows/`, `.forgejo/workflows/` and test-runner configuration declared by active profiles ask for permission in Claude Code and omp. An omp session without a UI blocks the edit. Use an interactive session to review it or edit it yourself. A managed workflow has the same approval rule; edit its source when the installer generates it. Mixed manifests such as `package.json` and `pyproject.toml` do not ask merely because they can contain test configuration.
- **Test selection.** Each additional skip, xfail or focus marker above a test file's baseline fails the gate with a line number. Remove accidental skips and focused tests. A deliberate, reviewed exception uses `gate:allow-skip` in a comment on the same line. Review the preview counts before adopting existing debt.
- **Changed comments and dependency locks.** Replacing a grandfathered comment finding with a new one fails the post-tool scan even if the file's count stays flat. Commit the matching workspace lockfile when adding a direct Python or JavaScript dependency. The checks run offline.
- **Commit authors.** Repositories that set `codeowners_authors: true` need literal email owners in CODEOWNERS. Check the author stored on your jj working copy or the identity reported by `git var GIT_AUTHOR_IDENT` before checkpointing. Without the setting, commit authors remain unrestricted.
- **Workspaces and worktrees.** Agent sessions follow the checkout they edit, so a checkpoint commits in the jj workspace or git worktree that holds the work, and the stop check covers every checkout the session wrote. A secondary checkout publishes only to its recorded bookmark, so run `substrate workspace bookmark <bookmark>` inside a workspace or worktree created before the upgrade, and create new ones with `substrate workspace new <name>`. Gate receipts of secondary checkouts move to per-checkout files, so the first push from each one reruns the gate. A checkpoint that finds another checkout's checkpoint running waits for it. While a session holds work in one checkout, the guard refuses jj history edits aimed at another.
- **Baseline merges.** When both the trunk and the branch changed `substrate-baseline.json`, the git merge driver the upgrade installs resolves the file to the trunk's version during `git rebase` and `git merge`, so a ceiling the branch raised fails until an approved `--accept-regression` with a reason. jj merges edits to different lines of the file itself and conflicts only on overlapping edits; run `substrate baseline resolve` after a rebase leaves the file conflicted, or use `substrate workspace sync`. A baseline change made only on the branch merges like any other file.
- **Commit forms.** The commit guard now catches commits behind jj and git global options, jj's default aliases such as `jj ci` and `jj desc`, configured jj and git aliases, `jj split` and `jj metaedit`. An agent that committed through one of these forms now gets the checkpoint instruction instead.
- **Multi-file edits in omp.** Every target of an omp multi-file edit or apply-patch edit goes through the path guard, so a governed file inside a multi-file edit asks or blocks exactly as a single-file edit of it would.
- **Documentation.** To opt into `docs`, first classify the tracked Markdown and inspect the advisory coverage. Remove broad Markdown exclusions only after inventory is clean. The [profile contract](contracts.md#documentation-profile) describes the link dialect and explicit example verifiers.
- **Review and recovery.** Governance-file asks show added HTML comments and invisible code points. Checkpoints summarize the committed patch and new files outside configured `source_roots`. A failing session checkpoint supplies a red receipt for `substrate blocked` or omp's `substrate_blocked` when a human decision is needed. Recording a block leaves edits uncommitted.
- **Advisory evidence.** `substrate audit` compares newly checked local oracles against the parent revision. `substrate report` adds complexity changes and near-miss duplicates. These reports leave gate decisions unchanged.

Apply the upgrade with `substrate update --apply --repo-only --checkpoint`. A repository with existing test markers to grandfather can use `substrate update --apply --repo-only --checkpoint --accept-baseline` after reviewing the counts. A previously reviewed ceiling still applies. Then run `substrate bootstrap --repo-only --checkpoint`, which adds the 1.x scaffold that `update` leaves alone, such as the Claude `WorktreeCreate` and `WorktreeRemove` hooks behind `claude --worktree`. Both checkpoints are local. Run the gate and review the commits before pushing. Omit `--repo-only` when you also intend to install the user-level harness shared with other repositories.

## Rollback to 0.4.7

Start in the consumer root with a clean vendored kit. Set `old` to the directory containing the checksum-verified `substrate` and `substrate-engine` from the [0.4.7 release](https://github.com/mp-pinheiro/substrate/releases/tag/v0.4.7). Run:

```bash
PATH="$old:$PATH" SUBSTRATE_NO_USER_HARNESS=1 "$old/substrate" update --apply --force --repo-only
```

`--force` permits the downgrade. The environment variable keeps the released 0.4.7 wrapper from installing the user harness despite `--repo-only`. The command restores the 0.4.7 kit and leaves other working changes in place. Check `.substrate/VERSION`, run the 0.4.7 gate and review the rollback diff. If the upgrade checkpoint also changed `substrate-baseline.json`, review that change separately; downgrading the kit does not roll back later source edits or baseline decisions. A 1.0 harness can remain installed with the 0.4.7 kit.

The 0.4.7 installer leaves two 1.x additions in place. `.claude/settings.json` keeps the `WorktreeCreate` and `WorktreeRemove` groups whose command starts with `substrate-engine workspace`, which would make `claude --worktree` call a command that 0.4.7 lacks, and local Git config keeps the `substrate-baseline` merge driver. Remove both in the consumer root after the rollback:

```bash
settings=.claude/settings.json
if tmp=$(mktemp "$settings.XXXXXX"); then
    if jq '.hooks |= with_entries(if .key == "WorktreeCreate" or .key == "WorktreeRemove" then .value |= map(.hooks |= map(select((.command // "") | startswith("substrate-engine workspace ") | not)) | select(.hooks != [])) else . end | select(.value != []))' "$settings" > "$tmp"; then mv "$tmp" "$settings"; else rm -f "$tmp"; fi
fi
git config --local --unset-all merge.substrate-baseline.driver
attributes="$(git rev-parse --git-common-dir)/info/attributes"
if tmp=$(mktemp "$attributes.XXXXXX"); then
    rc=0
    grep -Fvx 'substrate-baseline.json merge=substrate-baseline' "$attributes" > "$tmp" || rc=$?
    case $rc in 0|1) mv "$tmp" "$attributes" ;; *) rm -f "$tmp" ;; esac
fi
```

Each file is rewritten through a temporary file beside it and replaced only when its filter succeeds, so a read error leaves the original in place, and every other hook and attribute rule is kept.
