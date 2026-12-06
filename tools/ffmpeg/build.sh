#!/bin/sh
# Builds the minimal static FFmpeg that self-contained RTSPtoImage
# binaries link: the H.264 and H.265 decoders and swscale, nothing else
# (no network, no hardware APIs, no external libraries).
#
#   tools/ffmpeg/build.sh PREFIX [GOOS_GOARCH]
#
# GOOS_GOARCH defaults to this machine. Cross targets: windows_amd64 and
# windows_386 (mingw-w64), darwin_amd64 and darwin_arm64 (clang -arch).
# x86 targets need nasm. A finished build in PREFIX is reused.
set -eu

VERSION=8.1.4
SHA256=8155bdaf6640bfcec206d543a152832d1737a225eb64edf7d9e4f912f0f04bac

prefix=${1:?usage: build.sh PREFIX [GOOS_GOARCH]}
target=${2:-}
stamp="$VERSION $target"
if [ -f "$prefix/.built" ] && [ "$(cat "$prefix/.built")" = "$stamp" ]; then
	echo "FFmpeg $VERSION for ${target:-this machine} is in $prefix"
	exit 0
fi

set -- --enable-static --disable-shared --enable-pic \
	--disable-programs --disable-doc --disable-debug --disable-network \
	--disable-autodetect --disable-everything \
	--disable-avformat --disable-avdevice --disable-avfilter --disable-swresample \
	--enable-avcodec --enable-avutil --enable-swscale \
	--enable-decoder=h264,hevc

case $target in
windows_amd64) set -- "$@" --enable-cross-compile --target-os=mingw32 --arch=x86_64 --cross-prefix=x86_64-w64-mingw32- ;;
windows_386) set -- "$@" --enable-cross-compile --target-os=mingw32 --arch=x86 --cross-prefix=i686-w64-mingw32- ;;
darwin_amd64) set -- "$@" --enable-cross-compile --target-os=darwin --arch=x86_64 --cc="clang -arch x86_64" --extra-ldflags="-arch x86_64" ;;
darwin_arm64) set -- "$@" --enable-cross-compile --target-os=darwin --arch=aarch64 --cc="clang -arch arm64" --extra-ldflags="-arch arm64" ;;
"" | linux_* | freebsd_*) ;;
*) echo "build.sh: unknown target $target" >&2; exit 2 ;;
esac

case $target in
windows_amd64 | windows_386 | darwin_amd64 | linux_amd64 | linux_386) need_nasm=1 ;;
"") case $(uname -m) in x86_64 | amd64 | i?86) need_nasm=1 ;; *) need_nasm= ;; esac ;;
*) need_nasm= ;;
esac
if [ -n "$need_nasm" ] && ! command -v nasm >/dev/null; then
	echo "build.sh: nasm is needed for x86 targets (apt/apk/brew install nasm)" >&2
	exit 1
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
src=ffmpeg-$VERSION.tar.xz
url=https://ffmpeg.org/releases/$src
echo "Downloading $url"
if command -v curl >/dev/null; then curl -fsSL -o "$work/$src" "$url"; else wget -qO "$work/$src" "$url"; fi
if command -v sha256sum >/dev/null; then sum=$(sha256sum "$work/$src"); else sum=$(shasum -a 256 "$work/$src"); fi
if [ "${sum%% *}" != "$SHA256" ]; then
	echo "build.sh: checksum mismatch for $src" >&2
	exit 1
fi
tar -xJf "$work/$src" -C "$work"

jobs=$(getconf _NPROCESSORS_ONLN 2>/dev/null || sysctl -n hw.ncpu 2>/dev/null || echo 4)
rm -rf "$prefix"
mkdir -p "$prefix"
prefix=$(cd "$prefix" && pwd)
cd "$work/ffmpeg-$VERSION"
echo "Configuring FFmpeg $VERSION for ${target:-this machine}"
./configure --prefix="$prefix" "$@" >"$work/configure.log" 2>&1 || { tail -40 "$work/configure.log"; tail -60 ffbuild/config.log; exit 1; }
make -j"$jobs" >"$work/make.log" 2>&1 || { tail -60 "$work/make.log"; exit 1; }
make install >/dev/null
mkdir -p "$prefix/share/licenses"
cp COPYING.LGPLv2.1 "$prefix/share/licenses/FFmpeg-COPYING.LGPLv2.1"
echo "$stamp" >"$prefix/.built"
echo "FFmpeg $VERSION for ${target:-this machine} installed in $prefix"
