# Contributing

This page covers working on the Substrate kit itself. Use GitHub issues and pull requests for contributions, and follow the [code of conduct](CODE_OF_CONDUCT.md). Send vulnerability reports through the [private process](SECURITY.md).

## Prepare a checkout

1. Install Go, `just` and `jq` before building the kit on Linux. Clone into a directory separate from any kit or engine you use in another repository. Use the Forgejo URL when you have access or `https://github.com/mp-pinheiro/substrate.git` as a clone source. The push mirror owns GitHub's `main`.

   ```sh
   git clone https://forgejo.yfrit.com/fairfruit/substrate.git
   cd substrate
   just engine
   SUBSTRATE_ENGINE_BIN="$PWD/build/dev/substrate-engine" bin/substrate doctor
   ```

2. Install the tools reported by `doctor`. The active profile list is in `substrate.json`, the Go requirement is in `go.mod` and CI's install commands are in `.github/workflows/substrate-gate.yml`.
3. Change canonical files under `core/`, `profiles/`, `agents/` or `skills/` as appropriate. Do not hand-edit managed copies. Commit workflow edits before resynchronizing even if the workflow is repo-owned; checkpoint mode rejects dirty scaffold inputs.
4. Rebuild and re-vendor after changing canonical kit assets. The worktree option tells Substrate to use this checkout instead of a published pin. Run the gate on the result. `test/vendor-drift-test.sh` checks the vendored copy against the kit, including the generated jj workflow document.

   ```sh
   just engine
   SUBSTRATE_ENGINE_BIN="$PWD/build/dev/substrate-engine" bin/substrate bootstrap --from-worktree --repo-only
   just gate
   ```

## Verify a change

1. Run `just gate`. Run the test for the changed behavior, for example `just battery --only receipt-test,maintenance-test` for receipt or maintenance changes, or `test/matrix.sh go` for the Go profile. `just battery --list` prints the suite names. The runner uses a candidate engine and substitutes Gitleaks in suites that do not test secret scanning. Use `just cli` to build a candidate CLI beside the candidate engine.
2. Give a new check a negative fixture that it must reject. See [extending the gate](guides/extending-the-framework.md). A gate rule, exclusion or protected path change needs review. Do not lower a rule to hide a finding.
3. Report the checks you ran and their results in the pull request. CI runs the gate, Go tests and maintenance checks on `main` pushes and pull requests. The scheduled or manually dispatched gate also runs the profile matrix and plan audit.

## Cut a release

1. Use a clean checkout on canonical `main`. Keep candidate binaries out of the `PATH` other repositories use. Run `just rehearse` for the next major transition; the script gates a scratch release and exercises a consumer upgrade and rollback without publishing.
2. Review `VERSION` and choose the bump. Run `just bump patch`, `just bump minor` or `just bump major`. The command changes `VERSION`, repins the engine, re-vendors the kit, creates a local release commit and attempts a guarded push to `main`. Add `--accept-baseline` to the initial major bump only after reviewing the new verifier baseline; it cannot raise an existing reviewed ceiling.
3. If pushing fails after the commit, fix the failing guard or access problem and publish the existing release commit. Running another bump would create a different release.
4. Check `.github/workflows/substrate-release.yml` for the release run. A `VERSION` push to `main` starts stable publication only for a green revision. The workflow uses the forge-provided `GITHUB_TOKEN` and the configured `GH_APP_ID` and `GH_APP_PRIVATE_KEY` Actions secrets to publish on Forgejo and to the GitHub mirror.

The release job also cuts nightlies on its configured schedule or on manual dispatch. The scheduled job skips a tree that has not changed since the last applicable nightly. `VERSION` and `core/release-identity.sh` define the tag naming. The archives and `SHA256SUMS` are published together.
