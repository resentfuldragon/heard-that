#!/bin/sh
# Builds the Windows and Linux downloads into dist/. Needs Go, zip, and the engine
# parts, which deps.sh collects.
# After changing winres/: go run github.com/tc-hib/go-winres@latest make --in winres/winres.json --arch amd64
set -e
cd "$(dirname "$0")"
if [ ! -f deps/windows/ffmpeg.exe ] || [ ! -f deps/linux/libsherpa-onnx-c-api.so ]; then ./deps.sh; fi
rm -rf dist
win="dist/Heard That"
lin=dist/heard-that
mkdir -p "$win/engine" $lin/engine
export GOARCH=amd64 CGO_ENABLED=0
GOOS=windows go build -trimpath -ldflags "-s -w -H windowsgui" -o "$win/Heard That.exe" .
GOOS=linux go build -trimpath -ldflags "-s -w" -o $lin/heard-that .
for f in onnxruntime.dll sherpa-onnx-c-api.dll ffmpeg.exe silero_vad.onnx; do install -m 644 deps/windows/$f "$win/engine/"; done
for f in libonnxruntime.so libsherpa-onnx-c-api.so silero_vad.onnx; do install -m 644 deps/linux/$f $lin/engine/; done
install -m 755 deps/linux/ffmpeg $lin/engine/
install -m 644 LICENSE THIRD-PARTY-LICENSES.txt "$win/"
install -m 644 LICENSE THIRD-PARTY-LICENSES.txt ui/icon.svg $lin/
install -m 755 linux/install.sh $lin/
(cd dist && zip -qr Heard-That-Windows.zip "Heard That")
tar -C dist --owner=0 --group=0 -czf dist/Heard-That-Linux.tar.gz heard-that
rm -r "$win" $lin
