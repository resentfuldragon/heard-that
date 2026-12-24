#!/bin/sh
# Builds a small ffmpeg that can only read sound and still pictures out of media files.
# usage: ffmpeg.sh SOURCE_DIR OUT_DIR linux|windows
set -e
src=$(cd "$1" && pwd); mkdir -p "$2"; out=$(cd "$2" && pwd)
case "$3" in
  windows) target="--arch=x86_64 --target-os=mingw32 --cross-prefix=x86_64-w64-mingw32-"; name=ffmpeg.exe; strip=x86_64-w64-mingw32-strip ;;
  *) target=""; name=ffmpeg; strip=strip ;;
esac
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT; cd "$work"
list() { for x in $2; do printf ' --enable-%s=%s' "$1" "$x"; done; }
"$src/configure" $target --disable-everything --disable-autodetect --disable-network --disable-doc --disable-debug \
  --disable-ffplay --disable-ffprobe --disable-avdevice --disable-shared --enable-static --extra-ldflags=-static --extra-ldexeflags=-static \
  $(list protocol "file pipe") \
  $(list demuxer "aac ac3 aiff amr amrnb amrwb ape asf au avi caf dts dtshd dv eac3 flac flv gsm image2 matroska mlp mov mp3 mpc mpc8 mpegps mpegts mpegvideo mxf nsv nut ogg rm truehd tta voc w64 wav wv xwma") \
  $(list decoder "aac aac_fixed aac_latm ac3 eac3 alac als amrnb amrwb ape atrac1 atrac3 atrac3p cook dca flac g723_1 g729 gsm gsm_ms ilbc mace3 mace6 metasound mlp mp1float mp2float mp3float mp3adufloat mp3on4float mpc7 mpc8 nellymoser opus qcelp qdm2 qdmc ra_144 ra_288 sipr speex tak truehd truespeech tta twinvq vorbis wavpack wmalossless wmapro wmav1 wmav2 wmavoice pcm_* adpcm_*") \
  $(list decoder "h264 hevc vp6 vp6f vp8 vp9 mpeg1video mpeg2video mpeg4 msmpeg4v1 msmpeg4v2 msmpeg4v3 h263 h263i flv wmv1 wmv2 wmv3 vc1 mjpeg theora prores dvvideo svq1 svq3 cinepak indeo5 rawvideo png") \
  $(list parser "aac aac_latm ac3 amr dca flac g723_1 g729 gsm h263 h264 hevc mjpeg mlp mpeg4video mpegaudio mpegvideo opus tak vc1 vorbis vp8 vp9") \
  $(list bsf "aac_adtstoasc h264_mp4toannexb hevc_mp4toannexb vp9_superframe_split extract_extradata") \
  $(list filter "aresample aformat anull atrim scale format null trim") \
  $(list encoder "pcm_s16le mjpeg") $(list muxer "pcm_s16le image2pipe mjpeg null")
make -j"$(nproc)" ffmpeg$([ "$3" = windows ] && echo .exe) >/dev/null
$strip -o "$out/$name" "$name"
