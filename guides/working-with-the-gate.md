# Working with the Gate

Task guide for reading `substrate gate` failures and acting on them. The canonical contracts (exit codes, ratchet semantics, hatches) are in [`docs/contracts.md`](../docs/contracts.md) — this page maps failure output to the fix.

## Failure → action

```
src/foo.xyz: claimed by no profile — add a profile claim or list it in substrate.json unscanned
[!] FAIL 05-unclaimed-source
```
Every tracked source file must be claimed by an active profile or listed in the `unscanned` ledger. Add the profile (`substrate.json` profiles + `substrate update --apply`), add a claim to a repo-local profile, or — for genuinely unscannable files — add a reviewed glob to `unscanned`.

```
src/foo.sh:12: narration: # now we check the thing
comment gate: remove the new findings (compared with origin/main at 1a2b3c4d) or move the fact into names or structure.
[!] FAIL 10-comments
```
Delete the flagged comment or move the fact into a name. Each file has its own grandfathered allowance in `substrate-baseline.json`, and new files have zero. On a 1.x kit, a new or edited comment that matches a blocking rule also fails when the file's count stays flat, and a new `gate:allow-comment` marker needs approval when an agent writes it. `11-prose` applies the same rules to governed Markdown. See [comment and prose policy](../docs/contracts.md#comment-and-prose-policy).

```
.pi/plans/foo.md — malformed acceptance item (want "- [ ] claim :: verify-cmd"): ...
.pi/plans/foo.md — committed plan with 2 unchecked item(s): a committed plan claims done
[!] FAIL 15-tracking
```
Plans are gated artifacts: exactly one `state:` line, acceptance items in executable form, committed state requires all boxes checked. Fix the plan file, or change its state honestly (supersede/abandon — a state, not silence).

```
[!] FAIL 20-duplication: 0.41% exceeds baseline 0.28%
```
You copy-pasted something jscpd can see. Extract the shared shape into a helper and call it from both sites. `substrate report` lists the worst clusters with file:line spans.

```
2 file(s) over the 500-line target (ratcheted as oversized_files): src/big.py (751), src/wide.py (612)
oversized_files: 2 (best 1)
[!] FAIL ratchet: metrics regressed beyond their grandfathered baseline
```
Split the new offender. `budgets.max_file_lines` is a target, not a hard cap: the gate ratchets `oversized_files`, the count of claimed files above it, so grandfathered files stay green and each new one reds. `max_file_lines` itself is reported only and cannot be accepted with `--accept-regression`; when a reviewed regression is unavoidable, accept `oversized_files`.

Ratchet findings are separate:
```
dup_pct: 0.31 (best 0.28)
[!] FAIL ratchet: metrics regressed beyond their grandfathered baseline
```
Refactor first. If the cheaper refactor is not viable, present the exact metric key and alternative to the user for an explicit acceptance.

```
invalid JSON: config/foo.json
[!] FAIL 40-data-validity
```
Fix the file; jq/yq must parse every tracked data file.

```
potential secrets in pending Git/jj work
[!] FAIL 50-gitleaks
```
Remove the secret and rotate it if it was published or otherwise exposed. Local gates scan pending work; `substrate gate --deep` and CI scan reachable history.

```
fixtures/bad-vet.go:9: ... (profile check output)
[!] FAIL 61-go-vet
```
Profile checks (60–79) print tool-native findings, each line `file:line — problem — fix`. Fix the finding; intentional exceptions use the tool's own line-scoped directive with a reason.

## Ratchets: improving and locking in

A plain gate reports improvements without writing the baseline:

```
[+] dup_pct: 0.26 improved on baseline 0.28 — run --update-baseline to lock it in
```

Agent checkpoints and repository maintenance with `--checkpoint` lower existing ceilings automatically after a green run. Manual baseline changes remain explicit:

```sh
substrate baseline --update                                     # establish debt or lock in a reviewed improvement
substrate baseline --accept-regression=dup_pct --reason "..."   # deliberate loosening; reason is committed to the baseline diff
```

A change to `core/` can nudge a ratcheted metric on its own, because deleting lines shrinks the denominator behind `dup_pct`. The vendor transaction then refuses to finish while its candidate's ratchet is red. Name the metric to let it through:

```sh
substrate update --apply --force --checkpoint --message '<=50 chars' \
    --accept-regression=dup_pct --reason "deliberately identical preamble across seven hooks"
```

`substrate_checkpoint` takes an optional `acceptRegression: ["<metric>"]` array and a required `acceptRegressionReason` string for the same purpose; `substrate_update` takes the same pair for a vendor transaction whose candidate gate reported a regression. Both open a confirm prompt that names the metrics and the reason, and a session without a UI is refused, so the review always reaches a person. The same holds for the shell forms: the Bash hook asks before a standalone `substrate` or `substrate-engine` command carrying `--accept-regression`, `--update-baseline` or `--tighten` runs, and blocks the flags anywhere else (chained, piped, redirected, substituted, or on another program).

When `substrate-baseline.json` exists, an absent metric key means zero tolerance, so new debt categories start at zero. `ratchet.never_accept` in `substrate.json` can forbid acceptance of specific metrics outright. `ratchet.tolerance` gives a ratio metric such as `dup_pct` an absolute slack above its best, so deleting unrelated lines no longer reads as a regression.

## Accept or refactor

Cost the refactor first and say what it costs. Accept when the growth is structural — the metric moved because the shape of the code changed and the cheaper alternative is worse than the debt: a deliberately identical safety preamble duplicated across hooks, a denominator that shrank because code was deleted, a file that grew because its one responsibility grew.

Refuse when the metric is within a small refactor of holding — a file that can shed lines into a sibling, a duplicate block that wants extracting. Refuse when the key is listed in `ratchet.never_accept`. A raised ceiling is permanent until someone pays it back, it appears in `substrate report` with its age until then, and the reason you write is reviewed in the diff.

## When the gate itself breaks

The gate fails closed. Infrastructure failures (check exit >= 2) are their own loud category and never read as "no findings":

```
[!] FAIL 20-duplication: jscpd failed (rc=7) — the gate cannot pass blind
[!] substrate-baseline.json is corrupt — restore it from VCS or rerun --update-baseline
```

Fix the tool (`substrate doctor` names what's missing and where to get it), not the check. If you ever see a green gate you don't trust, break something on purpose — `substrate selftest` does exactly that, systematically: slop injection must go red, a shimmed-broken tool must go red, a corrupt baseline must hard-exit.

## Harness hook timing

Write-time hooks arm when a session starts: installing or updating the kit mid-session leaves the running harness on the old hooks until restart. The deterministic backstops are `just gate` before push and CI — treat in-session hooks as fast feedback, not the only net.
