#!/bin/sh
# Builds the installers into dist/:
#   HeardThat-Setup-Windows-x64.exe   Windows setup (NSIS)
#   heard-that-linux-amd64.deb        Debian, Ubuntu, Mint
#   HeardThat-Linux-x86_64.AppImage   any 64-bit Linux, no install needed
#   SHA256SUMS.txt
# Needs Go, makensis (nsis), dpkg-deb, curl and the engine parts, which deps.sh collects.
# The app folders the installers are made from are kept in dist/app.
# After changing winres/: go run github.com/tc-hib/go-winres@v0.3.3 make --in winres/winres.json --arch amd64
set -e
cd "$(dirname "$0")"
version=$(sed -n 's/^const version = "\(.*\)"/\1/p' main.go)
case "$version" in [0-9]*.[0-9]*.[0-9]*) ;; *) echo "main.go: version should look like 1.2.3, not '$version'" >&2; exit 1 ;; esac
grep -q "\"file_version\": \"$version.0\"" winres/winres.json ||
  { echo "winres/winres.json does not say $version.0; update it and rebuild the .syso (see above)" >&2; exit 1; }
if [ ! -f deps/windows/ffmpeg.exe ] || [ ! -f deps/linux/libsherpa-onnx-c-api.so ]; then ./deps.sh; fi
rm -rf dist
win="dist/app/windows"
lin="dist/app/linux"
mkdir -p "$win/engine" "$lin/engine"
export GOARCH=amd64 CGO_ENABLED=0
GOOS=windows go build -trimpath -ldflags "-s -w -H windowsgui" -o "$win/Heard That.exe" .
GOOS=linux go build -trimpath -ldflags "-s -w" -o "$lin/heard-that" .
for f in onnxruntime.dll sherpa-onnx-c-api.dll ffmpeg.exe silero_vad.onnx; do install -m 644 deps/windows/$f "$win/engine/"; done
for f in libonnxruntime.so libsherpa-onnx-c-api.so silero_vad.onnx; do install -m 644 deps/linux/$f "$lin/engine/"; done
install -m 755 deps/linux/ffmpeg "$lin/engine/"
install -m 644 LICENSE THIRD-PARTY-LICENSES.txt "$win/"
install -m 644 LICENSE THIRD-PARTY-LICENSES.txt "$lin/"
# How ffmpeg was built, as its licence (LGPL) asks.
install -m 644 ffmpeg.sh "$win/engine/ffmpeg-build-settings.sh"
install -m 644 ffmpeg.sh "$lin/engine/ffmpeg-build-settings.sh"

# ---- Code signing (not yet: there is no certificate). Set SIGN_COMMAND to a command
# ---- that signs the Windows file named as its last argument, for example
# ---- SIGN_COMMAND='sign.sh', and the app, its uninstaller and the setup are signed.
sign=""
if [ -n "$SIGN_COMMAND" ]; then
  $SIGN_COMMAND "$win/Heard That.exe"
  sign="-DSIGN=$SIGN_COMMAND"
fi

makensis -V2 -DVERSION="$version" -DSRC="$PWD/$win" -DOUT="$PWD/dist/HeardThat-Setup-Windows-x64.exe" ${sign:+"$sign"} packaging/windows/installer.nsi
packaging/linux/deb.sh "$lin" "$version" dist/heard-that-linux-amd64.deb
packaging/linux/appimage.sh "$lin" "$version" dist/HeardThat-Linux-x86_64.AppImage
(cd dist && sha256sum HeardThat-Setup-Windows-x64.exe heard-that-linux-amd64.deb HeardThat-Linux-x86_64.AppImage > SHA256SUMS.txt)
echo "Heard That $version:"
ls -l dist
