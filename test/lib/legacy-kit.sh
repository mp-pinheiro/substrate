LEGACY_KIT_VERSION=0.4.7

legacy_kit_copy() {
    local source=$1 target=$2
    mkdir -p "$target/bin" "$target/build" || return
    cp "$source/bin/substrate" "$target/bin/" || return
    cp -R "$source"/{core,profiles,agents,skills} "$target/" || return
    printf '%s\n' "$LEGACY_KIT_VERSION" > "$target/VERSION" || return
    (cd "$source" && go build -trimpath -buildvcs=false -ldflags "-X main.version=$LEGACY_KIT_VERSION" \
        -o "$target/build/substrate-engine" ./cmd/substrate-engine) || return
    "$target/build/substrate-engine" pin emit > "$target/engine.json"
}
