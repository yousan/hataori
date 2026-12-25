#!/bin/sh
# Installs hataori from its GitHub releases:
#
#   curl -fsSL https://yousan.github.io/hataori/install.sh | sh
#
# HATAORI_VERSION      the release to install, such as v0.1.0 (default: the latest)
# HATAORI_INSTALL_DIR  where to put the binary (default: ~/.local/bin)
# HATAORI_RELEASES_URL where the releases are (for a mirror, and for the tests)
#
# It checks the download's SHA-256, needs no sudo and edits no startup file.
# Everything is in functions and the last line calls main, so a script that
# was cut off while downloading does nothing.
set -eu

guide=https://github.com/yousan/hataori#getting-started

die() {
  echo "hataori install: $*" >&2
  exit 1
}

have() {
  command -v "$1" >/dev/null 2>&1
}

# fetch URL FILE: succeeds only when the server had the file.
fetch() {
  status=$(curl -sSL --proto-redir '=https' -w '%{http_code}' -o "$2" "$1") ||
    die "could not download $1; check your connection and run this again"
  case $status in
    200) return 0 ;;
    404) return 1 ;;
    *) die "$1 answered HTTP $status; try again later" ;;
  esac
}

sha256() {
  if have sha256sum; then
    sha256sum "$1"
  else
    shasum -a 256 "$1"
  fi | cut -d ' ' -f 1
}

main() {
  case $(uname -s) in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    MINGW* | MSYS* | CYGWIN*) die "hataori does not run on Windows itself; run this inside WSL" ;;
    *) die "there is no hataori binary for $(uname -s); build it from source: $guide" ;;
  esac
  case $(uname -m) in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) die "there is no hataori binary for $(uname -m) CPUs; build it from source: $guide" ;;
  esac
  have curl || die "curl is missing; install it with your package manager and run this again"
  have sha256sum || have shasum ||
    die "sha256sum and shasum are missing; install one (in coreutils or perl) and run this again"

  dir=${HATAORI_INSTALL_DIR:-}
  if [ -z "$dir" ]; then
    [ -n "${HOME:-}" ] || die "HOME is not set; set HATAORI_INSTALL_DIR to the directory to install into"
    dir=$HOME/.local/bin
  fi
  [ ! -d "$dir/hataori" ] || die "$dir/hataori is a directory; set HATAORI_INSTALL_DIR to another place"

  releases=${HATAORI_RELEASES_URL:-https://github.com/yousan/hataori/releases}
  version=${HATAORI_VERSION:-}
  if [ -n "$version" ]; then
    version=v${version#v}
    from=$releases/download/$version
  else
    from=$releases/latest/download
  fi

  staged=
  tmp=$(mktemp -d) || die "could not make a temporary directory; check that ${TMPDIR:-/tmp} is writable"
  trap 'rm -rf "$tmp"; [ -z "$staged" ] || rm -f "$staged"' EXIT
  trap 'exit 1' HUP INT TERM

  archive=hataori_${os}_${arch}.tar.gz
  echo "Downloading hataori ${version:-(latest release)} for $os/$arch"
  if ! fetch "$from/SHA256SUMS" "$tmp/SHA256SUMS"; then
    [ -z "$version" ] || die "there is no release $version; pick one from $releases"
    die "hataori has no release yet; build it from source: $guide"
  fi
  fetch "$from/$archive" "$tmp/$archive" ||
    die "this release has no $archive; build it from source: $guide"

  want=$(awk -v name="$archive" '$2 == name { print $1 }' "$tmp/SHA256SUMS")
  got=$(sha256 "$tmp/$archive")
  if [ -z "$want" ] || [ "$want" != "$got" ]; then
    die "the checksum of $archive does not match, so nothing was installed; run this again, and report it if it stays: https://github.com/yousan/hataori/issues"
  fi
  tar -xzf "$tmp/$archive" -C "$tmp" hataori || die "could not unpack $archive; check that tar and gzip are installed"

  # Copied beside its final place first, so that hataori is replaced whole.
  staged=$dir/.hataori-install.$$
  { mkdir -p "$dir" && cp "$tmp/hataori" "$staged" && chmod 755 "$staged"; } ||
    die "could not write to $dir; set HATAORI_INSTALL_DIR to a directory you can write to"
  installed=$("$staged" version </dev/null) || die "the downloaded hataori does not run here; build it from source: $guide"
  mv -f "$staged" "$dir/hataori" || die "could not replace $dir/hataori; check its permissions"

  echo "Installed $installed"
  echo "  in $dir/hataori"
  case ":${PATH:-}:" in
    *":$dir:"*) ;;
    *)
      echo
      echo "$dir is not on your PATH. Add this line to your shell's startup file:"
      echo "  export PATH=\"$dir:\$PATH\""
      ;;
  esac
  echo
  echo "Next, connect it to your chat: $guide"
}

main "$@"
