#!/usr/bin/env bash
# Installs a release built by release-build.sh with site/install.sh, from a
# file server on this machine, and checks that the binary runs here.
# usage: try-install.sh VERSION RELEASE_DIR
set -euo pipefail

version="$1"
release="$(cd "$2" && pwd)"
installer="$(cd "$(dirname "$0")/../.." && pwd)/site/install.sh"

work="$(mktemp -d)"
server=
trap 'if [ -n "$server" ]; then kill "$server"; fi; rm -rf "$work"' EXIT
mkdir -p "$work/www/latest"
cp -R "$release" "$work/www/latest/download"

python3 -u -m http.server 0 --bind 127.0.0.1 --directory "$work/www" > "$work/server.log" 2>&1 &
server=$!
port=
for _ in $(seq 100); do
  port="$(sed -n 's/^Serving HTTP on .* port \([0-9]*\).*/\1/p' "$work/server.log")"
  if [ -n "$port" ]; then break; fi
  sleep 0.1
done
if [ -z "$port" ]; then cat "$work/server.log" >&2; exit 1; fi

HATAORI_RELEASES_URL="http://127.0.0.1:$port" HATAORI_INSTALL_DIR="$work/bin" sh < "$installer"

got="$("$work/bin/hataori" version)"
echo "$got"
case "$got" in
  "hataori $version (commit "*", modified)") echo "built from a modified source" >&2; exit 1 ;;
  "hataori $version (commit "*) ;;
  *) echo "expected version $version" >&2; exit 1 ;;
esac
