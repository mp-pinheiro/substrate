# Plan: substrate completion — 100% on all four pillars
state: committed

Supersedes an earlier private prototype plan. This file is the tracked, gated artifact of record: `15-tracking.sh` enforces its shape at every gate; `substrate audit` executes every oracle below; CI runs both.

## Research (decisions carried, kernel-style: self-contained here, links for depth)

Failure mode #5 — pipeline attrition: research → plan → tasks → done-claims, each hop lossy. Fixes adopted from processes that demonstrably do not lose knowledge:

1. One stateful artifact per initiative (Rust tracking issues; K8s KEP kep.yaml; Oxide RFD states). Artifact count scales with decisions, not files — the anti-SDD-sprawl stance.
2. Progression machine-gated (kepval presubmit; PRR blocking since k8s 1.21; Rust `#[unstable(issue = "...")]` required and compiled; Ghostty auto-closes PRs lacking an issue).
3. Code→rationale link enforced in the artifact (kernel `Link:` to lore Message-ID; Cloudflare prompt-in-commit; aider mechanical blame stats). Commits self-contained first, links for depth.
4. Append-only lifecycle: supersede, never delete (rustc_feature unstable/accepted/removed registries; lore permanence; RFD abandoned state). "The rest" gets a state, never silence.
5. Docs converge to reality or die in CI (doctests, mdbook test, AST-anchored drift linters). Authored-spec-as-truth rots (Spec Kit #1191 net-new-only; "sea of markdown" critiques).

Mechanism: `## Acceptance` items are `- [ ] claim :: verify-command`. A checked box is a locked claim — audit fails on regression. Committed state requires everything green.

## Acceptance

### Tracking machinery
- [x] jj workflow hooks ship with a firing battery :: test/jj-hooks-test.sh
- [x] init wires jj tug and ships the workflow doc :: grep -q 'wire_jj' bin/substrate && grep -q 'enforce-jj' core/claude-hooks.json && test -f core/jj-workflow.md
- [x] maintenance report vendored, scheduled, queue live :: remote: test -x core/report.sh || exit 1; grep -q 'schedule:' core/ci/github-report.yml || exit 1; n=$(.substrate/forge.sh open-issue substrate-report) || exit 69; [ -n "$n" ]
- [x] init hooks merge is idempotent :: bash test/run.sh --only init-idempotent-test
- [x] bootstrap kickstarts and synchronizes managed scaffolds :: bash test/run.sh --only bootstrap-test
- [x] agents and skills synchronize without replacing repo-owned assets :: bash test/run.sh --only bootstrap-test
- [x] harness parity check fires on a stripped mirror :: bash test/run.sh --only parity-test
- [x] vendor drift check fires on mutation :: bash test/run.sh --only vendor-drift-test
- [x] tracking check rejects committed-with-open-work plans :: test/matrix-oracle.sh base '15-tracking.sh rejected bad-plan.md'
- [x] audit fails on regressed checked claims :: test/audit-test.sh
- [x] audit wired into CI :: grep -q 'audit' .github/workflows/substrate-gate.yml

### Contracts pillar (complaint #2 — SSOT, drift-gated)
- [x] contract drift check ships with negative oracle :: bash test/run.sh --only contract-drift-test
- [x] generated paths write-blocked in both harnesses :: go test ./internal/policy -run 'TestEnginePolicyParity(ProtectPaths|ProtectCommand)$' -count=1 && grep -q 'substrate-engine hook protect-paths' core/claude-hooks.json && grep -q '"hook", "protect-paths"' core/omp/substrate-quality.ts
- [x] contracts schema documented :: grep -q '"contracts"' docs/contracts.md

### Boundaries (L0 as code)
- [x] python boundaries via import-linter with oracle :: test/matrix-oracle.sh python '62-import-linter.sh rejected'
- [x] typescript boundaries via dependency-cruiser with oracle :: test/matrix-oracle.sh typescript '72-depcruise.sh rejected'
- [x] go boundary and banned-construct linters in template with oracle :: grep -q 'depguard' profiles/go/templates/golangci.yml && grep -q 'forbidigo' profiles/go/templates/golangci.yml && test/matrix-oracle.sh go '76-golangci.sh rejected'
- [x] airflow layering contract with oracle :: test/matrix-oracle.sh airflow '62-import-linter.sh rejected'

### Banned constructs (complaint #4 — corrective pointers)
- [x] python constructs pack with oracle :: test/matrix-oracle.sh python '64-constructs.sh rejected'
- [x] typescript constructs pack with oracle :: test/matrix-oracle.sh typescript '74-no-as-any.sh rejected'

### Profile depth (to P4 spec or explicit deferral below)
- [x] terraform validate check with oracle :: test/matrix-oracle.sh terraform '70-terraform-validate.sh rejected'
- [x] lua stylua check with oracle :: test/matrix-oracle.sh lua '77-stylua.sh rejected'
- [x] cpp clang-tidy check with oracle, compile-db-gated :: grep -q 'compile_commands.json' profiles/cpp/checks.d/72-clang-tidy.sh && test/matrix-oracle.sh cpp '72-clang-tidy.sh rejected'
- [x] python vulture dead-code check with oracle :: test/matrix-oracle.sh python '63-vulture.sh rejected'
- [x] dbt manifest discipline check with oracle :: test/matrix-oracle.sh dbt '66-dbt-manifest.sh rejected'
- [x] svelte enforcing via svelte-check with oracle :: test/matrix-oracle.sh svelte '73-svelte-check.sh rejected'

### P5 process layer
- [x] substrate report emits maintenance queue :: bin/substrate report 2>&1 | grep -qi 'maintenance'
- [x] skills packaged kit-local :: test -f skills/context-pack/SKILL.md && test -f skills/review/SKILL.md
- [x] init installs skills into consumer repos :: S=$PWD/bin/substrate; T=$(mktemp -d) && (cd "$T" && git init -q . && "$S" init --profile shell >/dev/null 2>&1; test -f .claude/skills/context-pack/SKILL.md); rc=$?; rm -rf "$T"; exit $rc
- [x] guides ported kit-generic :: test -f guides/README.md && test -f guides/daily-workflow.md

### Offline-first enforcement (bash hole, user tier, cadence, VCS layer)
- [x] tool-agnostic changed-files scan catches bash writes in git and jj :: bash test/run.sh --only changed-scan-test
- [x] user-level harness installs agents and skills, dispatches cross-repo, never touches profiles :: bash test/run.sh --only user-harness-test
- [x] git pre-commit/pre-push and gated jj push enforce offline :: bash test/run.sh --only vcs-hooks-test
- [x] maintenance cadence recurs locally and opts out cleanly :: test/report-freshness-test.sh
- [x] LSP config seeded absent-only with informational doctor hints :: test/lsp-config-test.sh
- [x] audit reports unverifiable instead of silently green offline :: test/audit-test.sh

### Bootstrap safety and convergence
- [x] bootstrap contains writes, canonicalizes internal asset roots, rejects escapes, and guards downgrades :: bash test/run.sh --only bootstrap-test
- [x] managed assets converge and retired marked assets are removed with rollback coverage :: bash test/run.sh --only bootstrap-test
- [x] Claude and omp user harnesses resolve cross-repo targets and reject settings symlinks :: bash test/run.sh --only user-harness-test
- [x] mixed hook groups preserve foreign commands and doctor validates registrations structurally :: bash test/run.sh --only bootstrap-test,user-harness-test
- [x] consumer CI provisions jj for Jj-backed acceptance oracles :: bash test/run.sh --only bootstrap-test
- [x] custom Git hook collisions make bootstrap incomplete :: bash test/run.sh --only vcs-hooks-test

### Proof on remote
- [x] kit repo has a remote :: git remote get-url origin >/dev/null 2>&1
- [x] Actions CI has a green run :: remote: s=$(.substrate/forge.sh ref-status main) || exit 69; [ "$s" = success ]

## Deferred (each with a reason — a state, not silence)

- eslint (typescript): flat-vs-legacy config ecosystem makes a deterministic zero-config invocation brittle; tsc + dependency-cruiser + constructs pack carry the load. Revisit when a config-independent invocation exists.
- knip (typescript): dead-export ratchet is repo-config-dependent; belongs in `substrate report`, not the gate.
- trivy/checkov (terraform): policy DBs update daily — verdicts drift over time, violating gate determinism. Revisit pinned-DB mode as a report section.
- sqlfluff dbt templater: requires dbt importable inside sqlfluff's env; per-repo venv coupling too heavy for a kit default. dbt parse + manifest checks carry the contract.
- react overlay: no consumer yet; built on adoption (kit rule: no speculative profiles).
