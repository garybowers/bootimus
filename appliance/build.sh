#!/bin/bash
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$HERE/.." && pwd)"
BUILD_DIR="$HERE/build"
VERSION="${VERSION:-$(cat "$REPO_ROOT/VERSION")}"

APPLIANCE_ARCH="${APPLIANCE_ARCH:-amd64}"
case "$APPLIANCE_ARCH" in
    amd64)
        GO_ARCH=amd64
        ALPINE_ARCH=x86_64
        SERIAL_TTY=ttyS0
        ;;
    arm64)
        GO_ARCH=arm64
        ALPINE_ARCH=aarch64
        SERIAL_TTY=ttyAMA0
        ;;
    *)
        echo "ERROR: APPLIANCE_ARCH must be 'amd64' or 'arm64' (got: $APPLIANCE_ARCH)"
        exit 1
        ;;
esac

IMAGE_BASE="bootimus-appliance-${VERSION}-${APPLIANCE_ARCH}"
IMAGE_SIZE_BYTES="${IMAGE_SIZE_BYTES:-2147483648}"
ALPINE_BRANCH="${ALPINE_BRANCH:-v3.24}"
ALPINE_MIRROR="${ALPINE_MIRROR:-https://dl-cdn.alpinelinux.org/alpine}"

case "$ALPINE_MIRROR" in
    https://*) ;;
    *)
        echo "ERROR: ALPINE_MIRROR must be an https:// URL (got: $ALPINE_MIRROR)"
        exit 1
        ;;
esac

if [ "$IMAGE_SIZE_BYTES" -lt 1073741824 ]; then
    echo "ERROR: IMAGE_SIZE_BYTES must be at least 1073741824 (1 GiB)"
    exit 1
fi

mkdir -p "$BUILD_DIR"

HOST_ARCH=$(uname -m)
case "$HOST_ARCH:$APPLIANCE_ARCH" in
    x86_64:amd64|aarch64:arm64)
        ;;
    *)
        if ! [ -f /proc/sys/fs/binfmt_misc/qemu-aarch64 ] && [ "$APPLIANCE_ARCH" = "arm64" ]; then
            echo "ERROR: cross-building arm64 on $HOST_ARCH needs qemu-user-static + binfmt_misc on the host."
            echo "       On Arch:   sudo pacman -S qemu-user-static qemu-user-static-binfmt"
            echo "       On Debian: sudo apt install qemu-user-static binfmt-support"
            echo "       Or build on an actual arm64 machine."
            exit 1
        fi
        if ! [ -f /proc/sys/fs/binfmt_misc/qemu-x86_64 ] && [ "$APPLIANCE_ARCH" = "amd64" ]; then
            echo "ERROR: cross-building amd64 on $HOST_ARCH needs qemu-user-static + binfmt_misc on the host."
            exit 1
        fi
        ;;
esac

PREBUILT="$REPO_ROOT/bootimus-linux-${GO_ARCH}"
if [ -x "$PREBUILT" ]; then
    echo ">> [1/3] Reusing existing $PREBUILT"
    cp "$PREBUILT" "$BUILD_DIR/bootimus"
else
    echo ">> [1/3] Cross-compiling bootimus $VERSION for linux/$GO_ARCH"
    (
        cd "$REPO_ROOT"
        CGO_ENABLED=0 GOOS=linux GOARCH="$GO_ARCH" \
            go build -trimpath -ldflags="-w -s -X bootimus/internal/server.Version=${VERSION}" \
            -o "$BUILD_DIR/bootimus" .
    )
fi
echo "   $(du -h "$BUILD_DIR/bootimus" | cut -f1), $APPLIANCE_ARCH $VERSION"

STAGE="$BUILD_DIR/stage"
rm -rf "$STAGE"
mkdir -p "$STAGE/usr/local/bin"
cp -a "$HERE/overlay/." "$STAGE/"
cp "$BUILD_DIR/bootimus" "$STAGE/usr/local/bin/bootimus"
chmod 0755 "$STAGE/usr/local/bin/bootimus" "$STAGE/usr/local/bin/bootimus-info" \
    "$STAGE/etc/init.d/bootimus" "$STAGE/etc/init.d/bootimus-firstboot"

echo ">> [2/3] Building Alpine ${ALPINE_BRANCH#v} image for $APPLIANCE_ARCH ($ALPINE_ARCH) in Docker"
docker run --rm --privileged \
    -v /dev:/dev \
    -v "$BUILD_DIR:/out" \
    -v "$STAGE:/stage:ro" \
    -v "$HERE/setup.sh:/setup.sh:ro" \
    -v "$HERE/mkimage.sh:/mkimage.sh:ro" \
    -e ALPINE_BRANCH="$ALPINE_BRANCH" \
    -e ALPINE_MIRROR="$ALPINE_MIRROR" \
    -e ALPINE_ARCH="$ALPINE_ARCH" \
    -e IMAGE_SIZE_BYTES="$IMAGE_SIZE_BYTES" \
    -e IMAGE_BASE="$IMAGE_BASE" \
    -e SERIAL_TTY="$SERIAL_TTY" \
    -e HOST_UID="$(id -u)" \
    -e HOST_GID="$(id -g)" \
    "alpine:${ALPINE_BRANCH#v}" sh /mkimage.sh

echo ">> [3/3] Checking the output"
for ext in img qcow2 vmdk; do
    if [ ! -s "$BUILD_DIR/$IMAGE_BASE.$ext" ]; then
        echo "ERROR: $BUILD_DIR/$IMAGE_BASE.$ext was not produced"
        exit 1
    fi
done
USED_BYTES=$(du -B1 "$BUILD_DIR/$IMAGE_BASE.img" | cut -f1)
if [ "$USED_BYTES" -lt 100000000 ]; then
    echo "ERROR: built image only holds $(du -h "$BUILD_DIR/$IMAGE_BASE.img" | cut -f1) of data; the build failed silently."
    rm -f "$BUILD_DIR/$IMAGE_BASE".{img,qcow2,vmdk}
    exit 1
fi

echo ""
for ext in img qcow2 vmdk; do
    echo "   $BUILD_DIR/$IMAGE_BASE.$ext ($(du -h --apparent-size "$BUILD_DIR/$IMAGE_BASE.$ext" | cut -f1))"
done
echo ""
echo "Write the .img to a USB stick with Etcher, Rufus or:"
echo "   sudo dd if=$BUILD_DIR/$IMAGE_BASE.img of=/dev/sdX bs=4M conv=fsync status=progress"
