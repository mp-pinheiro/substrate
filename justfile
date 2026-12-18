export SUBSTRATE_VENDOR_FROM_WORKTREE := "1"

gate *ARGS: engine
    test -x "{{justfile_directory()}}/build/dev/substrate-engine"
    PATH="{{justfile_directory()}}/build/dev:$PATH" SUBSTRATE_ENGINE_BIN="{{justfile_directory()}}/build/dev/substrate-engine" substrate-engine gate {{ARGS}}

battery *ARGS:
    bash test/run.sh {{ARGS}}

engine:
    go build -trimpath -buildvcs=false -ldflags "-X main.version=$(cat VERSION)" -o build/dev/substrate-engine ./cmd/substrate-engine

bump level adopt='':
    core/release-bump.sh "{{ level }}" "{{ adopt }}"

rehearse:
    bash test/release-rehearsal-test.sh

cli:
    go build -trimpath -buildvcs=false -ldflags "-X main.version=$(cat VERSION)" -o build/dev/substrate ./cmd/substrate

test-engine:
    go build -trimpath -buildvcs=false -ldflags "-X main.version=$(cat VERSION)" ./... && go vet ./... && go test ./internal/...
    bash test/ab-hooks-test.sh
    bash test/golden-ledger-test.sh
    bash test/engine-rollback-test.sh


generate-registry:
    go run ./cmd/generate-registry > internal/gate/registry_gen.go