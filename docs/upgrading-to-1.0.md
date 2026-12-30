# Upgrading to Substrate 1.x

This page covers previewing and applying a 1.x kit in a consumer repository and returning to the previous release. Installing a new CLI or user-level runtime alone does not change the repository's rules. `substrate upgrade` installs the new CLI and leaves a 0.x repository on its kit, so the steps below still apply. Check `.substrate/vendor.json` for the active kit.

## Preview the upgrade

1. Keep the previous release's `substrate` and `substrate-engine` together in a separate directory. A published old kit needs a matching engine on `PATH` or in the engine cache. If it is not cached, download and verify the matching release while you still have access.
2. Run `substrate update` at the consumer root with the candidate CLI. It compares plan commands, comment and prose findings, test selection markers and verifier files without running the plan commands or applying changes. It includes repo-local profiles.
3. Review the preview and fix inputs that would fail the new gate. In particular, check the following before accepting any new baseline:

| Area | What to review |
| --- | --- |
| Plan checks | A checked item that exits `3` now fails. Mark a network-dependent check with `remote: ` after ` :: ` and return `69` only when remote evidence is unavailable. Contrary evidence must fail. Inspect scripts called by the plan as well as the literal commands. |
| Protected paths and generated files | Replace path exception objects without `match`. An optional `except` list narrows only that entry. Edit the source for a contract output, then run the exact `regen` configured in `substrate.json` from the repository root. |
| Tests and CI | Remove accidental skips or focus markers. A reviewed test exception uses a line-scoped `gate:allow-skip`. Edits to governed CI and test configuration require approval in an agent session; use the source for any generated workflow. |
| Comments and prose | An upgraded repository without `comment.policy` keeps `intent`. New blocking findings fail even if the file's count is unchanged. Review new findings with `substrate comments`. A marker belonging to another rule does not exempt prose beside it. Set `comment.policy` to `directives` only with approval and run `substrate baseline` before committing that switch so unchanged comments are counted under the new policy. |
| Docs profile | Classify tracked Markdown before removing broad `unscanned` entries. The [documentation profile contract](contracts.md#documentation-profile) covers link and example checks. |
| Dependencies and authors | Commit the matching workspace lockfile when changing direct Python or JavaScript dependencies. If `codeowners_authors` is enabled, make sure CODEOWNERS lists the author's literal email. Use `git var GIT_AUTHOR_IDENT` for Git or inspect the jj working-copy author. |
| Workspaces | Check the current jj and Git requirements in `internal/workspace/repo.go`. In each existing secondary checkout, run `substrate workspace bookmark <bookmark>` before publishing from it. Workspaces have separate receipts, so their first push after the upgrade reruns the gate. |

An agent session without a UI or unable to prompt for permission refuses edits that require approval. Use an interactive session or make the approved edit yourself.

If `directives` already landed without recording its counts, run `substrate gate` and review the affected metric keys. After approval, set `metrics` to the exact comma-separated keys and `reason` to the approved explanation, then run `substrate baseline --accept-regression="$metrics" --reason "$reason"`. Review the baseline diff before committing it.

## Resolve baseline conflicts

For a conflict after a jj rebase, run `substrate baseline resolve` or `substrate workspace sync`. In a Git rebase, the merge driver keeps the baseline from the side being rebased onto. In a Git merge, it keeps the side that matches trunk's baseline. If neither side matches, the conflict is left for review.

Use `substrate baseline resolve --onto <rev>` during a Git merge when the approved baseline from that revision matches one of the sides. If neither side matches, review the two versions before continuing the merge. Do not merge in higher ceilings by hand; use the [baseline procedure](../guides/working-with-the-gate.md#change-a-baseline) for an approved increase.

## Apply and verify

1. Run `substrate update --apply --repo-only --checkpoint`. Add `--accept-baseline` only after reviewing existing test-marker debt that needs a first ceiling; this option cannot raise an existing reviewed limit.
2. Run `substrate bootstrap --repo-only --checkpoint` to apply the scaffold changes that update leaves alone, including repository workspace hooks. Omit `--repo-only` only if you also want the shared user-level runtime changed.
3. Run `substrate gate` and review the local commits before publishing. If a checkpoint rejects a new ceiling, review the specific metric and follow the [baseline procedure](../guides/working-with-the-gate.md#change-a-baseline). Do not edit the receipt, baseline or `.substrate/` by hand.

## Rollback to 0.4.7

1. Start at the consumer root with no pending changes under `.substrate/`. Set `old` to the directory holding the checksum-verified CLI and engine from the [rollback release](https://github.com/mp-pinheiro/substrate/releases/tag/v0.4.7). Keep the previous CLI first on `PATH` for the rollback.

   ```sh
   PATH="$old:$PATH" SUBSTRATE_NO_USER_HARNESS=1 "$old/substrate" update --apply --force --repo-only
   ```

2. Remove the workspace and read-note hook registrations that the old installer leaves behind. This updates only the named hook commands in the consumer's `.claude/settings.json` and preserves other hooks. The legacy engine cannot run those commands.

   ```sh
   settings=.claude/settings.json
   if [ -f "$settings" ] && tmp=$(mktemp "$settings.XXXXXX"); then
       if jq '.hooks |= with_entries(.value as $before | .value |= map(. as $group | .hooks |= map(select((.command // "") as $c | ($c | startswith("substrate-engine workspace ")) or $c == "substrate-engine hook read-note" | not)) | select(.hooks != [] or $group.hooks == [])) | select(.value != [] or $before == []))' "$settings" > "$tmp"; then
           mv "$tmp" "$settings"
       else
           rm -f "$tmp"
       fi
   fi
   ```

3. Remove the newer baseline merge driver and its repository-local attribute entry. Leave the other attributes in place. The temporary file is only installed if the filter read succeeded.

   ```sh
   git config --local --unset-all merge.substrate-baseline.driver
   attributes="$(git rev-parse --git-common-dir)/info/attributes"
   if [ -f "$attributes" ] && tmp=$(mktemp "$attributes.XXXXXX"); then
       rc=0
       grep -Fvx 'substrate-baseline.json merge=substrate-baseline' "$attributes" > "$tmp" || rc=$?
       case $rc in 0|1) mv "$tmp" "$attributes" ;; *) rm -f "$tmp" ;; esac
   fi
   ```

4. Inspect `.substrate/VERSION`, run `PATH="$old:$PATH" "$old/substrate" gate` and review the rollback diff. The downgrade does not revert later source edits or baseline decisions. Review any baseline change separately. The 1.x user-level runtime can stay installed alongside a consumer pinned to the older kit.
