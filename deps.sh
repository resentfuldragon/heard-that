#!/bin/sh
# Fetches and builds the parts that are not Go into deps/linux and deps/windows: the
# speech engine, the speech detector and a small ffmpeg. Needs curl, tar with bzip2,
# git, gcc, make, nasm and gcc-mingw-w64-x86-64. With --model it also fetches the
# English speech model, which the tests use.
set -e
cd "$(dirname "$0")"
sherpa=2.0.4
ffmpeg=n9.1
ffmpeg_commit=74e4393595cf2b5857f0da925c4e0dd74ea306e5
home=https://github.com/k2-fsa/sherpa-onnx/releases/download
mkdir -p deps/get deps/linux deps/windows

get() { # address, sha256
  file="deps/get/$(basename "$1")"
  if ! echo "$2  $file" | sha256sum -c --quiet - >/dev/null 2>&1; then
    curl -fsSL --retry 4 -o "$file" "$1"
    echo "$2  $file" | sha256sum -c --quiet -
  fi
}

l=sherpa-onnx-v$sherpa-linux-x64-shared
w=sherpa-onnx-v$sherpa-win-x64-shared-MT-Release
get $home/v$sherpa/$l.tar.bz2 941e4d2617bd6cc7a57c0b5db13d1066cecaf1972c500e885bbfd754d441f4d0
get $home/v$sherpa/$w.tar.bz2 111d4a471e049b65137bef589837f4fdcab4d4732cc4e4a7f2412f16063d41bc
get $home/asr-models/silero_vad.onnx 9e2449e1087496d8d4caba907f23e0bd3f78d91fa552479bb9c23ac09cbb1fd6
tar -xjf deps/get/$l.tar.bz2 -C deps/linux --strip-components=2 $l/lib/libonnxruntime.so $l/lib/libsherpa-onnx-c-api.so
tar -xjf deps/get/$w.tar.bz2 -C deps/windows --strip-components=2 $w/lib/onnxruntime.dll $w/lib/sherpa-onnx-c-api.dll
cp deps/get/silero_vad.onnx deps/linux/
cp deps/get/silero_vad.onnx deps/windows/

if [ ! -x deps/linux/ffmpeg ] || [ ! -f deps/windows/ffmpeg.exe ]; then
  [ -d deps/get/ffmpeg ] || git -c advice.detachedHead=false clone -q --depth 1 -b $ffmpeg https://github.com/FFmpeg/FFmpeg deps/get/ffmpeg
  [ "$(git -C deps/get/ffmpeg rev-parse HEAD)" = $ffmpeg_commit ]
  ./ffmpeg.sh deps/get/ffmpeg deps/linux linux
  ./ffmpeg.sh deps/get/ffmpeg deps/windows windows
fi

if [ "$1" = "--model" ]; then
  m=sherpa-onnx-nemo-parakeet_tdt_transducer_110m-en-36000-int8
  get $home/asr-models/$m.tar.bz2 f628312e9fdf8686374cb01a69425c41732529d540860311f16f37cbc32cfe9b
  mkdir -p deps/models
  rm -rf deps/models/english
  tar -xjf deps/get/$m.tar.bz2 -C deps/models
  mv deps/models/$m deps/models/english
fi
