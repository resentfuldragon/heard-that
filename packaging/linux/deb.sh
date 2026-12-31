#!/bin/sh
# Makes the Debian/Ubuntu/Mint package from a built app folder.
# usage: deb.sh APP_DIR VERSION OUT.deb
#   APP_DIR holds heard-that, engine/, LICENSE and THIRD-PARTY-LICENSES.txt
set -e
src=$(cd "$1" && pwd); version=$2; out=$3
here=$(cd "$(dirname "$0")" && pwd); top=$(cd "$here/../.." && pwd)
root=$(mktemp -d); trap 'rm -rf "$root"' EXIT

lib=$root/usr/lib/heard-that
mkdir -p "$lib" "$root/usr/bin" "$root/usr/share/applications" "$root/usr/share/doc/heard-that" \
  "$root/usr/share/icons/hicolor/scalable/apps" "$root/DEBIAN"
cp -R "$src/heard-that" "$src/engine" "$lib/"
ln -s ../lib/heard-that/heard-that "$root/usr/bin/heard-that"
install -m 644 "$here/heard-that.desktop" "$root/usr/share/applications/"
install -m 644 "$top/ui/icon.svg" "$root/usr/share/icons/hicolor/scalable/apps/heard-that.svg"
for s in 16 32 48 64 256; do
  mkdir -p "$root/usr/share/icons/hicolor/${s}x${s}/apps"
  install -m 644 "$top/winres/icon$s.png" "$root/usr/share/icons/hicolor/${s}x${s}/apps/heard-that.png"
done
{
  echo "Heard That"
  echo
  cat "$src/LICENSE"
  echo
  cat "$src/THIRD-PARTY-LICENSES.txt"
} > "$root/usr/share/doc/heard-that/copyright"
chmod -R u=rwX,go=rX "$root"
chmod 755 "$lib/heard-that" "$lib/engine/ffmpeg"

size=$(du -sk --exclude=DEBIAN "$root" | cut -f1)
cat > "$root/DEBIAN/control" <<CONTROL
Package: heard-that
Version: $version
Architecture: amd64
Maintainer: Heard That contributors
Installed-Size: $size
Depends: libc6 (>= 2.17), libstdc++6, libgcc-s1
Recommends: libgtk-3-0t64 | libgtk-3-0, libwebkit2gtk-4.1-0 | libwebkit2gtk-4.0-37, xdg-utils
Suggests: zenity | kdialog
Section: sound
Priority: optional
Description: Search what was said in your videos and recordings
 Heard That listens to the videos, voice notes, podcasts and meetings in the
 folders you choose, writes down what is said, and finds any phrase again, to
 be played from that second. It works offline; the speech model is downloaded
 once, the first time.
CONTROL
dpkg-deb --root-owner-group -Zxz --build "$root" "$out" >/dev/null
echo "made $out"
