# Substrate

Substrate installs quality checks in Git and Jujutsu repositories on Linux. Developers can run the same gate that checks commits, pushes and CI. Language profiles choose the checks. A baseline records existing findings so the gate can reject new debt. Substrate is unrelated to the Parity blockchain framework.

- [Forgejo](https://forgejo.yfrit.com/fairfruit/substrate) is the canonical source. The [GitHub mirror](https://github.com/mp-pinheiro/substrate) provides releases for machines without Forgejo access.
- `fairfruit/dotfiles` is a consumer with its own kit pin and local checks. [Contributing](CONTRIBUTING.md) explains how to develop the kit without changing the tools installed for other repositories.

## Install the command

1. Install Go using `go.mod` as the version reference if you build from source. Install Bash, Git, jq, Bun and Gitleaks for the gate. Profiles add requirements of their own; their tool lists are under `profiles/`. Jujutsu is optional.
2. Install the stable command and put its bin directory on your `PATH`. Use a release tag in place of `latest` if you want a particular stable or nightly build. You can instead download the Linux archive for your architecture from [releases](https://github.com/mp-pinheiro/substrate/releases) and verify it against `SHA256SUMS`.

   ```sh
   go install github.com/mp-pinheiro/substrate/cmd/substrate@latest
   substrate version
   ```

3. For a module install, let the first invocation unpack its embedded kit. It adds a `substrate-engine` symlink beside the binary when it does not find an engine on `PATH`. A kit clone is not required. If the cache is on a mount that disallows execution, point `SUBSTRATE_KIT_CACHE` to a directory where execution is allowed.

4. Turn on tab completion for commands, flags, profiles, metrics, workspaces and paths. The scripts ask the installed command for candidates, so they stay correct after an upgrade.
   - For bash, add `source <(substrate completion bash)` to `~/.bashrc`.
   - For zsh, add `source <(substrate completion zsh)` to `~/.zshrc` after `compinit`, or save the output as `_substrate` in a directory on your `fpath`.
   - For fish, run `substrate completion fish > ~/.config/fish/completions/substrate.fish`.

Nightly tags and archives can be pruned under `RELEASE_KEEP_DAYS` in `core/release-publish.sh`. Save a checksum-verified local archive if you need a particular nightly for rollback.

## Set up a repository

1. Start at the root of a Git or jj repository with its existing source committed. Choose a profile that matches its source and install the tools it declares. The example uses `go` and includes the base profile for JSON and YAML. The [profile guide](guides/adding-a-profile.md) describes how to add a missing profile. The bundled `docs` profile requires a 1.x kit.
2. Review the debt you want to grandfather before the first baseline. Use the [scratch clone procedure](#try-bootstrap-in-a-scratch-clone) if you need a trial first. Fix missing tools before accepting debt.
3. Install the scaffold and record the reviewed baseline. This sets up `substrate.json`, `.substrate/`, VCS guards and managed CI files. The repository changes are gated in a scratch candidate and committed locally. `--repo-only` skips the user-level agent integration.

   ```sh
   substrate bootstrap --profile go --repo-only --checkpoint --accept-baseline
   substrate doctor
   substrate selftest
   ```

4. Leave out `--accept-baseline` for routine syncs once the baseline exists. `substrate selftest` exercises the negative fixtures in scratch space. No maintenance command pushes.
5. If another CI system already runs the repository, set `ci.provider` to `external` in `substrate.json` before synchronizing it. That pipeline must still run `substrate-engine gate` or `just gate`. Bootstrap removes only workflows it marked as managed in external mode.

`substrate doctor` also reports optional language servers declared by the active profiles. Bootstrap seeds `.omp/lsp.json` when it does not exist and leaves later edits intact. A missing server disables editor diagnostics without failing the gate.

### Try bootstrap in a scratch clone

1. Make an independent clone of committed source. A linked worktree or jj workspace shares repository state with the original. The following example starts in a Git or colocated jj checkout and sets a clone-local hooks path:

   ```sh
   trial=$(mktemp -d)
   git clone --no-local --config core.hooksPath=.git/hooks . "$trial/repo"
   cd "$trial/repo"
   ```

2. Run `git rev-parse --path-format=absolute --git-path hooks` in the clone. Confirm the resolved path is inside that clone. Stop if it points elsewhere: `--repo-only` still installs Git hooks, and a shared `core.hooksPath` can change the hooks other repositories use.
3. Run `substrate bootstrap --profile go --repo-only`, then `substrate doctor` and `substrate gate`. Use a separate `HOME` and separate XDG directories if you need to test the user-level installation too.

## Everyday commands

| Command | What it does |
| --- | --- |
| `substrate gate` or `just gate` | Checks the current work against the repository's profiles and baseline. |
| `substrate doctor` | Diagnoses missing tools and stale or invalid configuration. |
| `substrate checkpoint --message 'fix: handle empty input' --path path/to/file` | Gates and commits the selected work locally. |
| `substrate bootstrap --checkpoint` | Synchronizes the repository scaffold and commits the managed changes. |
| `substrate upgrade` | Installs the latest release of the command and moves the current repository to its kit in one gated local commit. |
| `substrate upgrade --check` | Changes nothing and exits `1` when the command or the repository's kit is behind the latest release. |
| `substrate update` | Previews the installed kit's differences from the vendored kit. |
| `substrate update --apply --checkpoint` | Re-vendors the engine and checks and commits that update. |
| `substrate report` | Lists maintenance candidates without changing the gate verdict. |

## Troubleshooting

- Read the [gate guide](guides/working-with-the-gate.md) for a failed check or a corrupt baseline. The gate fails if a detector is missing or broken.
- Read `.substrate/vendor.json` if the engine version is wrong. The gate uses a compatible engine on `PATH` or fetches the published version from GitHub and verifies it before use. Set `SUBSTRATE_ENGINE_CACHE` to relocate downloaded engines or `SUBSTRATE_RELEASE_BASE_URL` for an alternate release origin. A published kit cannot run its gate without an acceptable engine; a trunk or worktree kit needs the exact matching build. `substrate update` runs with the invoking kit so it can replace an old pin.
- Rerun the same maintenance command after an interrupted apply or checkpoint. Review the [maintenance instructions](guides/daily-workflow.md#maintain-the-repository) before moving refs or replacing managed files by hand.

## Documentation

- [Contributor guides](guides/README.md) cover daily work, check failures and profiles.
- [Configuration and check contracts](docs/contracts.md) specify the schema and engine rules.
- [Filesystem staging](docs/filesystem-staging-evaluation.md) describes what Substrate does about writes outside a checkpoint.
- The [installed jj workflow](docs/jj-workflow.md) is the copy distributed with the kit. The [daily workflow](guides/daily-workflow.md) covers manual publication and workspace recovery.
- [Upgrade and rollback](docs/upgrading-to-1.0.md) covers the transition to a 1.x kit.
- [Contributing](CONTRIBUTING.md) covers local kit development and release procedures. [Security](SECURITY.md) covers private reports, and the [code of conduct](CODE_OF_CONDUCT.md) covers participation.

Substrate is licensed under the [GNU General Public License version 3 only](LICENSE).
