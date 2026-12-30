package completion

var scripts = map[string]string{
	"bash": `_substrate() {
    local line=${COMP_LINE:0:COMP_POINT} items item
    local word=${line##*[[:space:]]}
    local lead=${word%"$2"}
    COMPREPLY=()
    if ! items=$(command substrate __complete "${COMP_WORDS[@]:1:COMP_CWORD-1}" "$word" 2>/dev/null); then
        compopt -o default
        return
    fi
    while IFS=$'\t' read -r item _; do
        [[ -n $item && $item == "$word"* ]] || continue
        item=${item#"$lead"}
        [[ $item != *[][\ \(\)\&\;\$\'\"]* ]] || printf -v item %q "$item"
        COMPREPLY+=("$item")
    done <<< "$items"
    [[ ${COMPREPLY[*]} == *= ]] && compopt -o nospace
    return 0
}
complete -F _substrate substrate
`,

	"zsh": `#compdef substrate

_substrate() {
    local items item value
    local -a complete partial
    if ! items=$(command substrate __complete "${(@Q)words[2,CURRENT-1]}" "$PREFIX" 2>/dev/null); then
        _files
        return
    fi
    for item in ${(f)items}; do
        value=${item%%$'\t'*}
        item="${value//:/\\:}:${item#*$'\t'}"
        if [[ $value == *= ]]; then
            partial+=("$item")
        else
            complete+=("$item")
        fi
    done
    _describe substrate complete -- partial -S ''
}

if [[ $funcstack[1] == _substrate ]]; then
    _substrate "$@"
else
    compdef _substrate substrate
fi
`,

	"fish": `function __substrate_complete
    set -l words (commandline -xpc 2>/dev/null; or commandline -opc)
    set -l current (commandline -ct)
    command substrate __complete $words[2..] "$current" 2>/dev/null
    or __fish_complete_path "$current"
end
complete -c substrate -f -a '(__substrate_complete)'
`,
}
