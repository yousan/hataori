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

# Not `python3 -m http.server`, which looks up this machine's name when it
# starts: that can take many seconds on macOS.
python3 - "$work/www" "$work/port" > "$work/server.log" 2>&1 <<'PY' &
import functools, http.server, os, socketserver, sys
handler = functools.partial(http.server.SimpleHTTPRequestHandler, directory=sys.argv[1])
with socketserver.ThreadingTCPServer(("127.0.0.1", 0), handler) as server:
    with open(sys.argv[2] + ".new", "w") as f:
        f.write(str(server.server_address[1]))
    os.rename(sys.argv[2] + ".new", sys.argv[2])
    server.serve_forever()
PY
server=$!
for _ in $(seq 100); do
  if [ -e "$work/port" ]; then break; fi
  sleep 0.1
done
if ! [ -e "$work/port" ]; then
  echo "the file server did not start" >&2
  cat "$work/server.log" >&2
  exit 1
fi
port="$(cat "$work/port")"

HATAORI_RELEASES_URL="http://127.0.0.1:$port" HATAORI_INSTALL_DIR="$work/bin" sh < "$installer"

got="$("$work/bin/hataori" version)"
echo "$got"
case "$got" in
  "hataori $version (commit "*", modified)") echo "built from a modified source" >&2; exit 1 ;;
  "hataori $version (commit "*) ;;
  *) echo "expected version $version" >&2; exit 1 ;;
esac
