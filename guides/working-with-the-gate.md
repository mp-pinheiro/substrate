# Working with the gate

This page explains how to resolve failures from `substrate gate`. Read the first failing check and its output. A finding means the check ran and rejected input. A missing detector or a tool error is an infrastructure failure and also fails the gate.

| Failure | What to do |
| --- | --- |
| Unclaimed file | Select an active profile that claims it, add a repo-local claim or get an entry reviewed for the `unscanned` ledger in `substrate.json`. Rerun `substrate bootstrap --checkpoint` after changing the active profiles. |
| Comment or prose | Fix the reported text. On a 1.x kit a new blocking finding fails even when the total count stays the same. Use only a reviewed line-scoped exception from the [comment and prose policy](../docs/contracts.md#comment-and-prose-policy). |
| Plan tracking | Correct the state or acceptance item. A committed plan must have completed checks or a recorded reason why there are none. Run `substrate audit <plan>` to execute its checked commands. |
| Duplication or file size | Extract repeated code or split the new oversized file. `substrate report` lists duplicate ranges. The `oversized_files` metric counts files past `budgets.max_file_lines`; the target itself is not an acceptable regression key. |
| Config or profile check | Fix the named file and line. Use the linter's line-scoped directive with a reason when an exception is necessary. |
| Secret detected | Remove it from pending work and revoke or rotate it if exposed. If it was pushed, coordinate history cleanup with the owner. `substrate gate --deep` scans reachable history as CI does. |

## Recover a failed check

1. Run `substrate doctor` if a tool cannot run or the kit is stale. Install the missing tool or use a matching engine. Check `.substrate/vendor.json` for the kit identity. Do not disable a check because its tool failed.
2. If `substrate-baseline.json` is corrupt, restore the reviewed version from VCS after inspecting any pending changes to it. For baseline conflicts, use `substrate baseline resolve` on a 1.x kit rather than merging limits by hand.
3. Run `substrate gate` again. If you changed the enforcement itself, use `substrate selftest` to check that bad inputs, a broken detector and a corrupt baseline are rejected in scratch space.

## Change a baseline

1. Fix the source first if you can avoid a regression. A plain gate reports an improvement without recording it. Run `substrate baseline --update` to record the first reviewed baseline or a better ceiling after a green check. Checkpoints tighten improved limits automatically.
2. If a higher limit is necessary, get the specific metric and reason approved. `ratchet.never_accept` in `substrate.json` may forbid the change, and `ratchet.tolerance` can already allow a small variation in a metric. Do not hand-edit `substrate-baseline.json`.
3. Run the approved operation with `--accept-regression=<metric>` and `--reason`. For example, replace the explanation in `substrate baseline --accept-regression=dup_pct --reason 'Explain why this duplicate is necessary'`. If a vendoring transaction itself raises the metric, give the same keyed acceptance and reason to `substrate update --apply --checkpoint`.
4. Review the generated baseline diff together with the change. An accepted ceiling stays in effect until a later checkpoint tightens it. `substrate report` lists accepted regressions.

An agent session may ask before running a baseline-changing command. Use a standalone command, without pipes or shell chaining, and approve only the metric and reason you reviewed. Restart existing sessions after a kit update so they use the new hooks.
