# Upgrading a repository to Substrate 1.0

Installing the 1.0 CLI or user harness leaves repositories vendored at 0.4.x on their existing rules. Keep the 0.4.7 CLI and its `substrate-engine` together in a separate directory until the upgrade is verified. A published 0.4.x kit needs its matching engine on `PATH` or in the engine cache; the first download needs access to the GitHub release.

Run `substrate update` from the consumer root with the 1.0 CLI. The preview lists affected plan items, newly flagged comments, skip and focus markers per file, and tracked verifier paths that will require approval. It uses the candidate's profiles, including the repository's `substrate-profiles/`, and does not run plan commands or change the repository.

- **Audit.** An oracle that exits 3 fails a checked item or a committed plan. For a forge query, put `remote: ` immediately after ` :: ` and return 69 only when remote evidence is unavailable. A reachable forge returning contrary evidence must still fail. A 69 on an unmarked item also fails. The preview finds literal `exit 3` or `return 3` in plan commands; review scripts called by an oracle for the same convention.
- **Shell writes.** The hooks evaluate compound commands and check the resulting tree for governed edits or deletions. Restoring governed files with Git, editing them in place or writing through a pipeline can now block or ask. Use `substrate update` for `.substrate/`, the baseline transaction for ratchet changes, and the approved edit flow for policy. Reading these paths remains allowed. Fix a generated contract output by changing its source and running its declared generator.
- **Path rules.** An entry in `protected_paths` or `ask_paths` must be a string glob or an object with a `match` glob and optional `except` list. Replace legacy objects without `match` before applying. For example, `{"match":".env*","except":[".env.example"]}` leaves the root template editable; add the corresponding `**/` rule for nested templates. Each exception applies only to its own entry. Built-in blocks and contract outputs still take precedence.
- **Comment exemptions.** A different rule's `gate:allow-*` marker no longer exempts prose on the same line from the comment classifier. A standalone marker still passes. Remove narration and keep `gate:allow-comment` only where removing it would introduce a finding. `substrate report` lists unused markers it can evaluate. The kit cannot decide whether a repo-local check used its own marker.
- **Verifier edits.** Edits to `.github/workflows/`, `.forgejo/workflows/` and test-runner configuration declared by active profiles ask for permission in Claude Code and omp. An omp session without a UI blocks the edit. Use an interactive session to review it or edit it yourself. A managed workflow has the same approval rule; edit its source when the installer generates it. Mixed manifests such as `package.json` and `pyproject.toml` do not ask merely because they can contain test configuration.
- **Test selection.** Each additional skip, xfail or focus marker above a test file's baseline fails the gate with a line number. Remove accidental skips and focused tests. A deliberate, reviewed exception uses `gate:allow-skip` in a comment on the same line. Review the preview counts before adopting existing debt.

Apply the upgrade with `substrate update --apply --repo-only --checkpoint`. A repository with existing test markers to grandfather can use `substrate update --apply --repo-only --checkpoint --accept-baseline` after reviewing the counts. A previously reviewed ceiling still applies. The checkpoint is local. Run the gate and review the commit before pushing. Omit `--repo-only` when you also intend to install the user-level harness shared with other repositories.

## Rollback to 0.4.7

Start in the consumer root with a clean vendored kit. Set `old` to the directory containing the checksum-verified `substrate` and `substrate-engine` from the [0.4.7 release](https://github.com/mp-pinheiro/substrate/releases/tag/v0.4.7). Run:

```bash
PATH="$old:$PATH" SUBSTRATE_NO_USER_HARNESS=1 "$old/substrate" update --apply --force --repo-only
```

`--force` permits the downgrade. The environment variable keeps the released 0.4.7 wrapper from installing the user harness despite `--repo-only`. The command restores the 0.4.7 kit and leaves other working changes in place. Check `.substrate/VERSION`, run the 0.4.7 gate and review the rollback diff. If the upgrade checkpoint also changed `substrate-baseline.json`, review that change separately; downgrading the kit does not roll back later source edits or baseline decisions. A 1.0 harness can remain installed with the 0.4.7 kit.
