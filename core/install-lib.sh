#!/usr/bin/env bash
# Installer library sourced by bin/substrate: everything cmd_init arms in a
# repo (templates, CI, hooks, harnesses, VCS gates, skills, recipes, jj).

# Requires: KIT_ROOT, info/success/warn/die, profile_dir from the caller.


file_mode() {
    stat -c '%a' "$1" 2>/dev/null || stat -f '%Lp' "$1" 2>/dev/null
}

replace_preserving_mode() {
    local path="$1" content="$2" template="$3" mode="" tmp
    if [ -L "$path" ]; then
        warn "$path is a symlink — left untouched; merge manually from $template"
        return 1
    fi
    mode=$(file_mode "$path") || mode=""
    if ! tmp=$(mktemp "$path.XXXXXX" 2>/dev/null); then
        warn "cannot stage next to $path — merge the hooks manually from $template"
        return 1
    fi
    if ! printf '%s\n' "$content" > "$tmp"; then
        rm -f "$tmp"
        warn "staging write failed for $path"
        return 1
    fi
    [ -n "$mode" ] && chmod "$mode" "$tmp" 2>/dev/null
    if mv -f "$tmp" "$path" 2>/dev/null; then
        return 0
    fi
    rm -f "$tmp"
    warn "$path is not replaceable — merge the hooks manually from $template"
    return 1
}

copy_atomic_preserving_mode() {
    local path="$1" source="$2" mode="" tmp
    if [ -L "$path" ]; then
        warn "$path is a symlink — left untouched"
        return 1
    fi
    mode=$(file_mode "$path") || mode=""
    if ! tmp=$(mktemp "$path.XXXXXX" 2>/dev/null); then
        warn "cannot stage next to $path"
        return 1
    fi
    if ! cp "$source" "$tmp"; then
        rm -f "$tmp"
        warn "staging copy failed for $path"
        return 1
    fi
    [ -n "$mode" ] && chmod "$mode" "$tmp" 2>/dev/null
    if mv -f "$tmp" "$path" 2>/dev/null; then
        return 0
    fi
    rm -f "$tmp"
    warn "$path is not replaceable"
    return 1
}

# shellcheck source=./install-assets.sh
source "$KIT_ROOT/core/install-assets.sh"
# shellcheck source=./vendor-source.sh
source "$KIT_ROOT/core/vendor-source.sh"
# shellcheck source=./user-harness.sh
source "$KIT_ROOT/core/user-harness.sh"
merge_hook_groups() {
    local settings="$1" template="$2" project=false extra
    if [ "$#" -eq 3 ]; then
        project=true
        extra="$3"
    else
        extra=$(cat "$template") || return 1
    fi
    jq --argjson extra "$extra" --argjson project "$project" '
        def workspace_command:
            (.command == "substrate-engine workspace hook-create" or .command == "substrate-engine workspace hook-remove");
        def current_managed_commands:
            [$extra.hooks | to_entries[]? | .value[]? | .hooks[]? | .command? | select(type == "string")];
        def managed_command:
            (.command // "") as $command
            | ((current_managed_commands | index($command)) != null)
                or ($command | test("^bash \"\\$\\{CLAUDE_PROJECT_DIR:-\\.\\}/\\.substrate/hooks/[A-Za-z0-9._-]+\\.sh\"([ ][A-Za-z0-9._-]+)*$"))
                or ($command | test("^substrate-engine hook [A-Za-z0-9._-]+([ ][A-Za-z0-9._-]+)*$"))
                or ($command | test("^bash \"\\$HOME/\\.claude/hooks/substrate-launch\\.sh\" [A-Za-z0-9._-]+([ ][A-Za-z0-9._-]+)*$"))
                or ($project and workspace_command);
        def strip_managed($groups):
            [$groups[]?
                | .hooks = [(.hooks // [])[] | select(managed_command | not)]
                | select((.hooks | length) > 0)];
        .hooks.PreToolUse = (strip_managed((.hooks.PreToolUse // [])) + ($extra.hooks.PreToolUse // []))
        | .hooks.PostToolUse = (strip_managed((.hooks.PostToolUse // [])) + ($extra.hooks.PostToolUse // []))
        | .hooks.PostToolUseFailure = (strip_managed((.hooks.PostToolUseFailure // [])) + ($extra.hooks.PostToolUseFailure // []))
        | .hooks.SessionStart = (strip_managed((.hooks.SessionStart // [])) + ($extra.hooks.SessionStart // []))
        | .hooks.Stop = (strip_managed((.hooks.Stop // [])) + ($extra.hooks.Stop // []))
        | .hooks.SessionEnd = (strip_managed((.hooks.SessionEnd // [])) + ($extra.hooks.SessionEnd // []))
        | if $project then reduce ("WorktreeCreate", "WorktreeRemove") as $event (.;
            if $extra.hooks[$event] != null or any(.hooks[$event][]?.hooks[]?; workspace_command) then
                .hooks[$event] = (strip_managed((.hooks[$event] // [])) + ($extra.hooks[$event] // []))
                | if (.hooks[$event] | length) == 0 then del(.hooks[$event]) else . end
            else . end)
          else . end
    ' "$settings"
}


kit_is_v1() {
    [[ -f .substrate/VERSION && $(<.substrate/VERSION) =~ ^0*[1-9][0-9]*(\.|$) ]]
}

installer_default_branch() {
    if [ -n "${SUBSTRATE_RENDER_DEFAULT_BRANCH:-}" ]; then
        printf '%s\n' "$SUBSTRATE_RENDER_DEFAULT_BRANCH"
    else
        "${SUBSTRATE_ENGINE_BIN:-substrate-engine}" workspace default-branch
    fi
}

sync_managed_workflow() {
    local source="$1" dest="$2" force="$3" label="$4" stock="${5:-}" staged
    repo_path_safe "$dest" "$label" || return 1
    if [ -e "$dest" ] && [ ! -f "$dest" ]; then
        warn "$dest is not a regular workflow file — left untouched"
        return 1
    fi
    staged=$(mktemp "$dest.substrate.XXXXXX") || { warn "$label staging failed"; return 1; }
    if ! { printf '# substrate-managed\n'; cat "$source"; } > "$staged"; then
        rm -f "$staged"
        warn "$label staging failed"
        return 1
    fi
    chmod 644 "$staged"

    if [ -f "$dest" ] && grep -qx '# substrate-repo-owned' "$dest"; then
        rm -f "$staged"
        info "$label repo-owned: $dest"
        return 0
    fi
    if [ -f "$dest" ] && ! grep -qx '# substrate-managed' "$dest"; then
        if cmp -s "$dest" "$source" || { [ -n "$stock" ] && cmp -s "$dest" "$stock"; }; then
            info "adopting legacy substrate workflow: $dest"
        elif [ "$force" -ne 1 ]; then
            rm -f "$staged"
            warn "$dest is not substrate-managed — left untouched (rerun bootstrap --force to adopt it)"
            return 1
        else
            info "adopting workflow with --force: $dest"
        fi
    fi
    if [ -f "$dest" ] && cmp -s "$staged" "$dest"; then
        rm -f "$staged"
        info "$label current: $dest"
        return 0
    fi
    if mv -f "$staged" "$dest"; then
        success "$label synchronized: $dest"
        return 0
    fi
    rm -f "$staged"
    warn "$label synchronization failed: $dest"
    return 1
}

render_gate_workflow() {
    local branches="$1"; shift
    local line trimmed l
    while IFS= read -r line; do
        trimmed="${line#"${line%%[![:space:]]*}"}"
        if [ "$trimmed" = "# substrate:profile-toolchain" ]; then
            for l in "$@"; do
                printf '          %s\n' "$l"
            done
        elif [ -n "$branches" ] && [ "$line" = '    branches: [main]' ]; then
            printf '    branches: [%s]\n' "$branches"
        else
            printf '%s\n' "$line"
        fi
    done < "$KIT_ROOT/core/ci/github-gate.yml"
}

install_ci() {
    local force="$1"; shift
    local provider
    provider=$(jq -r '.ci.provider // "github"' substrate.json 2>/dev/null) \
        || die "could not read ci.provider from substrate.json"
    case "$provider" in
        external)
            if [ -e .github/workflows ] && [ ! -d .github/workflows ]; then
                warn ".github/workflows exists but is not a directory — external CI left untouched"
                return 1
            fi
            if [ -d .github/workflows ] && [ ! -L .github/workflows ]; then
                local workflow first
                for workflow in .github/workflows/*; do
                    [ -f "$workflow" ] || continue
                    [ -L "$workflow" ] && continue
                    first=""
                    IFS= read -r first < "$workflow" || true
                    if [ "$first" = "# substrate-managed" ]; then
                        rm -f "$workflow" \
                            || { warn "could not remove managed workflow: $workflow"; return 1; }
                        info "removed managed GitHub workflow: $workflow"
                    fi
                done
            fi
            info "repository CI owns gate execution; invoke substrate-engine gate or just gate"
            return 0
            ;;
        github)
            ;;
        *)
            die "unsupported ci.provider '$provider' — use 'github' for managed workflows or 'external' for repository-owned CI"
            ;;
    esac

    local profiles=("$@") p d lines=() l
    for p in "${profiles[@]}"; do
        d=$(profile_dir "$p") || continue
        while IFS= read -r l; do
            [ -n "$l" ] && lines+=("$l")
        done < <(jq -r '(.ci // [])[]' "$d/profile.json")
    done
    local branch="" branches=""
    if kit_is_v1; then
        branch=$(installer_default_branch) || { warn "could not resolve the default branch for CI"; return 1; }
        if [ "$branch" != main ]; then
            branches=$(jq -cn --arg branch "$branch" '$branch | gsub("(?<meta>[\\\\*+?!\\[])"; "\\\(.meta)")') \
                || { warn "could not encode the default branch for CI"; return 1; }
        fi
    fi
    repo_path_safe .github/workflows "GitHub workflow directory" || return 1
    mkdir -p .github/workflows
    local out=.github/workflows/substrate-gate.yml rendered stock="" rc=0
    rendered=$(mktemp) || { warn "gate workflow staging failed"; return 1; }
    if ! render_gate_workflow "$branches" ${lines[@]+"${lines[@]}"} > "$rendered"; then
        rm -f "$rendered"
        warn "gate workflow rendering failed"
        return 1
    fi
    if [ -n "$branches" ]; then
        stock=$(mktemp) || { rm -f "$rendered"; warn "gate workflow staging failed"; return 1; }
        if ! render_gate_workflow "" ${lines[@]+"${lines[@]}"} > "$stock"; then
            rm -f "$rendered" "$stock"
            warn "gate workflow rendering failed"
            return 1
        fi
    fi
    sync_managed_workflow "$rendered" "$out" "$force" "CI workflow" "$stock" || rc=1
    rm -f "$rendered" ${stock:+"$stock"}
    sync_managed_workflow "$KIT_ROOT/core/ci/github-report.yml" \
        .github/workflows/substrate-report.yml "$force" "report schedule" || rc=1
    return "$rc"
}


project_hook_template() {
    local version="" template="$KIT_ROOT/core/claude-hooks.json"
    if [ -f .substrate/VERSION ]; then
        IFS= read -r version < .substrate/VERSION || true
    fi
    if [[ $version =~ ^0*[1-9][0-9]*(\.|$) ]]; then
        cat "$template"
    else
        jq 'del(.hooks.WorktreeCreate, .hooks.WorktreeRemove)
            | .hooks.PostToolUse |= map(select(.matcher != "Read"))' "$template"
    fi
}

install_hooks_config() {
    local template="$KIT_ROOT/core/claude-hooks.json" settings=.claude/settings.json merged rendered
    repo_path_safe .claude "Claude configuration directory" || return 1
    repo_path_safe "$settings" "Claude settings" || return 1
    mkdir -p .claude
    if [ -e "$settings" ] && [ ! -f "$settings" ]; then
        warn "$settings is not a regular file — left untouched"
        return 1
    fi
    rendered=$(project_hook_template) || return 1
    if [ -f "$settings" ] && jq -e . "$settings" >/dev/null 2>&1; then
        if ! merged=$(merge_hook_groups "$settings" "$template" "$rendered"); then
            warn "Claude settings merge failed — $settings left untouched"
            return 1
        fi
        replace_preserving_mode "$settings" "$merged" "$template" || return 1
    elif [ -f "$settings" ]; then
        warn "$settings exists but is not valid JSON — left untouched; merge the hooks manually from $template"
        return 1
    else
        printf '%s\n' "$rendered" > "$settings" || { warn "failed to write $settings"; return 1; }
    fi
    success "Claude hooks wired in $settings"
}


install_git_hook() {
    local path="$1" body="$2" name staged
    name=$(basename "$path")
    if [ -L "$path" ]; then
        warn "$name is a symlink — Substrate hook not installed"
        return 1
    fi
    if [ -e "$path" ] && { [ ! -f "$path" ] || ! grep -q '^# substrate-managed$' "$path"; }; then
        warn "$name exists and is not substrate-managed — left untouched; chain it to the Substrate hook"
        return 1
    fi
    staged=$(mktemp "$path.XXXXXX") || { warn "git $name hook staging failed"; return 1; }
    if printf '#!/usr/bin/env bash\n# substrate-managed\n%s\n' "$body" > "$staged" \
        && chmod +x "$staged" \
        && mv -f "$staged" "$path"; then
        success "git $name hook installed"
        return 0
    fi
    rm -f "$staged"
    warn "git $name hook install failed"
    return 1
}

install_baseline_merge_driver() {
    [[ -f .substrate/VERSION && $(<.substrate/VERSION) =~ ^0*[1-9][0-9]*(\.|$) ]] || return 0
    local common attributes rule='substrate-baseline.json merge=substrate-baseline'
    if ! common=$(git rev-parse --git-common-dir) || ! mkdir -p "$common/info"; then
        warn "Git common directory is unavailable for the baseline merge driver"
        return 1
    fi
    attributes="$common/info/attributes"
    if [ -L "$attributes" ] || { [ -e "$attributes" ] && [ ! -f "$attributes" ]; }; then
        warn "$attributes is not a regular file and was left untouched"
        return 1
    fi
    if ! git config --local --replace-all merge.substrate-baseline.driver 'substrate-engine baseline merge %O %A %B %P'; then
        warn "Git baseline merge driver configuration failed"
        return 1
    fi
    if [ -f "$attributes" ] && grep -Fxq -- "$rule" "$attributes"; then
        return 0
    fi
    if ! { if [ -s "$attributes" ]; then printf '\n'; fi; printf '%s\n' "$rule"; } >> "$attributes"; then
        warn "Git baseline merge attribute installation failed"
        return 1
    fi
}

install_vcs_hooks() {
    local rc=0 hooks_dir
    if git rev-parse --git-dir >/dev/null 2>&1; then
        if hooks_dir=$(git rev-parse --git-path hooks 2>/dev/null) \
            && mkdir -p "$hooks_dir"; then
            if [[ -f .substrate/VERSION && $(<.substrate/VERSION) =~ ^0*[1-9][0-9]*(\.|$) ]]; then
                install_git_hook "$hooks_dir/pre-commit" 'exec substrate-engine hook changed-files-scan --index' || rc=1
            else
                install_git_hook "$hooks_dir/pre-commit" 'exec substrate-engine hook changed-files-scan' || rc=1
            fi
            install_git_hook "$hooks_dir/pre-push" 'exec bash "$(git rev-parse --show-toplevel)/.substrate/push-gate.sh" "$@"' || rc=1
        else
            warn "effective Git hooks directory is unavailable"
            rc=1
        fi
        install_baseline_merge_driver || rc=1
    fi
    if [ -d .jj ]; then
        if command -v jj >/dev/null 2>&1; then
            # jj runs no hooks (jj#403): this alias + the harness mirrors are the
            # gates — bare `jj git push` stays open by construction
            if jj config set --repo aliases.push '["util", "exec", "--", "bash", "-c", "exec bash \"$(jj workspace root)/.substrate/gated-push.sh\" \"$@\"", "jj-push"]'; then
                success "jj push alias gated (jj push [args] runs the gate first)"
            else
                warn "jj push alias install failed"
                rc=1
            fi
        else
            warn ".jj present but jj not installed — push alias skipped"
            rc=1
        fi
    fi
    return "$rc"
}


install_templates() {
    local profiles=("$@") p d src dest
    for p in "${profiles[@]}"; do
        d=$(profile_dir "$p") || continue
        while IFS=$'\t' read -r src dest; do
            [ -n "$src" ] || continue
            repo_path_safe "$dest" "template $dest" || return 1
            if [ -e "$dest" ]; then
                info "template $dest exists — left untouched"
            else
                if mkdir -p "$(dirname "$dest")" && cp "$d/templates/$src" "$dest"; then
                    success "template installed: $dest"
                else
                    warn "template installation failed: $dest"
                    return 1
                fi
            fi
        done < <(jq -r '(.templates // [])[] | "\(.src)\t\(.dest)"' "$d/profile.json")
    done
}

install_recipe() {
    repo_path_safe justfile "gate recipe" || return 1
    repo_path_safe Makefile "gate target" || return 1
    if [ -f justfile ]; then
        if grep -qE 'substrate-engine gate|\.substrate/gate\.sh' justfile; then
            success "gate recipe wired (just gate)"
        elif grep -qE '^gate[ :]' justfile; then
            warn "justfile already owns a 'gate' recipe — point it at substrate-engine gate yourself (appending would redefine the recipe and break just entirely)"
            return 1
        else
            printf '\ngate *ARGS:\n    substrate-engine gate {{ARGS}}\n' >> justfile \
                || { warn "gate recipe write failed"; return 1; }
            success "gate recipe wired (just gate)"
        fi
    elif [ -f Makefile ]; then
        if grep -q 'substrate-engine gate' Makefile; then
            success "gate target wired (make gate)"
        elif grep -qE '^gate:' Makefile; then
            warn "Makefile already owns a 'gate' target — point it at substrate-engine gate yourself"
            return 1
        else
            printf '\ngate:\n\tsubstrate-engine gate\n' >> Makefile \
                || { warn "gate target write failed"; return 1; }
            success "gate target wired (make gate)"
        fi
    else
        printf 'gate *ARGS:\n    substrate-engine gate {{ARGS}}\n' > justfile \
            || { warn "gate recipe write failed"; return 1; }
        success "gate recipe wired (just gate)"
    fi
}

install_jj_workflow_doc() {
    if [ "${SUBSTRATE_RENDER_VCS:-}" != jj ] && [ ! -d .jj ]; then
        return 0
    fi
    repo_path_safe docs/jj-workflow.md "jj workflow documentation" || return 1
    if [ ! -f docs/jj-workflow.md ]; then
        if mkdir -p docs && cp "$KIT_ROOT/core/jj-workflow.md" docs/jj-workflow.md; then
            success "jj workflow doc installed: docs/jj-workflow.md"
        else
            warn "jj workflow documentation install failed"
            return 1
        fi
    fi
}

wire_v1_jj_trunk() {
    local trunk="$1" rows kind rev local_tip="" origin_tip="" tracked=false after
    rows=$(jj --ignore-working-copy bookmark list --all-remotes -T \
        'if(present, if(!remote, "local ", if(remote == "origin", "origin ")) ++ if(!conflict, normal_target.commit_id(), "conflicted") ++ if(tracked, " tracked") ++ "\n")' \
        -- "exact:$trunk" 2>/dev/null) || { warn "jj bookmark list failed"; return 1; }
    while read -r kind rev tracking; do
        case "$kind" in
            local) local_tip=$rev ;;
            origin) origin_tip=$rev; [ "$tracking" != tracked ] || tracked=true ;;
        esac
    done <<< "$rows"
    if [ "$local_tip" = conflicted ] || [ "$origin_tip" = conflicted ]; then
        warn "trunk bookmark $trunk is conflicted — resolve it before wiring"
        return 1
    fi
    local expected=${local_tip:-$origin_tip}
    if [ -n "$origin_tip" ] && ! "$tracked" && [ -n "$local_tip" ] && [ "$local_tip" != "$origin_tip" ]; then
        if [ -n "$(jj --ignore-working-copy log --no-graph -r "commit_id($origin_tip) & ::commit_id($local_tip)" -T commit_id 2>/dev/null)" ]; then
            :
        elif [ -n "$(jj --ignore-working-copy log --no-graph -r "commit_id($local_tip) & ::commit_id($origin_tip)" -T commit_id 2>/dev/null)" ]; then
            expected=$origin_tip
        else
            warn "jj default $trunk is not wired — reconcile the local bookmark with $trunk@origin before tracking"
            return 1
        fi
    fi
    if [ -z "$local_tip" ] && [ -z "$origin_tip" ]; then
        jj bookmark create -r @- -- "$trunk" 2>/dev/null \
            || { warn "trunk bookmark $trunk creation failed"; return 1; }
        success "trunk bookmark $trunk created at @-"
    fi
    if [ -n "$origin_tip" ] && ! "$tracked"; then
        jj bookmark track --remote=origin -- "exact:$trunk" 2>/dev/null \
            || { warn "jj bookmark tracking failed for $trunk@origin"; return 1; }
        after=$(jj --ignore-working-copy log --no-graph -r "bookmarks(exact:\"$trunk\")" -T 'commit_id ++ "\n"' 2>/dev/null) || after=""
        [ "$after" = "$expected" ] \
            || { warn "tracking $trunk@origin did not preserve the expected local bookmark"; return 1; }
    fi
}

wire_jj_runtime() {
    [ -d .jj ] || return 0
    command -v jj >/dev/null 2>&1 || { warn ".jj present but jj not installed — jj wiring skipped"; return 1; }
    local trunk=main bookmarks branches v1=false tracked_name
    bookmarks=$(jj bookmark list 2>/dev/null) || { warn "jj bookmark list failed"; return 1; }
    if kit_is_v1; then
        v1=true
        trunk=$(installer_default_branch) || { warn "could not resolve the jj default branch"; return 1; }
        if [[ $trunk =~ ^[A-Za-z0-9._/-]+$ ]]; then
            tracked_name=$trunk
        else
            tracked_name="exact:$trunk"
        fi
        branches=$(jq -cn --arg trunk "$tracked_name" '[$trunk]') \
            || { warn "could not encode the jj auto-advance branch"; return 1; }
    else
        if grep -q '^master:' <<< "$bookmarks" && ! grep -q '^main:' <<< "$bookmarks"; then
            trunk=master
        fi
        branches="[\"$trunk\"]"
    fi
    jj config get aliases.tug >/dev/null 2>&1 \
        || jj config set --user aliases.tug '["bookmark", "advance", "--to", "@-"]' \
        || { warn "jj tug alias configuration failed"; return 1; }

    # Auto-advance is opt-out: only a literal false disables it (jq's // treats false as missing)
    local auto_advance=true wired
    if [ -f substrate.json ] && jq -e '.jj.auto_advance_trunk == false' substrate.json >/dev/null 2>&1; then
        auto_advance=false
    fi

    if "$v1"; then
        wire_v1_jj_trunk "$trunk" || return 1
    fi
    if [ "$auto_advance" != "false" ]; then
        jj config set --repo experimental-advance-branches.enabled-branches "$branches" \
            || { warn "jj auto-advance configuration failed"; return 1; }
        wired="$trunk auto-advance; --repo config is machine-local, rerun init per clone"
    else
        # An explicit empty repo-level list overrides any user-level enabled-branches;
        # unset --repo would only drop the repo layer and jj would fall back to the user value.
        jj config set --repo experimental-advance-branches.enabled-branches '[]' \
            || { warn "jj auto-advance opt-out failed"; return 1; }
        wired="$trunk auto-advance disabled via substrate.json"
    fi
    if ! "$v1"; then
        if ! grep -q "^$trunk:" <<< "$bookmarks"; then
            jj bookmark create "$trunk" -r @- 2>/dev/null \
                || { warn "trunk bookmark $trunk creation failed"; return 1; }
            success "trunk bookmark $trunk created at @-"
        fi
        if grep -q "^$trunk@origin:" <<< "$(jj bookmark list --all-remotes 2>/dev/null)"; then
            jj bookmark track "$trunk" --remote=origin 2>/dev/null \
                || { warn "jj bookmark tracking failed for $trunk@origin"; return 1; }
        fi
    fi
    success "jj tug wired ($wired)"
}

wire_jj() {
    install_jj_workflow_doc || return 1
    wire_jj_runtime
}

install_lsp_config() {
    local profiles=("$@") p d dirs=()
    repo_path_safe .omp/lsp.json "omp LSP configuration" || return 1
    if [ -f .omp/lsp.json ]; then
        info ".omp/lsp.json exists — left untouched (repo edits win)"
        return 0
    fi
    for p in "${profiles[@]}"; do
        d=$(profile_dir "$p") || continue
        dirs+=("$d/profile.json")
    done
    [ ${#dirs[@]} -gt 0 ] || return 0
    # Propagate optional fileTypes overrides (e.g. shell dotfiles omp's extension
    # matcher misses); bin/hint stay substrate-doctor metadata, never omp config.
    local merged
    merged=$(cat "${dirs[@]}" | jq -rs '
        [ .[] | (.lsp // {})
            | with_entries(.value |= ({fileTypes}
                | with_entries(select(.value != null and ((.value | length) > 0))))) ]
        | add // {}
        | to_entries | sort_by(.key) | from_entries') \
        || { warn ".omp/lsp.json build failed"; return 1; }
    [ "$(jq 'length' <<< "$merged")" -gt 0 ] || return 0
    mkdir -p .omp
    if jq -n --argjson s "$merged" \
        '{servers: ($s | map_values(. + {disabled: false})), idleTimeoutMs: 300000}' \
        > .omp/lsp.json; then
        success "omp LSP config seeded: .omp/lsp.json ($(jq -r 'keys | join(", ")' <<< "$merged"))"
    else
        warn ".omp/lsp.json write failed"
        return 1
    fi
}
