---
name: deslop
description: Remove low-value comments and prose added on the current branch.
allowed-tools: Bash(jj:*), Bash(git:*), Bash(substrate:*), Read, Grep, Glob, Edit
---

Find the repository's default branch and its merge base with the current branch. Read the working copy diff against that base. Collect the paths of added and modified files that still exist.

Run `substrate comments -- <paths>` on those files. Use the output to locate findings, then check which comments and sentences the branch added or edited. Leave existing debt outside the diff alone.

Delete comments that narrate the work, restate the code, describe the edit or address the reader. Delete or rewrite sentences that do the same. Keep reasons, invariants, units and external constraints that the code cannot show. Leave machine directives unchanged.

Make edits through the normal hooks. Keep the policy, baseline and suppression markers unchanged. The gate decides whether the result passes.
