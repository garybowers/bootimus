#!/bin/sh
set -eu

SERIAL_TTY="${SERIAL_TTY:-ttyS0}"

echo "bootimus" > /etc/hostname
printf '127.0.0.1\tbootimus localhost\n::1\t\tbootimus localhost\n' > /etc/hosts

rc-update add devfs sysinit
rc-update add dmesg sysinit
rc-update add mdev sysinit
rc-update add hwdrivers sysinit

rc-update add root boot
rc-update add localmount boot
rc-update add hwclock boot
rc-update add modules boot
rc-update add sysctl boot
rc-update add hostname boot
rc-update add bootmisc boot
rc-update add syslog boot
rc-update add seedrng boot
rc-update add networking boot

rc-update add acpid default
rc-update add ntpd default
rc-update add sshd default
rc-update add bootimus-firstboot default
rc-update add bootimus default
rc-update add local default

rc-update add killprocs shutdown
rc-update add savecache shutdown
rc-update add mount-ro shutdown

if ! grep -q "^$SERIAL_TTY::" /etc/inittab; then
	echo "$SERIAL_TTY::respawn:/sbin/getty -L 115200 $SERIAL_TTY vt100" >> /etc/inittab
fi
grep -qx "$SERIAL_TTY" /etc/securetty 2>/dev/null || echo "$SERIAL_TTY" >> /etc/securetty

: > /etc/motd
mkdir -p /var/lib/bootimus/isos
passwd -d root >/dev/null
