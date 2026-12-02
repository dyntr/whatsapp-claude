#!/bin/sh
# Installs whatsapp-claude for macOS and Linux, opens the linking window and adds it to Claude Code.
#   curl -fsSL https://raw.githubusercontent.com/dyntr/whatsapp-claude/main/install.sh | sh
# In a cloned repository it builds the program from source (needs Go); otherwise it downloads a checked release.
# BIN_DIR changes where the program goes (default ~/.local/bin). NO_CONNECT=1 only installs.
set -eu
REPO=dyntr/whatsapp-claude
BIN_DIR=${BIN_DIR:-$HOME/.local/bin}
BIN=$BIN_DIR/whatsapp-claude
fail() { echo "Error: $*" >&2; exit 1; }

# Everything runs from one function, so a download cut off in the middle does nothing at all.
main() {
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT

  if [ -f go.mod ] && grep -q "^module github.com/$REPO\$" go.mod; then
    command -v go >/dev/null || fail "Go is missing. Install it from https://go.dev/dl (on a Mac: brew install go) and run this again."
    echo "Building from source..."
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$tmp/whatsapp-claude" .
  else
    case $(uname -s) in Darwin) os=darwin ;; Linux) os=linux ;; *) fail "this script is for macOS and Linux, see the README for Windows" ;; esac
    case $(uname -m) in arm64|aarch64) arch=arm64 ;; x86_64|amd64) arch=amd64 ;; *) fail "unsupported processor $(uname -m)" ;; esac
    file=whatsapp-claude_${os}_$arch
    url=https://github.com/$REPO/releases/latest/download
    echo "Downloading ${file}..."
    curl -fL --progress-bar -o "$tmp/$file" "$url/$file"
    curl -fsSL -o "$tmp/SHA256SUMS" "$url/SHA256SUMS"
    want=$(awk -v f="$file" '$2 == f { print $1 }' "$tmp/SHA256SUMS")
    if command -v sha256sum >/dev/null; then got=$(sha256sum "$tmp/$file" | cut -d' ' -f1); else got=$(shasum -a 256 "$tmp/$file" | cut -d' ' -f1); fi
    [ -n "$want" ] && [ "$want" = "$got" ] || fail "the downloaded file does not match its checksum"
    mv "$tmp/$file" "$tmp/whatsapp-claude"
  fi

  mkdir -p "$BIN_DIR"
  chmod 755 "$tmp/whatsapp-claude"
  mv -f "$tmp/whatsapp-claude" "$BIN"
  echo "Installed: $BIN"

  [ -z "${NO_CONNECT:-}" ] || exit 0
  "$BIN" connect
  if command -v claude >/dev/null; then
    "$BIN" register
  else
    echo "Claude Code was not found. For Claude Desktop see https://github.com/dyntr/whatsapp-claude#claude-desktop"
  fi
}

main
