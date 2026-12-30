# Daily workflow

This page explains how to check, commit and publish work in a repository that uses Substrate.

## Check and publish a change

1. Edit the source and run a direct check of the changed behavior. If a path is blocked, check `protected_paths`, `ask_paths` and generated-output contracts in `substrate.json`. Ask the maintainer before changing repository policy. Edit a generated file's source and run the contract's exact `regen` command rather than writing to the output. Do not write through symlinks or edit `.substrate/` or the baseline by hand.
2. Run `substrate gate` or `just gate`. [Gate troubleshooting](working-with-the-gate.md) covers failures. Set the first baseline explicitly after reviewing existing debt.
3. Review and commit approved edits to paths that require approval yourself in a terminal. A checkpoint leaves those paths uncommitted even after you approve the edits. For example, use `git commit -m 'chore: update gate policy' -- substrate.json` in Git or `jj commit substrate.json -m 'chore: update gate policy'` in jj.
4. Checkpoint the other finished paths with a Conventional Commit subject. Replace the example path and message before running this command:

   ```sh
   substrate checkpoint --message 'fix: handle empty input' --path path/to/file
   ```

5. Review the commits and push separately. Use `git push` with the installed pre-push hook in a Git checkout. Use `jj push` with the installed alias in a jj checkout. If you committed policy separately and the bookmark no longer matches the last checkpoint receipt, name the intended bookmark explicitly, as in `jj push --bookmark main`. The guard reuses a valid receipt or runs the gate again. Raw `jj git push` from an ordinary shell bypasses the alias.

The checkpoint gates the selected work, records tighter ceilings and leaves unrelated paths alone. If a jj push says `Nothing changed` or reports a moved bookmark, inspect the checkpoint's `publicationBookmark` before changing any refs. Use `jj status`, `jj diff` and `jj op log` to inspect working changes and history. An interrupted checkpoint is recovered through its own command rather than `jj undo` or a manual bookmark move.

In a colocated checkout, a detached Git `HEAD` is normal. Read with Git if needed; use jj to work on the checkout. Keep remote bookmarks immutable so published history is not rewritten. Run `jj git fetch` and `jj rebase -d main` to move unpublished work onto the updated trunk. Run `jj bookmark track main --remote=origin` if the trunk is not tracking. Substrate configures trunk auto-advance per clone; set `jj.auto_advance_trunk` in `substrate.json` and rerun bootstrap if the repository needs it disabled. A release-tag workflow is separate from an ordinary change push.

## Maintain the repository

1. Run `substrate upgrade` in the repository after a release. It installs the new command and then runs `substrate bootstrap --checkpoint` with it. A repository whose gate fails stays on its old kit; fix the reported check and run `substrate upgrade` again. It stops before a new major kit version, which needs the preview in the [upgrade guide](../docs/upgrading-to-1.0.md).
2. Run `substrate update` to preview a new kit. Use `substrate update --apply --checkpoint` to change the vendored copy, or `substrate bootstrap --checkpoint` to also synchronize the scaffold. Add `--repo-only` when you do not want to change the user-level runtime.
3. If the command reports overlapping edits or concurrent changes, resolve that work first. Substrate renders and gates a candidate before replacing managed files. Checkpoint mode refuses dirty repo-owned scaffold inputs instead of absorbing them. Unrelated work stays in the checkout. An installed skill or agent with a Substrate ownership marker is kit-managed; unmarked files with the same names remain repo-owned.
4. If an apply, commit or runtime sync is interrupted, rerun the same command. Maintenance prints a human summary even with `--json`. Tools should read `./substrate/maintenance-receipt.json` relative to the VCS metadata directory. In Git or colocated jj, find that directory with `git rev-parse --git-common-dir`; in native jj, use the primary checkout's `.jj`. A successful `substrate checkpoint --json` prints its own receipt to stdout. Neither maintenance nor checkpoint pushes.

Read the [upgrade and rollback guide](../docs/upgrading-to-1.0.md) before a major kit upgrade. Run `substrate report` for an advisory list of maintenance candidates. The scheduled report updates an issue; its timing is set in `.github/workflows/substrate-report.yml`.

## Use a separate checkout

1. With a 1.x kit, run `substrate workspace new fix-input --from main` from the primary checkout. Use the path it prints. The command creates a jj workspace or Git worktree and records its publication bookmark. `workspaces.root` in `substrate.json` sets the parent directory.
2. Run `substrate workspace sync` from inside the new checkout when trunk advances. It fetches when a remote exists, rebases the work and resolves conflicting baseline edits to trunk. If a plain jj rebase left the baseline in conflict, use `substrate baseline resolve` before checkpointing.
3. Run the checkpoint in that checkout. Use `substrate workspace bookmark <bookmark>` there if you created it manually or need to record a different publication bookmark. Its receipt is separate from the rest of the repository.
4. A new Git worktree branch has no upstream. For its first publication, run `git push --set-upstream origin fix-input` from the worktree, substituting the actual remote and branch. This runs the installed Git push guard. Use `jj push` in a jj workspace.
5. Check `substrate workspace list` before removing a finished checkout. Run `substrate workspace done fix-input` after publishing or discarding the work. It refuses to remove a workspace with pending owned work or unpushed commits.
