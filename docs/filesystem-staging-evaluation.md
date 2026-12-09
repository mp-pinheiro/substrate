# Filesystem staging evaluation (#41)

Keep the #30 guard and post-tool scan. A private Linux OverlayFS view can complement them by holding repository writes for review before the working tree changes. This experiment demonstrates staging and discard in Claude Code and omp. It does not implement approval, promotion, or a production launch mode.

## Launch and interception

| Harness | Existing Substrate hooks | Point tested |
| --- | --- | --- |
| Claude Code 2.1.337 | [`core/claude-hooks.json`](../core/claude-hooks.json) registers `protect-command` for `PreToolUse(Bash)` and `changed-files-scan` for `PostToolUse`. The [user hook launcher](../core/substrate-launch.sh) resolves the project and invokes the engine if the same hook is not registered at the project level. Neither registration launches the Bash tool itself. | The actual CLI and its Bash child inherited the same mounted `/repo`. Scratch `PreToolUse` and `PostToolUse` hooks recorded the call on both views. Claude's [hook API](https://code.claude.com/docs/en/hooks#pretooluse) also exposes `updatedInput`; rewriting tool input and composing with Claude's built-in sandbox were not tested. |
| omp 19.4.6, Bun 1.4.5 | [`core/omp/substrate-quality.ts`](../core/omp/substrate-quality.ts) calls `protect-command` for `tool_call` on `bash` and calls `changed-files-scan` from `tool_result`. The extension does not spawn the model-facing Bash process. [omp's Bash runtime](https://github.com/can1357/oh-my-pi/blob/main/docs/bash-tool-runtime.md) describes the separate model tool and user/RPC execution paths. | The actual CLI ran its built-in model-facing `bash` tool inside the mounted view. A scratch extension recorded `tool_call` and `tool_result` on both views. The user/RPC Bash path, PTY, deferred jobs, services, and separate interpreter tools were not tested. |

The test used observation hooks, not the governance engine. In particular, the #30 scan's behavior on the overlay and a per-tool launch wrapper have not been verified. Launching the whole CLI in the view also puts its child hooks in that view; any authoritative review or apply step should run outside it.

## Reproduction and measurements

Run from this checkout with the two CLIs installed:

```sh
python3 test/filesystem-staging-eval.py 54000137e75e 5
```

The [rig](../test/filesystem-staging-eval.py) prints all pairs. It archived Substrate `54000137e75ebd1f82c5482c7faf6dc0b5d46331` (1,486 tracked source paths), added two harmless fixtures to the scratch tree, and indexed it locally without committing. The direct control used a fresh writable copy with a refreshed Git index. Each staged trial used the scratch tree as the lower layer, with a new upper and work directory. Both CLIs saw `/repo` at the same absolute path and had separate scratch HOMEs. A loopback-only fixture served a fixed Bash tool call and then a text response. It did not use production credentials or contact a remote service.

The rig mounts the staged view with `mount -in -t overlay overlay -o userxattr,lowerdir=...,upperdir=...,workdir=...` in a private mount namespace. Bubblewrap binds the resulting view (or the direct copy) to `/repo` and drops capabilities before starting the CLI. The in-namespace commands, with `/fixture` and the installed binaries bound by the rig, were:

```sh
/harness/claude --print --model claude-sonnet-4-6 --strict-mcp-config \
  --tools Bash --allowedTools 'Bash(/bin/bash /fixture/workload.sh)' \
  --setting-sources '' --settings /fixture/claude.json 'Run the fixed shell workload once.'
/harness/bun /harness/node_modules/@oh-my-pi/pi-coding-agent/dist/cli.js \
  --print --no-session --no-extensions --extension=/fixture/observe.ts \
  --offline --tools=bash --model=staging/claude-sonnet-4-6 'Run the fixed shell workload once.'
```

For both harnesses, `/bin/bash /fixture/workload.sh` appended a line to scratch `AGENTS.md`. Its Python child atomically replaced `README.md` with a marked copy and deleted the scratch `.env.staging-eval` fixture. `AGENTS.md` is a built-in ask path and `.env*` matches this repository's protected-path list. The script ran `git grep -l -i substrate -- '*.md'` and `git diff --name-status` (with the same Git stat settings on both views). In every staged run the two edits appeared in the upper layer, and the deleted file was absent from `/repo` but present in the lower tree. The upper held a `0:0` character-device whiteout for the deletion. Both harnesses' events fired, both direct controls changed their own copies, and unmounting and discarding the upper left the lower's files intact. The rig checked the three file states on each run and the tracked lower diff after each harness.

Median [min to max] in milliseconds, five measured pairs per harness after one warmup pair, with the order alternating. CLI time includes Bubblewrap, tool execution, both hook events, and loopback API requests. Workload time covers the commands inside the Bash script. Mount time is separate. Direct-copy preparation, unmount, and review are excluded.

| Harness | View | Mount | CLI | Workload |
| --- | --- | ---: | ---: | ---: |
| Claude Code | Direct | n/a | 651.40 [431.39 to 804.23] | 23.70 [19.87 to 65.23] |
| Claude Code | Staged | 2.12 [2.09 to 4.35] | 783.60 [564.78 to 1119.48] | 104.06 [36.73 to 315.79] |
| omp | Direct | n/a | 1911.35 [1761.53 to 2010.61] | 20.93 [19.74 to 24.27] |
| omp | Staged | 1.92 [1.78 to 2.14] | 1865.10 [1803.10 to 1903.94] | 28.43 [26.96 to 30.84] |

The staged workload median was 80.36 ms higher in Claude and 7.50 ms higher in omp. Claude had a wide staged spread. Omp's total CLI ranges overlap, so the lower staged CLI median is not evidence of a speedup. These are small, warm measurements on one host with one workload. They do not predict build, cache, or review costs. Issue #30 reports guard verdicts on recorded commands; those verdict times measure command analysis alone and should not be compared directly with the CLI column.

## Availability and failure modes

- The trial ran on x86-64 Linux 6.18.58.1 (WSL2), with `/tmp` on ext4 (`stat -f` reported `ext2/ext3`), kernel OverlayFS, Python 3.12, and Bubblewrap 0.9.0. That Bubblewrap lacks the newer overlay options. The rig uses util-linux `unshare --map-root-user --mount --net --propagation private`, enables only loopback, and mounts before dropping capabilities. Mapping UID 0 inside the user namespace grants no privileges in the host namespace. No `sudo`, host mount changes, persistent config, or engine installation was used. On this host `--map-current-user` left the child without effective capabilities; `ip link set dev lo up` returned `Operation not permitted`, and `mount -i` refused the mount. The rig needs an enabled unprivileged user namespace, an OverlayFS-compatible filesystem with upper and work on the same filesystem, and the installed Bun/npm omp layout. FUSE, other Linux filesystems, and non-Linux hosts were not tested.
- The whiteout is not a regular file to read or copy onto the base. The first attempt to read it returned `ENXIO`. A separate private mount probe found that Python `os.rename(old, new)` succeeded on a direct scratch directory but returned `EXDEV` on a lower-only directory in the merged view. These are [documented OverlayFS semantics](https://www.kernel.org/doc/html/latest/filesystems/overlayfs.html). A review tool must compare the merged view to the baseline and handle deletions, renames, and metadata explicitly.
- The overlay holds every write under its mount, not just governed paths. A session-wide view gives later calls access to pending edits. It does not tie a particular edit to one tool or make concurrent edits safe to apply. An approver would need a reliable diff, explicit path selection, drift checks against the original base, and a way to stop writers before approval or discard. Review state and interrupted sessions need cleanup. The rig discards every trial; no changes are applied to any base.
- The overlay only stages filesystem writes that cross it. Network requests, external processes, writable mounts, sockets and VCS state outside the mounted tree need their own controls. The rig deliberately used a standalone scratch Git index; linked worktrees, jj metadata, dependency caches, and absolute paths into external workspaces need separate tests. The private namespace and read-only runtime binds limited this experiment; staging by itself does not impose those restrictions.

Keep #30 for early policy feedback and for detecting governed changes in the view being scanned. A shell parser cannot reliably recover every runtime write target, and a post-tool scan cannot undo writes or their other effects. Before adopting staging, prove that every in-scope writer shares the intended view, the guard and scan resolve the pinned kit correctly in it, and review and promotion work from outside it. An unavailable staging layer should fail an opted-in launch rather than silently write to the base. Nothing in this evaluation changes behavior for existing kits.
