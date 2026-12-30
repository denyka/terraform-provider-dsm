#!/usr/bin/env bash
# hq:begin _std_go/hook_tools_go.sh
go_hook_tools() (
    # The go hooks run the go on PATH (golangci-lint through go tool, go mod
    # tidy): the release download for Linux x86-64, checked against the sha256
    # recorded beside its version, unpacked into /usr/local/go and linked into
    # /usr/local/bin; go.mod's toolchain line still selects a newer one.
    # One && chain: the call below is tested, so bash ignores errexit in here.
    set -uo pipefail
    v=1.27.5
    d="$(mktemp -d)" && cd "${d}" &&
        curl -fsSL --proto '=https' --retry 3 --retry-all-errors -o go.tar.gz "https://go.dev/dl/go${v}.linux-amd64.tar.gz" &&
        printf '%s  %s\n' 174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91 go.tar.gz | sha256sum --check --strict &&
        { if [ -w /usr/local ]; then s=; else s=sudo; fi; } &&
        ${s} rm -rf /usr/local/go &&
        ${s} tar -C /usr/local -xzf go.tar.gz &&
        ${s} ln -sf /usr/local/go/bin/go /usr/local/go/bin/gofmt /usr/local/bin/
); go_hook_tools || exit 1
# hq:end
