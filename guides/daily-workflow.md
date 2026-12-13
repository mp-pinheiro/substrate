# Daily Workflow

The loop for any change, human- or agent-driven:

```
scope → edit → direct verification → checkpoint → explicit push
```

## 1. Scope (optional but pays off for non-trivial tasks)

Use the `context-pack` skill to produce a brief in `.pi/plans/<slug>.md`: goal, exact files, contracts that apply, one exemplar file to imitate, non-goals, acceptance. Then implement in a **fresh session** against that pack. Rationale: agents miss context they didn't load; the pack makes the right files impossible to miss.

Acceptance items use the tracked, executable form (enforced by `15-tracking.sh`, executed by `substrate audit`):

```
- [ ] claim in plain words :: verify-command-that-exits-0
```

Both skills (`context-pack`, `review`) are installed into `.claude/skills/` by `substrate init` when absent.

## 2. Edit — and what the hooks will do

Write-time hooks run on every Write/Edit and every mutating Bash command in both harnesses (Claude Code hooks and the omp extension). Some paths are blocked outright:

```
blocked: baseline changes are checkpoint/baseline-transaction owned; use the sanctioned checkpoint workflow
blocked: .substrate/<file> is vendored substrate core ...
blocked: <file> is a symlink to <target> ...
blocked: <file> is protected by substrate.json protected_paths
```

A block means the write was rejected. Other paths ask you first: `CLAUDE.md` and `AGENTS.md` at any depth, the root `substrate.json`, and the repo's `ask_paths` globs. Claude Code shows its permission prompt and omp asks in its UI; a session without a UI blocks the change. The checkpoint never commits these paths, so you commit an approved edit yourself. If a rule is wrong, change it at its source in the kit (`internal/policy/`) rather than working around it.

On a 1.x kit, the write hook refuses an edit that adds a blocking comment finding before the file changes:

```
substrate: this edit adds comments the comment policy refuses
src/foo.sh:12: narration: # now we check the thing
Delete these comments, or move the fact into names or structure. A comment that stays states a reason, invariant, unit or external constraint the code cannot show, ...
```

After every write, including writes from shell commands, the post-tool scan checks the changed files the same way. Fix the finding by deleting the comment or encoding the fact in names or structure. A new `gate:allow-comment` marker asks for your approval. The rules, the advisory findings and the read note are described in [`docs/contracts.md`](../docs/contracts.md#comment-and-prose-policy).

## 3. Verify and checkpoint

Run the changed behavior directly. OMP then calls its `substrate_checkpoint` tool; Claude's lifecycle supplies the equivalent session-bound command. The transaction commits only agent-owned paths: it runs the gate, lowers improved baseline ceilings atomically, commits locally with jj/Git, and records a receipt. When unowned pending work exists it gates the exact commit tree in an isolated candidate, leaves the unowned paths in place, and surfaces them; a checkpoint that ends clean reruns the gate in place and records a reusable exact-state receipt. At session stop, green owned work is checkpointed automatically. It never pushes.

For a human-driven change:

```sh
substrate checkpoint --message 'fix(scope): concise subject' --path path/to/file
```

Initial baseline creation remains explicit:

```sh
substrate baseline
```

`budgets.max_file_lines` is the per-file line target, not a hard cap. The gate ratchets `oversized_files`, the count of claimed files above the target: existing offenders are grandfathered by the baseline, a new one reds the gate. Split it, accept `oversized_files` with a written reason, or request a reviewed `substrate.json` target change. Ordinary ratchet regressions require an explicit keyed acceptance and written reason.

## 4. Push

Push remains a user decision. `jj push` and Git's pre-push hook accept the checkpoint receipt only while the revision, working tree, refs, configuration, vendored checks, and toolchain still match exactly; otherwise they rerun the gate. There is no configuration opt-out. Because jj exposes no native push hook, an unsupervised low-level `jj git push` is outside the installed alias; OMP and Claude intercept the same command when an agent issues it.

```
push blocked: fix the failing gate checks first
```

## 5. Review (when it matters)

The `review` skill runs the gate, reads the diff, and reports findings only with `file:line` citations — tool-grounded, not vibes. Use it before pushing anything you wouldn't want to debug later.

## Repository maintenance

Kit synchronization uses a separate transaction from an agent checkpoint:

```sh
substrate bootstrap --checkpoint
substrate update --apply --checkpoint
```

Substrate renders and gates a scratch candidate before replacing managed paths. The checkpoint commit contains only those paths; unrelated dirty work remains in place. A run without `--checkpoint` can preserve or merge dirty repo-owned scaffold inputs, but leaves them uncommitted. Checkpoint mode refuses those inputs. Other dirty managed overlap or concurrent changes stop the command. If apply, commit, repository runtime wiring, or user-harness synchronization is interrupted, rerun the same command. The repository receipt identifies the unfinished phase. Neither command pushes.

Use `--accept-baseline` only for the first baseline, `--repo-only` to skip user-harness synchronization, and `--json` when another tool will consume the receipt.

## Daily maintenance report

OMP and Claude refresh ignored local `substrate-report.md` state at session start when it is due. GitHub refreshes the durable open `substrate-report` issue every day at 06:00 UTC. Render the current report without writing local state with:

```sh
substrate report
```

The report is advisory. It separates duplicate-code candidates, possible dead code, baseline limits, and raised ceilings, and its age or generation never changes the gate verdict.
