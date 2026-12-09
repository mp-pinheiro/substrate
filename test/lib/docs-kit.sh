docs_kit_sources() {
    local source=$1 target=$2
    mkdir -p "$target/bin" || return
    cp "$source/bin/substrate" "$target/bin/" || return
    cp -R "$source"/{core,profiles,agents,skills} "$target/" || return
    printf '1.0.0\n' > "$target/VERSION"
}

docs_kit_copy() {
    local source=$1 target=$2 candidate=${3:-}
    docs_kit_sources "$source" "$target" || return
    mkdir -p "$target/build" || return
    if [ -n "$candidate" ]; then
        ln -s "$candidate" "$target/build/substrate-engine" || return
    else
        (cd "$source" && go build -trimpath -buildvcs=false -ldflags '-X main.version=1.0.0' \
            -o "$target/build/substrate-engine" ./cmd/substrate-engine) || return
    fi
    (cd "$target" && bin/substrate engine pin --bin "$target/build/substrate-engine")
}
