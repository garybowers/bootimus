#!/bin/sh
set -eux

: "${ALPINE_BRANCH:?}"
: "${ALPINE_MIRROR:?}"
: "${ALPINE_ARCH:?}"
: "${IMAGE_BASE:?}"
: "${IMAGE_SIZE_BYTES:?}"
: "${SERIAL_TTY:?}"

apk add --no-cache alpine-keys dosfstools e2fsprogs parted qemu-img util-linux

ROOT=/mnt/rootfs
IMG="/out/$IMAGE_BASE.img"
QCOW2="/out/$IMAGE_BASE.qcow2"
VMDK="/out/$IMAGE_BASE.vmdk"
LOOP=""

cleanup() {
	set +e
	for d in dev/pts dev sys proc boot/efi ""; do
		mountpoint -q "$ROOT/$d" && umount -l "$ROOT/$d"
	done
	[ -n "$LOOP" ] && losetup -d "$LOOP"
}
trap cleanup EXIT

wait_for_partition() {
	part="$1"
	i=0
	while [ ! -b "$part" ] && [ "$i" -lt 20 ]; do
		sleep 0.5
		i=$((i + 1))
	done
	if [ ! -b "$part" ]; then
		sysname=$(basename "$part")
		[ -r "/sys/class/block/$sysname/dev" ]
		majmin=$(cat "/sys/class/block/$sysname/dev")
		mknod "$part" b "${majmin%%:*}" "${majmin##*:}"
	fi
}

rm -f "$IMG" "$QCOW2" "$VMDK"
truncate -s "$IMAGE_SIZE_BYTES" "$IMG"

parted -s "$IMG" mklabel gpt
parted -s "$IMG" mkpart bios 1MiB 2MiB
parted -s "$IMG" set 1 bios_grub on
parted -s "$IMG" mkpart ESP fat32 2MiB 258MiB
parted -s "$IMG" set 2 esp on
parted -s "$IMG" mkpart root ext4 258MiB 100%

LOOP=$(losetup -f --show -P "$IMG")
wait_for_partition "${LOOP}p2"
wait_for_partition "${LOOP}p3"

mkfs.vfat -F 32 -n BOOTIMUS "${LOOP}p2"
mkfs.ext4 -F -q -m 1 -L bootimus "${LOOP}p3"

ROOT_UUID=$(blkid -s UUID -o value "${LOOP}p3")
ESP_UUID=$(blkid -s UUID -o value "${LOOP}p2")

mkdir -p "$ROOT"
mount "${LOOP}p3" "$ROOT"
mkdir -p "$ROOT/boot/efi"
mount "${LOOP}p2" "$ROOT/boot/efi"

for d in proc sys dev dev/pts; do
	mkdir -p "$ROOT/$d"
	mount --bind "/$d" "$ROOT/$d"
done

mkdir -p "$ROOT/etc/apk/keys"
cp -L /usr/share/apk/keys/"$ALPINE_ARCH"/*.pub "$ROOT/etc/apk/keys/"
printf '%s\n' "$ALPINE_MIRROR/$ALPINE_BRANCH/main" "$ALPINE_MIRROR/$ALPINE_BRANCH/community" > "$ROOT/etc/apk/repositories"
echo "$ALPINE_ARCH" > "$ROOT/etc/apk/arch"
install -D -m 0644 /stage/etc/update-grub.conf "$ROOT/etc/update-grub.conf"

set -- alpine-base linux-lts mkinitfs ifupdown-ng \
	linux-firmware-rtl_nic linux-firmware-bnx2 linux-firmware-bnx2x linux-firmware-tigon \
	ca-certificates curl iproute2 openssh tzdata bash nano htop \
	dosfstools e2fsprogs e2fsprogs-extra cloud-utils-growpart sfdisk sgdisk partx \
	samba-server samba-common-tools wimlib libarchive-tools 7zip ipmitool \
	grub grub-efi
if [ "$ALPINE_ARCH" = "x86_64" ]; then
	set -- "$@" grub-bios
fi

apk --root "$ROOT" --initdb --arch "$ALPINE_ARCH" --no-cache add "$@"

(cd /stage && find . -mindepth 1 -type d) | while IFS= read -r dir; do
	[ -d "$ROOT/$dir" ] || install -d -m 0755 -o 0 -g 0 "$ROOT/$dir"
done
(cd /stage && find . -type f) | while IFS= read -r file; do
	mode=0644
	[ -x "/stage/$file" ] && mode=0755
	install -m "$mode" -o 0 -g 0 "/stage/$file" "$ROOT/$file"
done
(cd /stage && find . -mindepth 1) | while IFS= read -r entry; do
	owner=$(stat -c %u:%g "$ROOT/$entry")
	if [ "$owner" != "0:0" ]; then
		echo "$entry is owned by $owner in the image, expected 0:0" >&2
		exit 1
	fi
done
if [ "$(stat -c %u:%g:%a "$ROOT")" != "0:0:755" ]; then
	echo "the image root directory is $(stat -c %u:%g:%a "$ROOT"), expected 0:0:755" >&2
	exit 1
fi

cat > "$ROOT/etc/fstab" <<FSTAB
UUID=$ROOT_UUID	/	ext4	rw,relatime	0 1
UUID=$ESP_UUID	/boot/efi	vfat	rw,relatime,fmask=0077,dmask=0077	0 2
FSTAB

cp /setup.sh "$ROOT/setup.sh"
chmod +x "$ROOT/setup.sh"
chroot "$ROOT" env SERIAL_TTY="$SERIAL_TTY" /setup.sh
rm "$ROOT/setup.sh"

KERNEL_VERSION=$(ls "$ROOT/lib/modules/" | head -n 1)
chroot "$ROOT" mkinitfs "$KERNEL_VERSION"

mkdir -p "$ROOT/boot/grub"
cat > "$ROOT/boot/grub/grub.cfg" <<CFG
set timeout=3
set default=0
insmod part_gpt
insmod ext2
if serial --unit=0 --speed=115200; then
	terminal_input console serial
	terminal_output console serial
fi
search --no-floppy --fs-uuid --set=root $ROOT_UUID

menuentry "Bootimus Appliance" {
	linux /boot/vmlinuz-lts root=UUID=$ROOT_UUID rootfstype=ext4 rw modules=sd-mod,usb-storage,ext4 console=tty0 console=$SERIAL_TTY,115200n8
	initrd /boot/initramfs-lts
}
CFG

if [ "$ALPINE_ARCH" = "x86_64" ]; then
	chroot "$ROOT" grub-install --target=x86_64-efi --efi-directory=/boot/efi --boot-directory=/boot --removable --no-nvram
	chroot "$ROOT" grub-install --target=i386-pc --boot-directory=/boot --modules="part_gpt ext2" "$LOOP"
else
	chroot "$ROOT" grub-install --target=arm64-efi --efi-directory=/boot/efi --boot-directory=/boot --removable --no-nvram
fi

rm -rf "$ROOT/var/cache/apk/"* "$ROOT/root/.ash_history"
: > "$ROOT/etc/resolv.conf"

sync
for d in dev/pts dev sys proc boot/efi; do
	umount "$ROOT/$d"
done
umount "$ROOT"
losetup -d "$LOOP"
LOOP=""
trap - EXIT

qemu-img convert -f raw -O qcow2 -c "$IMG" "$QCOW2"
qemu-img convert -f raw -O vmdk -o subformat=monolithicSparse,adapter_type=lsilogic "$IMG" "$VMDK"

if [ -n "${HOST_UID:-}" ]; then
	chown "$HOST_UID:${HOST_GID:-$HOST_UID}" "$IMG" "$QCOW2" "$VMDK"
fi

ls -l "$IMG" "$QCOW2" "$VMDK"
