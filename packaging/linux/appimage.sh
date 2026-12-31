#!/bin/sh
# Makes the portable AppImage from a built app folder. Fetches appimagetool and the
# AppImage runtime (both checked against fixed hashes) into deps/get the first time.
# usage: appimage.sh APP_DIR VERSION OUT.AppImage
set -e
src=$(cd "$1" && pwd); version=$2; out=$3
here=$(cd "$(dirname "$0")" && pwd); top=$(cd "$here/../.." && pwd)
get="$top/deps/get"; mkdir -p "$get"

fetch() { # address, file, sha256
  if ! echo "$3  $get/$2" | sha256sum -c --quiet - >/dev/null 2>&1; then
    curl -fsSL --retry 4 -o "$get/$2" "$1"
    echo "$3  $get/$2" | sha256sum -c --quiet -
  fi
}
fetch https://github.com/AppImage/appimagetool/releases/download/1.9.0/appimagetool-x86_64.AppImage \
  appimagetool-1.9.0-x86_64.AppImage 46fdd785094c7f6e545b61afcfb0f3d98d8eab243f644b4b17698c01d06083d1
fetch https://github.com/AppImage/type2-runtime/releases/download/20251108/runtime-x86_64 \
  appimage-runtime-20251108-x86_64 2fca8b443c92510f1483a883f60061ad09b46b978b2631c807cd873a47ec260d
chmod +x "$get/appimagetool-1.9.0-x86_64.AppImage"

dir=$(mktemp -d); trap 'rm -rf "$dir"' EXIT
app="$dir/HeardThat.AppDir"
mkdir -p "$app/usr/lib/heard-that" "$app/usr/share/applications" "$app/usr/share/icons/hicolor/scalable/apps"
cp -R "$src/heard-that" "$src/engine" "$src/LICENSE" "$src/THIRD-PARTY-LICENSES.txt" "$app/usr/lib/heard-that/"
install -m 755 "$here/AppRun" "$app/AppRun"
install -m 644 "$here/heard-that.desktop" "$app/heard-that.desktop"
install -m 644 "$here/heard-that.desktop" "$app/usr/share/applications/heard-that.desktop"
install -m 644 "$top/ui/icon.svg" "$app/heard-that.svg"
install -m 644 "$top/ui/icon.svg" "$app/usr/share/icons/hicolor/scalable/apps/heard-that.svg"
ln -s heard-that.svg "$app/.DirIcon"
chmod -R u=rwX,go=rX "$app"
chmod 755 "$app/AppRun" "$app/usr/lib/heard-that/heard-that" "$app/usr/lib/heard-that/engine/ffmpeg"

# No FUSE needed to build; no update information, as the app does not update itself.
APPIMAGE_EXTRACT_AND_RUN=1 ARCH=x86_64 VERSION="$version" \
  "$get/appimagetool-1.9.0-x86_64.AppImage" --no-appstream \
  --runtime-file "$get/appimage-runtime-20251108-x86_64" "$app" "$out" >"$dir/log" 2>&1 || { cat "$dir/log"; exit 1; }
chmod 755 "$out"
echo "made $out"
