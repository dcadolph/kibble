package main

import "fmt"

// uvVersion is the uv release kibble installs when a document calls uv or
// uvx, and the one it bootstraps for a documented `uv tool install`. It is
// pinned and recorded with the run, so a result can be reproduced against the
// same uv. An unpinned uv moved under every run that used it.
const uvVersion = "0.14.0"

// uvChecksums are the SHA-256 sums the uv release publishes for its static
// Linux archives, keyed by the machine name the archive is built for.
var uvChecksums = map[string]string{
	"aarch64": "b2e6fd5c9810c7a510850c23d53b673c46c38cbdf88c20c20a4e2f2fcc6c699c",
	"x86_64":  "faea6f7a44be208b108a0356a889cad02491e558920276c8622cf8c9d2caca08",
}

// uvInstall is the shell that puts the pinned uv and uvx in /usr/local/bin.
// The archive is checked against the published sum before it is unpacked. It
// runs in a subshell of its own, prints nothing, and its status is the
// install's: zero only when both binaries are in place.
var uvInstall = fmt.Sprintf(`(case "$(uname -m)" in
aarch64|arm64) a=aarch64 s=%s ;;
x86_64|amd64) a=x86_64 s=%s ;;
*) exit 1 ;;
esac
f=/tmp/kibble-uv.tar.gz
curl -fsSL --retry 2 -o "$f" "https://github.com/astral-sh/uv/releases/download/%s/uv-$a-unknown-linux-musl.tar.gz" &&
  printf '%%s  %%s\n' "$s" "$f" | sha256sum -c - &&
  tar -xzf "$f" -C /usr/local/bin --strip-components=1 "uv-$a-unknown-linux-musl/uv" "uv-$a-unknown-linux-musl/uvx"
c=$?
rm -f "$f"
exit "$c") >/dev/null 2>&1`, uvChecksums["aarch64"], uvChecksums["x86_64"], uvVersion)
