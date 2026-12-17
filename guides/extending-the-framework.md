# Extending the gate

This guide explains where checks and policies belong and how to prove a new check can fail. See the [check contract](../docs/contracts.md#check-contract-checksdnn-namesh) for the script interface.

| Applies to | Source directory |
| --- | --- |
| Every repo | The kit's `core/checks.d` directory. |
| Repositories using one profile | The profile's `checks.d` directory. |
| One repo | Its root `checks.d` directory. Bootstrap vendors its checks. |

## Add a check

1. Use a check from the target directory as a starting point. Load `core/gate-lib.sh` through the installed `SUBSTRATE_DIR` and select files through the inventory rather than walking the tree. An excluded or unclaimed file must not become a scan target through a second file selection path.
2. Require the detector and pass the configuration it needs. Use Bash, jq and coreutils for shell checks. A tool failure must fail the gate in CI and on a workstation. Do not drop its error or depend on user-global configuration.
3. Print findings with the offending file, line when known and action to take. Exit `0` for a pass, `1` for findings and `2` or higher if the check could not run. Use `metric` for a measurement where lower is better and `metric_hi` when higher is better.
4. Pair the check with a negative test. For a profile, add the case to `check_fixtures` and run its matrix cell. For a core check, add it to the relevant selftest or integration suite. A passing happy path does not show that a check rejects a bad input.
5. Synchronize a consumer with `substrate bootstrap --checkpoint` and run `substrate gate`. Review existing debt before accepting a baseline. Never edit the installed copy in `.substrate/` to test the change.

## Change a write policy

Edit the common policy at its source under `internal/policy/` and update the kit's hook wiring for both supported agent runtimes. Reject a disallowed edit with a message that names the path and the next step. Protect symlink targets and governed paths instead of rewriting someone's work automatically. Keep exceptions narrow enough to review in a diff. Check the corresponding policy test and a consumer path before publishing the kit.

## Script pitfalls

Use explicit inputs for jq. Where `jq` is a jaq substitute, a separate `--argjson` value avoids the missing input seen with `jq -s`. Normalize a JSON object default in a separate Bash assignment rather than putting literal `{}` inside parameter expansion. With `pipefail`, cap output in the producer rather than piping it into `head`. Use the profile's configured `line` mode for zsh sources.
