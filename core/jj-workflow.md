# Version Control Workflow

This repo is a **colocated [Jujutsu](https://jj-vcs.github.io/jj/) + git** repository: `jj` is
the primary interface and a real `.git/` directory sits alongside `.jj/`. Plain `git` still
works for **reading** (`log`/`status`/`diff`/`show`), but the engine's enforce-jj hook
blocks mutating git — every VCS change goes through jj.

> Git's `HEAD` is left **detached** on purpose — jj drives the working copy, so there is no
> checked-out git branch. Don't `git push`; use `jj git push`.

**The jj mindset.** `@` (the working copy) is snapshotted continuously; commit early and often
with `jj commit`, because commits are local and cheap. The checkpoint transaction records the
commit and its publication bookmark; do not use generic history rewinds to recover a blocked
checkpoint. Never hoard finished work in an uncommitted `@` — a step you didn't checkpoint is
not a recoverable publication point. Committing is local; **pushing** is the explicit user action
that publishes to a remote.

## One-time user config

Set once per machine with `jj config edit --user` (`~/.config/jj/config.toml`):

```toml
[revset-aliases]
# Protect already-pushed history: rewriting a commit that is on a remote breaks PRs,
# so treat every remote bookmark as immutable (jj will refuse to rebase it).
'immutable_heads()' = 'builtin_immutable_heads() | remote_bookmarks()'

```

`jj b` is a built-in shorthand for `jj bookmark`.

**This repo also enables auto-advance for `main`** — repo-scoped, applied via:

```
jj config set --repo experimental-advance-branches.enabled-branches '["main"]'
```

Set `"jj": { "auto_advance_trunk": false }` in `substrate.json` and rerun `substrate bootstrap` to turn trunk auto-advance off for the repo. Bootstrap then sets the repo-level list to `[]`, which also overrides a user-level `enabled-branches`.

On 1.x kits, a checkpoint creates or fast-forwards the local publication bookmark and leaves it in place with the command to move it when a backward or sideways move or conflict resolution would be required.
No generic bookmark-advance command is recovery for a blocked checkpoint.

## Model: trunk-based on `main`

- `main` is a **bookmark** (jj's word for a branch), not a moving `HEAD`, configured to
  **auto-advance** on `jj commit` / `jj new`, so it tracks your latest finished change with no
  manual step (it also follows commits rewritten by `jj rebase` or amend).
- Work lands directly on `main`. Use a feature bookmark only when you want a PR/review.
- Keep the remote in sync: push after finishing a change.

## The change cycle

jj has no staging area — edits are snapshotted continuously into `@`. A fresh empty `@` with
"no description set" is normal; it is where your next edits go. Commit each finished step as you
go — not once at the end:

```
# edit files for one logical step — `jj status` / `jj diff` show what's in @
jj commit -m "type: subject"      # finalize this step; main auto-advances to it
```

Messages **must be [Conventional Commits](https://www.conventionalcommits.org)** —
`type(scope): subject` (`feat`, `fix`, `docs`, `refactor`, `perf`, `test`, `build`, `ci`,
`chore`, `revert`; append `!` for a breaking change). A PreToolUse hook rejects `jj commit` /
`describe` / `squash` messages that don't match.

Use path-scoped `jj commit <files> -m "…"` to split unrelated changes sitting together in `@`.

Those commands are for a human shell. OMP and Claude agents finish owned work through `substrate checkpoint`; their enforcement blocks a direct `jj commit` and lets the checkpoint gate, tighten, and commit the exact owned paths. On a 1.x kit the guard also recognizes commit forms behind jj and git global options (`jj --no-pager commit`, `git -c user.name=x commit`), jj's default and configured aliases (`jj ci`, `jj desc`), git aliases, and `jj split` and `jj metaedit`. Kit maintenance uses the same boundary: `substrate bootstrap --checkpoint` and `substrate update --apply --checkpoint` create their own path-scoped local commits while leaving unrelated `@` changes in place. Neither path pushes.

When work is ready to leave your machine:

```
jj push                           # guarded: exact receipt or gate, then push main
jj git push                       # low-level transport; guarded only inside an agent harness
```

`jj push` is a substrate-installed alias (`substrate init` wires it per clone): it calls the
receipt-aware push guard and delegates to `jj git push` only when green. OMP and Claude
intercept a direct agent-issued `jj git push` with the same guard. jj itself exposes no native
push hook (jj-vcs/jj#403), so a direct command from an unsupervised shell is outside that
interception; use `jj push`.

If a push says **"Nothing changed"**, stop and inspect the checkpoint receipt and its
`publicationBookmark`; do not mutate refs to retry. A bare guarded `jj push` targets only
that receipt bookmark, while selecting another bookmark or remote remains an explicit user action.

## Navigating through time (jj's core power)

| To … | Do |
|------|----|
| See every operation (incl. auto-snapshots), newest first | `jj op log` |
| Inspect the commit graph | `jj log` |
| Amend an earlier commit in place | `jj edit <rev>` |
| Start a new change on top of any commit | `jj new <rev>` |
| Pull specific files from another revision into `@` | `jj restore --from <rev> [paths]` |
| Drop `@`'s uncommitted edits (reset to parent) | `jj restore` |
| Discard a whole commit | `jj abandon <rev>` |
| Diff any two points | `jj diff --from <rev> --to <rev>` |


## Sending a PR instead of committing to main

```
jj git push -c @-              # -c/--change; auto-names a bookmark (e.g. push-xyz)
gh pr create --head push-xyz

# or a named bookmark:
jj bookmark set my-feature -r @-
jj git push --bookmark my-feature
```

Address review comments by adding a commit on top, then explicitly update the intended
feature bookmark with `jj bookmark set my-feature -r @-` and push it. Because pushed
bookmarks are immutable (config above), you won't accidentally rewrite them.

## Updating from the remote (there is no `git pull`)

```
jj git fetch
jj rebase -d main             # move your in-progress work onto the updated main
```

If the rebase leaves `substrate-baseline.json` conflicted on a 1.x kit, run `substrate baseline resolve`. In a workspace, `substrate workspace sync` fetches, rebases and resolves the baseline in one step.

## Parallel work in workspaces

On a 1.x kit, give each parallel task its own checkout of the repository. `substrate workspace new <name> --from main` creates the checkout `.workspaces/<name>`, which is a jj workspace in a jj repository (in a colocated repository it is also a git worktree) or a git worktree on a new branch in a git repository. Workspaces in a jj repository need jj 0.47.1 or later, and a colocated repository also needs Git 2.42 or later. Set `"workspaces": {"root": "<dir>"}` in `substrate.json` to use another directory inside the repository. The command adds the directory to `.git/info/exclude` and records the workspace's publication bookmark, which is its name unless `--bookmark` names another. In a jj workspace it also turns trunk auto-advance off and `snapshot.auto-update-stale` on, so a plain `jj commit` there leaves `main` where it is.

Each checkout keeps its own state. Agent sessions track ownership in the checkout they edit, and `substrate checkpoint` commits there and advances that checkout's bookmark. Gate receipts are stored per checkout, so `jj push` in a workspace publishes only its own bookmark and never reuses another checkout's receipt. A secondary checkout without a recorded bookmark refuses to publish. `substrate workspace bookmark <bookmark>` records one for a workspace created by hand, and the same command starts the next PR of a stack without moving the previous bookmark. A checkpoint that starts while another checkout's checkpoint holds the repository lock waits for it to finish.

| Task | Command |
|------|---------|
| Create a workspace | `substrate workspace new <name> [--from <rev>] [--bookmark <bookmark>]` |
| List checkouts with their bookmark, ahead and behind counts, stale state, sessions holding pending work and unpushed commits | `substrate workspace list` |
| Rebase onto the updated trunk | `substrate workspace sync [--onto <rev>]` |
| Record or change the publication bookmark | `substrate workspace bookmark <bookmark> [--checkout <path>]` |
| Remove a finished workspace | `substrate workspace done <name>` |

`sync` fetches when a remote exists, rebases the checkout's commits onto the trunk, resolves `substrate-baseline.json` conflicts to the trunk's version and reports a read-only gate verdict. The next checkpoint tightens improvements. `done` refuses while the workspace holds owned work or unpushed commits; otherwise it removes the checkout together with its registry record, receipt and session ledgers.

Agents enter a workspace by running commands in it. omp's `substrate_workspace` tool creates one and binds the session to it; Bash keeps its working directory, so commands for the workspace start with the `cd .workspaces/<name> &&` prefix that the turn prompt shows, and `substrate_checkpoint` takes an optional `checkout` to pick a checkout explicitly. `claude --worktree <name>` creates the same workspace through Substrate's `WorktreeCreate` hook and runs the Claude session inside it. A session that edits several checkouts commits each through its own checkpoint, and the stop check covers all of them. While a session has uncommitted work in one checkout, the guard refuses jj commands that rewrite history or move `@` in another checkout of the same repository.

### Baseline merges

Substrate resolves conflicting edits of `substrate-baseline.json` to the trunk's version. The gate then compares the merged tree against the trunk's ceilings, and the next checkpoint tightens improvements. A metric above the trunk's ceiling plus its tolerance fails until `--accept-regression=<metric>` with a reason raises it, except that a comment or prose count whose excess sits on unchanged text passes locally and the next checkpoint records it. An `accepted` record from the rebased branch is shown as context and never applied. In git, the merge driver installed in the repository's local config and `info/attributes` runs whenever both sides changed the file, even on different lines, so `git rebase main` and `git merge main` never stop on it and take the trunk's version of any edit both sides made; finish the rebase or merge before gating. jj does not read `.gitattributes` and merges edits to different lines itself, so only overlapping edits conflict there; run `substrate baseline resolve` after a rebase leaves baseline conflicts, or let `substrate workspace sync` resolve them. A baseline edit that replays without a conflict, such as one made only on the branch, lands like any other file change and shows in the reviewed diff. Resolution never raises a ceiling, so agents may run it without approval.

## Gotchas

- If jj reports a non-tracking `main@origin`, run once: `jj bookmark track main --remote=origin`.
- Read-only git (`log`/`status`/`diff`/`show`) and release `git tag` / `git push origin vX.Y.Z`
  stay allowed by the hook; everything else mutating goes through jj.
- **Line endings (repo-specific).** jj does not honor `.gitattributes` (jj-vcs/jj#53), and this
  repo marks `wsl-mounts/*.{bat,vbs,ps1}` as `text eol=crlf`. Without help, jj reads the CRLF
  worktree, compares it to the LF blob git stores, and reports those files permanently modified —
  and a `jj commit` would bake CRLF into the blobs, fighting `.gitattributes`. So this repo sets
  `working-copy.eol-conversion = "input"`, which makes jj check those files in as LF, matching
  git. Caveat: `input` does not convert on the way out, so if jj ever *materializes* those files
  (`jj restore`, checking out an older rev) they land on disk as LF. `git status` flags it;
  `git checkout -- wsl-mounts/` puts CRLF back. Do not use `input-output` — it is repo-wide and
  would rewrite every Linux dotfile (`.zshrc`, `bootstrap.sh`) to CRLF.
- **The repo-scoped config is machine-local.** jj keeps `--repo` settings in
  `~/.config/jj/repos/<hash>/config.toml`, not inside `.jj/`, so neither the auto-advance nor the
  EOL setting travels with a clone. Re-apply both after cloning this repo elsewhere.

## Cheat sheet

| Task | Command |
|------|---------|
| Working-copy status | `jj status` |
| History (graph) | `jj log` |
| Finalize a change | `jj commit -m "…"` |
| Publication bookmark | checkpoint receipt's `publicationBookmark` |
| Push trunk (gated) | `jj push` |
| Push a PR branch | `jj git push -c @-` |
| Fetch from remote | `jj git fetch` |
| Amend an earlier commit | `jj edit <rev>` |
| Start parallel work (1.x) | `substrate workspace new <name> --from main` |
| Rebase a workspace onto trunk (1.x) | `substrate workspace sync` |
| Resolve baseline conflicts (1.x) | `substrate baseline resolve` |
