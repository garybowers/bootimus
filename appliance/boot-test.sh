#!/bin/bash
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

FIRMWARE="${1:-}"
SOURCE="${2:-}"
if [ -z "$FIRMWARE" ] || [ -z "$SOURCE" ]; then
    echo "Usage: $0 uefi|bios <image.img|image.qcow2|image.vmdk>"
    exit 2
fi

DISK_SIZE="${DISK_SIZE:-8G}"
MIN_ROOT_BYTES="${MIN_ROOT_BYTES:-6442450944}"
BOOT_TIMEOUT="${BOOT_TIMEOUT:-600}"
ADMIN_PORT="${ADMIN_PORT:-18081}"
HTTP_PORT="${HTTP_PORT:-18080}"
RUN_DIR="${RUN_DIR:-$HERE/build/boot-test-$FIRMWARE}"

case "$SOURCE" in
    *.img) SOURCE_FORMAT=raw ;;
    *.qcow2) SOURCE_FORMAT=qcow2 ;;
    *.vmdk) SOURCE_FORMAT=vmdk ;;
    *) echo "Unknown image format: $SOURCE"; exit 2 ;;
esac

rm -rf "$RUN_DIR"
mkdir -p "$RUN_DIR"
SERIAL_LOG="$RUN_DIR/serial.log"
MONITOR="$RUN_DIR/monitor.sock"
DISK="$RUN_DIR/disk.qcow2"

qemu-img create -q -f qcow2 -F "$SOURCE_FORMAT" -b "$(realpath "$SOURCE")" "$DISK" "$DISK_SIZE"

ARGS=(-m 1536 -smp 2 -display none -no-reboot
    -serial "file:$SERIAL_LOG"
    -monitor "unix:$MONITOR,server,nowait"
    -netdev "user,id=n0,hostfwd=tcp:127.0.0.1:$ADMIN_PORT-:8081,hostfwd=tcp:127.0.0.1:$HTTP_PORT-:8080")

if [ -w /dev/kvm ]; then
    ARGS+=(-accel kvm -cpu host)
else
    echo "KVM is not available; falling back to TCG, which is much slower"
    ARGS+=(-accel tcg)
fi

case "$FIRMWARE" in
    uefi)
        OVMF_CODE=""
        for pair in \
            /usr/share/OVMF/OVMF_CODE_4M.fd:/usr/share/OVMF/OVMF_VARS_4M.fd \
            /usr/share/OVMF/OVMF_CODE.fd:/usr/share/OVMF/OVMF_VARS.fd \
            /usr/share/edk2-ovmf/x64/OVMF_CODE.4m.fd:/usr/share/edk2-ovmf/x64/OVMF_VARS.4m.fd \
            /usr/share/edk2/x64/OVMF_CODE.4m.fd:/usr/share/edk2/x64/OVMF_VARS.4m.fd \
            /usr/share/edk2/ovmf/OVMF_CODE.fd:/usr/share/edk2/ovmf/OVMF_VARS.fd; do
            if [ -f "${pair%%:*}" ] && [ -f "${pair##*:}" ]; then
                OVMF_CODE="${pair%%:*}"
                cp "${pair##*:}" "$RUN_DIR/ovmf-vars.fd"
                break
            fi
        done
        if [ -z "$OVMF_CODE" ]; then
            echo "No OVMF firmware found; install the ovmf or edk2-ovmf package"
            exit 1
        fi
        ARGS+=(-machine q35
            -drive "if=pflash,format=raw,readonly=on,file=$OVMF_CODE"
            -drive "if=pflash,format=raw,file=$RUN_DIR/ovmf-vars.fd"
            -drive "file=$DISK,format=qcow2,if=virtio"
            -device "virtio-net-pci,netdev=n0")
        ;;
    bios)
        ARGS+=(-machine pc
            -drive "file=$DISK,format=qcow2,if=ide"
            -device "e1000,netdev=n0")
        ;;
    *)
        echo "Firmware must be uefi or bios (got: $FIRMWARE)"
        exit 2
        ;;
esac

QEMU_PID=""
finish() {
    if [ -n "$QEMU_PID" ] && kill -0 "$QEMU_PID" 2>/dev/null; then
        kill "$QEMU_PID" 2>/dev/null || true
        wait "$QEMU_PID" 2>/dev/null || true
    fi
}
trap finish EXIT

fail() {
    echo "FAIL ($FIRMWARE): $*"
    echo "---- last 80 lines of the serial console ----"
    tail -n 80 "$SERIAL_LOG" 2>/dev/null | tr -d '\r' || true
    exit 1
}

echo "Booting $SOURCE ($SOURCE_FORMAT) under $FIRMWARE with a $DISK_SIZE disk"
qemu-system-x86_64 "${ARGS[@]}" &
QEMU_PID=$!

deadline=$((SECONDS + BOOT_TIMEOUT))
until curl -sf -o /dev/null "http://127.0.0.1:$ADMIN_PORT/"; do
    kill -0 "$QEMU_PID" 2>/dev/null || fail "QEMU exited before the admin UI answered"
    [ "$SECONDS" -lt "$deadline" ] || fail "admin UI did not answer within ${BOOT_TIMEOUT}s"
    sleep 3
done
echo "Admin UI answered after ${SECONDS}s"

PASSWORD=""
until [ -n "$PASSWORD" ]; do
    PASSWORD=$(tr -d '\r' < "$SERIAL_LOG" | sed -n 's/.*Initial admin password: \([^ ]*\) .*/\1/p' | head -n 1)
    [ -n "$PASSWORD" ] && break
    [ "$SECONDS" -lt "$deadline" ] || fail "the console banner never showed the initial admin password"
    sleep 2
done
echo "Console banner showed the initial admin password"

LOGIN=$(jq -n --arg p "$PASSWORD" '{username: "admin", password: $p}')
TOKEN=$(curl -sf -H 'Content-Type: application/json' -d "$LOGIN" "http://127.0.0.1:$ADMIN_PORT/api/login" | jq -r '.data.token // empty') \
    || fail "logging in with the banner password failed"
[ -n "$TOKEN" ] || fail "login returned no token"
echo "Logged in as admin with the banner password"

INFO=$(curl -sf -H "Authorization: Bearer $TOKEN" "http://127.0.0.1:$ADMIN_PORT/api/server-info") \
    || fail "GET /api/server-info failed"
echo "$INFO" | jq '.data.configuration, (.data.system_stats.disk // [])'

ROOT_BYTES=$(echo "$INFO" | jq -r '[.data.system_stats.disk[]? | select(.path == "/") | .total][0] // 0')
[ "$ROOT_BYTES" -ge "$MIN_ROOT_BYTES" ] \
    || fail "root filesystem is $ROOT_BYTES bytes, expected at least $MIN_ROOT_BYTES after growing into the $DISK_SIZE disk"
echo "Root filesystem grew to $ROOT_BYTES bytes"

echo "$INFO" | jq -e '.data.configuration.proxy_dhcp | startswith("Enabled")' >/dev/null \
    || fail "proxyDHCP is not enabled"
echo "$INFO" | jq -e '.data.configuration.windows_smb | startswith("Enabled")' >/dev/null \
    || fail "the Windows SMB server is not running"
echo "$INFO" | jq -e '.data.configuration.windows_smb_patcher == "Available"' >/dev/null \
    || fail "wimlib-imagex is missing"

MENU=$(curl -sf "http://127.0.0.1:$HTTP_PORT/menu.ipxe") || fail "PXE HTTP port did not serve menu.ipxe"
case "$MENU" in
    "#!ipxe"*) echo "PXE HTTP port served an iPXE menu" ;;
    *) fail "menu.ipxe did not start with #!ipxe" ;;
esac

echo "Requesting an ACPI shutdown"
python3 -c 'import socket, sys, time; s = socket.socket(socket.AF_UNIX); s.connect(sys.argv[1]); s.sendall(b"system_powerdown\n"); time.sleep(1)' "$MONITOR" \
    || fail "could not reach the QEMU monitor"
shutdown_deadline=$((SECONDS + 90))
while kill -0 "$QEMU_PID" 2>/dev/null; do
    [ "$SECONDS" -lt "$shutdown_deadline" ] || fail "the appliance did not power off after an ACPI shutdown request"
    sleep 2
done
QEMU_PID=""
echo "PASS ($FIRMWARE): appliance booted, grew its root filesystem and powered off cleanly"
