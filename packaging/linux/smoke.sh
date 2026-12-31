#!/bin/sh
# Checks the Linux installers the way a user gets them.
#   smoke.sh install-deb DIST     install the .deb with apt (uses sudo unless root), check it, run it
#   smoke.sh remove-deb           remove it again and check that it is gone
#   smoke.sh appimage DIST        run the AppImage headless and check it
# The version expected is the one in main.go.
set -eu
top=$(cd "$(dirname "$0")/../.." && pwd)
version=$(sed -n 's/^const version = "\(.*\)"/\1/p' "$top/main.go")
sudo=""; [ "$(id -u)" = 0 ] || sudo=sudo
fail() { echo "FAIL: $*" >&2; exit 1; }

# serves COMMAND...: starts the app in its headless mode and asks it how it is.
serves() {
  data=$(mktemp -d)
  setsid "$@" -serve 127.0.0.1:0 -data "$data" >"$data/out.txt" 2>&1 &
  i=0
  until [ -s "$data/running.json" ]; do
    i=$((i + 1)); [ $i -lt 150 ] || { cat "$data/out.txt"; fail "$* did not start"; }
    sleep 0.2
  done
  sleep 0.2
  host=$(sed 's/.*"host":"\([^"]*\)".*/\1/' "$data/running.json")
  key=$(sed 's/.*"key":"\([^"]*\)".*/\1/' "$data/running.json")
  start=$(curl -fsS -H "X-Key: $key" "http://$host/api/start")
  pkill -f -- "-data $data" || true
  echo "$start" | grep -q "\"version\":\"$version\"" || fail "wrong version: $start"
  echo "$start" | grep -q '"broken":false' || fail "the engine is missing: $start"
  echo "ok: $* started and answered as version $version"
  rm -rf "$data"
}

case "$1" in
install-deb)
  $sudo apt-get install -y "$(cd "$2" && pwd)/heard-that-linux-amd64.deb"
  [ "$(dpkg-query -W -f='${Version}' heard-that)" = "$version" ] || fail "dpkg has the wrong version"
  for f in /usr/bin/heard-that /usr/lib/heard-that/heard-that /usr/lib/heard-that/engine/ffmpeg \
    /usr/lib/heard-that/engine/libonnxruntime.so /usr/lib/heard-that/engine/libsherpa-onnx-c-api.so \
    /usr/lib/heard-that/engine/silero_vad.onnx /usr/share/applications/heard-that.desktop \
    /usr/share/icons/hicolor/scalable/apps/heard-that.svg /usr/share/doc/heard-that/copyright; do
    [ -e "$f" ] || fail "missing $f"
  done
  if command -v desktop-file-validate >/dev/null; then desktop-file-validate /usr/share/applications/heard-that.desktop; fi
  serves heard-that
  ;;
remove-deb)
  $sudo apt-get remove -y heard-that
  [ ! -e /usr/lib/heard-that ] && [ ! -e /usr/bin/heard-that ] && [ ! -e /usr/share/applications/heard-that.desktop ] ||
    fail "files were left behind"
  echo "ok: removed"
  ;;
appimage)
  img="$(cd "$2" && pwd)/HeardThat-Linux-x86_64.AppImage"
  [ -x "$img" ] || chmod +x "$img"
  # Mounting needs FUSE, which build machines rarely have; this unpacks it instead.
  APPIMAGE_EXTRACT_AND_RUN=1 serves "$img"
  ;;
*)
  sed -n '2,6p' "$0"; exit 2 ;;
esac
