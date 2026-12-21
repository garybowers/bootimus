#!/bin/bash
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

FIRMWARE="${1:-}"
SOURCE="${2:-}"
if [ -z "$FIRMWARE" ] || [ -z "$SOURCE" ]; then
    echo "Usage: $0 uefi|bios <image.img|image.qcow2|image.vmdk>"
    exit 2
fi

ARCH="${ARCH:-amd64}"
DISK_SIZE="${DISK_SIZE:-8G}"
MIN_ROOT_BYTES="${MIN_ROOT_BYTES:-6442450944}"
RESIZED_DISK_SIZE="${RESIZED_DISK_SIZE:-12G}"
MIN_RESIZED_ROOT_BYTES="${MIN_RESIZED_ROOT_BYTES:-10737418240}"
BOOT_TIMEOUT="${BOOT_TIMEOUT:-600}"
ADMIN_PORT="${ADMIN_PORT:-18081}"
HTTP_PORT="${HTTP_PORT:-18080}"
GUEST_ADDRESS="${GUEST_ADDRESS:-10.0.2.15}"
RUN_DIR="${RUN_DIR:-$HERE/build/boot-test-$ARCH-$FIRMWARE}"

case "$SOURCE" in
    *.img) SOURCE_FORMAT=raw ;;
    *.qcow2) SOURCE_FORMAT=qcow2 ;;
    *.vmdk) SOURCE_FORMAT=vmdk ;;
    *) echo "Unknown image format: $SOURCE"; exit 2 ;;
esac

rm -rf "$RUN_DIR"
mkdir -p "$RUN_DIR"
MONITOR="$RUN_DIR/monitor.sock"
DISK="$RUN_DIR/disk.qcow2"

find_firmware() {
    local pair
    for pair in "$@"; do
        if [ -f "${pair%%:*}" ] && [ -f "${pair##*:}" ]; then
            FIRMWARE_CODE="${pair%%:*}"
            cp "${pair##*:}" "$RUN_DIR/firmware-vars.fd"
            return 0
        fi
    done
    echo "No UEFI firmware found among: $*"
    exit 1
}

QEMU_ARGS=(-m 1536 -smp 2 -display none -no-reboot
    -monitor "unix:$MONITOR,server,nowait"
    -netdev "user,id=n0,hostfwd=tcp:127.0.0.1:$ADMIN_PORT-:8081,hostfwd=tcp:127.0.0.1:$HTTP_PORT-:8080")

case "$ARCH:$FIRMWARE" in
    amd64:uefi)
        QEMU=qemu-system-x86_64
        find_firmware \
            /usr/share/OVMF/OVMF_CODE_4M.fd:/usr/share/OVMF/OVMF_VARS_4M.fd \
            /usr/share/OVMF/OVMF_CODE.fd:/usr/share/OVMF/OVMF_VARS.fd \
            /usr/share/edk2-ovmf/x64/OVMF_CODE.4m.fd:/usr/share/edk2-ovmf/x64/OVMF_VARS.4m.fd \
            /usr/share/edk2/x64/OVMF_CODE.4m.fd:/usr/share/edk2/x64/OVMF_VARS.4m.fd \
            /usr/share/edk2/ovmf/OVMF_CODE.fd:/usr/share/edk2/ovmf/OVMF_VARS.fd
        QEMU_ARGS+=(-machine q35
            -drive "if=pflash,format=raw,readonly=on,file=$FIRMWARE_CODE"
            -drive "if=pflash,format=raw,file=$RUN_DIR/firmware-vars.fd"
            -drive "file=$DISK,format=qcow2,if=virtio"
            -device "virtio-net-pci,netdev=n0,id=nic0")
        ;;
    amd64:bios)
        QEMU=qemu-system-x86_64
        QEMU_ARGS+=(-machine pc
            -drive "file=$DISK,format=qcow2,if=ide"
            -device "e1000,netdev=n0,id=nic0")
        ;;
    arm64:uefi)
        QEMU=qemu-system-aarch64
        find_firmware \
            /usr/share/AAVMF/AAVMF_CODE.fd:/usr/share/AAVMF/AAVMF_VARS.fd \
            /usr/share/edk2/aarch64/QEMU_EFI-silent-pflash.raw:/usr/share/edk2/aarch64/vars-template-pflash.raw \
            /usr/share/edk2/aarch64/QEMU_CODE.fd:/usr/share/edk2/aarch64/QEMU_VARS.fd
        QEMU_ARGS+=(-machine virt
            -drive "if=pflash,format=raw,readonly=on,file=$FIRMWARE_CODE"
            -drive "if=pflash,format=raw,file=$RUN_DIR/firmware-vars.fd"
            -drive "file=$DISK,format=qcow2,if=virtio"
            -device "virtio-net-pci,netdev=n0,id=nic0,romfile=")
        ;;
    *)
        echo "Unsupported combination: $ARCH with $FIRMWARE firmware"
        exit 2
        ;;
esac

if [ -w /dev/kvm ]; then
    QEMU_ARGS+=(-accel kvm -cpu host)
else
    echo "KVM is not available; falling back to TCG, which is much slower"
    QEMU_ARGS+=(-accel tcg)
    [ "$ARCH" = "arm64" ] && QEMU_ARGS+=(-cpu max)
fi

QEMU_PID=""
SERIAL_LOG=""
finish() {
    if [ -n "$QEMU_PID" ] && kill -0 "$QEMU_PID" 2>/dev/null; then
        kill "$QEMU_PID" 2>/dev/null || true
        wait "$QEMU_PID" 2>/dev/null || true
    fi
}
trap finish EXIT

fail() {
    echo "FAIL ($ARCH $FIRMWARE): $*"
    if [ -n "$SERIAL_LOG" ]; then
        echo "---- last 80 lines of $SERIAL_LOG ----"
        tail -n 80 "$SERIAL_LOG" 2>/dev/null | tr -d '\r' || true
    fi
    exit 1
}

boot() {
    SERIAL_LOG="$RUN_DIR/serial-$1.log"
    echo "Boot $1: $SOURCE ($SOURCE_FORMAT) under $ARCH $FIRMWARE with a $(qemu-img info --output=json "$DISK" | jq -r '."virtual-size"') byte disk"
    "$QEMU" "${QEMU_ARGS[@]}" -serial "file:$SERIAL_LOG" &
    QEMU_PID=$!
    BOOT_STARTED=$SECONDS
    DEADLINE=$((SECONDS + BOOT_TIMEOUT))
    until curl -sf -o /dev/null "http://127.0.0.1:$ADMIN_PORT/"; do
        kill -0 "$QEMU_PID" 2>/dev/null || fail "QEMU exited before the admin UI answered"
        [ "$SECONDS" -lt "$DEADLINE" ] || fail "admin UI did not answer within ${BOOT_TIMEOUT}s"
        sleep 3
    done
    echo "Admin UI answered after $((SECONDS - BOOT_STARTED))s"
}

wait_for_banner_password() {
    BANNER_PASSWORD=""
    until [ -n "$BANNER_PASSWORD" ]; do
        BANNER_PASSWORD=$(tr -d '\r' < "$SERIAL_LOG" | sed -n 's/.*Initial admin password: \([^ ]*\) .*/\1/p' | head -n 1)
        [ -n "$BANNER_PASSWORD" ] && break
        [ "$SECONDS" -lt "$DEADLINE" ] || fail "the console banner never showed the initial admin password"
        sleep 2
    done
    echo "Console banner showed the initial admin password"
}

check() {
    local min_root_bytes="$1" login token info root_bytes menu

    login=$(jq -n --arg p "$PASSWORD" '{username: "admin", password: $p}')
    token=$(curl -sf -H 'Content-Type: application/json' -d "$login" "http://127.0.0.1:$ADMIN_PORT/api/login" | jq -r '.data.token // empty') \
        || fail "logging in with the banner password failed"
    [ -n "$token" ] || fail "login returned no token"
    echo "Logged in as admin with the banner password"

    info=$(curl -sf -H "Authorization: Bearer $token" "http://127.0.0.1:$ADMIN_PORT/api/server-info") \
        || fail "GET /api/server-info failed"
    echo "$info" | jq -c '.data.configuration'

    root_bytes=$(echo "$info" | jq -r '[.data.system_stats.disk[]? | select(.path == "/") | .total][0] // 0')
    [ "$root_bytes" -ge "$min_root_bytes" ] \
        || fail "root filesystem is $root_bytes bytes, expected at least $min_root_bytes"
    echo "Root filesystem is $root_bytes bytes"

    echo "$info" | jq -e '.data.configuration.proxy_dhcp | startswith("Enabled")' >/dev/null \
        || fail "proxyDHCP is not enabled"
    echo "$info" | jq -e '.data.configuration.windows_smb | startswith("Enabled")' >/dev/null \
        || fail "the Windows SMB server is not running"
    echo "$info" | jq -e '.data.configuration.windows_smb_patcher == "Available"' >/dev/null \
        || fail "wimlib-imagex is missing"

    menu=$(curl -sf "http://127.0.0.1:$HTTP_PORT/menu.ipxe") || fail "PXE HTTP port did not serve menu.ipxe"
    case "$menu" in
        "#!ipxe"*) echo "PXE HTTP port served an iPXE menu" ;;
        *) fail "menu.ipxe did not start with #!ipxe" ;;
    esac
}

monitor() {
    python3 -c 'import socket, sys, time; s = socket.socket(socket.AF_UNIX); s.connect(sys.argv[1]); s.sendall(("\n".join(sys.argv[2:]) + "\n").encode()); time.sleep(1)' "$MONITOR" "$@" \
        || fail "could not reach the QEMU monitor"
}

boot_with_late_network() {
    local autoexec=""
    SERIAL_LOG="$RUN_DIR/serial-$1.log"
    echo "Boot $1: $SOURCE ($SOURCE_FORMAT) under $ARCH $FIRMWARE with the network link down until the service has started"
    "$QEMU" "${QEMU_ARGS[@]}" -S -serial "file:$SERIAL_LOG" &
    QEMU_PID=$!
    BOOT_STARTED=$SECONDS
    DEADLINE=$((SECONDS + BOOT_TIMEOUT))
    until [ -S "$MONITOR" ]; do
        kill -0 "$QEMU_PID" 2>/dev/null || fail "QEMU exited before its monitor was ready"
        [ "$SECONDS" -lt "$DEADLINE" ] || fail "the QEMU monitor did not appear"
        sleep 1
    done
    monitor "set_link nic0 off" "cont"

    until tr -d '\r' < "$SERIAL_LOG" 2>/dev/null | grep -q "no-ipv4-address"; do
        kill -0 "$QEMU_PID" 2>/dev/null || fail "QEMU exited before the service started without an address"
        [ "$SECONDS" -lt "$DEADLINE" ] || fail "the console banner never reported a missing IPv4 address"
        sleep 3
    done
    echo "Service started without an IPv4 address after $((SECONDS - BOOT_STARTED))s; bringing the link up"
    monitor "set_link nic0 on"

    until autoexec=$(curl -sf "http://127.0.0.1:$HTTP_PORT/autoexec.ipxe") && [[ "$autoexec" == *"http://$GUEST_ADDRESS:"* ]]; do
        kill -0 "$QEMU_PID" 2>/dev/null || fail "QEMU exited before the service picked up its address"
        if [ "$SECONDS" -ge "$DEADLINE" ]; then
            echo "$autoexec" | head -n 5
            fail "PXE clients were not sent to $GUEST_ADDRESS after the appliance got its address"
        fi
        sleep 3
    done
    [[ "$autoexec" != *"127.0.0.1"* ]] || fail "autoexec.ipxe still sends PXE clients to 127.0.0.1"
    echo "PXE clients are sent to $GUEST_ADDRESS $((SECONDS - BOOT_STARTED))s after power-on"
}

power_off() {
    echo "Requesting an ACPI shutdown"
    monitor "system_powerdown"
    local deadline=$((SECONDS + 120))
    while kill -0 "$QEMU_PID" 2>/dev/null; do
        [ "$SECONDS" -lt "$deadline" ] || fail "the appliance did not power off after an ACPI shutdown request"
        sleep 2
    done
    wait "$QEMU_PID" 2>/dev/null || true
    QEMU_PID=""
    echo "Powered off cleanly"
}

qemu-img create -q -f qcow2 -F "$SOURCE_FORMAT" -b "$(realpath "$SOURCE")" "$DISK" "$DISK_SIZE"

boot 1
wait_for_banner_password
PASSWORD="$BANNER_PASSWORD"
check "$MIN_ROOT_BYTES"
power_off

qemu-img resize -q "$DISK" "$RESIZED_DISK_SIZE"

boot 2
wait_for_banner_password
[ "$BANNER_PASSWORD" = "$PASSWORD" ] || fail "the banner showed a different password on the second boot"
check "$MIN_RESIZED_ROOT_BYTES"
power_off

if [ "${LATE_NETWORK:-0}" = "1" ]; then
    boot_with_late_network 3
    power_off
fi

echo "PASS ($ARCH $FIRMWARE): booted, grew into the $DISK_SIZE disk, grew again after it was enlarged to $RESIZED_DISK_SIZE, and powered off cleanly"
