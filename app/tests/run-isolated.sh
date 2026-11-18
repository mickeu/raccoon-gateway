#!/bin/sh
set -eu
TESTS=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT=$(CDPATH= cd -- "$TESTS/../.." && pwd)
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT HUP INT TERM
${CC:-cc} -std=c11 -Wall -Wextra -Werror -pedantic "$TESTS/native_policy_test.c" -o "$TMP/policy"
"$TMP/policy"
for name in log_writer run_notice; do
    ${CC:-cc} -std=c11 -Wall -Wextra -Werror -pedantic "$TESTS/${name}_test.c" -o "$TMP/$name"
    "$TMP/$name"
done
# Compile the actual ioslib.go unchanged, with network-free dependency stubs.
cp "$ROOT/go/ioslib.go" "$TMP/ioslib.go"
cp "$TESTS/bridge_test.go.txt" "$TMP/bridge_test.go"
cp "$TESTS/bridge_stub.go.txt" "$TMP/stub.go"
cd "$TMP"
GOTOOLCHAIN=local GO111MODULE=off CGO_ENABLED=1 "${GO_BIN:-go}" test -count=1 -v .
