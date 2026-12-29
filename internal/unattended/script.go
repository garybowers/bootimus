package unattended

import (
	"fmt"
	"strings"

	"bootimus/internal/mirror"
	"bootimus/internal/models"
)

const smallestDiskSectors = 8 << 30 / 512

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func (m Machine) reporter() string {
	return "callback=" + shellQuote(m.CallbackURL) + `
report() {
	message=$(printf '%s' "$2" | tr -c 'A-Za-z0-9._/-' ' ' | sed 's/  */%20/g')
	url="$callback&status=$1&message=$message"
	for attempt in 1 2 3 4 5; do
		if command -v curl >/dev/null 2>&1; then
			curl -fsS -m 30 "$url" >/dev/null 2>&1 && return 0
		else
			wget -q -O /dev/null "$url" >/dev/null 2>&1 && return 0
		fi
		sleep 3
	done
	return 0
}
stop() {
	echo "Bootimus: $1" >&2
	echo "Bootimus: $1" >/dev/console 2>/dev/null || true
	report failed "$1"
	exit 1
}
`
}

func (m Machine) diskScript() string {
	choice, disk := m.disk()
	var out strings.Builder
	out.WriteString("#!/bin/sh\n" + m.reporter())
	if choice == models.InstallDiskNamed {
		fmt.Fprintf(&out, `wanted=%s
for attempt in 1 2 3 4 5 6 7 8 9 10; do
	[ -b "$wanted" ] && break
	sleep 1
done
[ -b "$wanted" ] || stop "Nothing was erased. This machine has no disk called $wanted"
readlink -f "$wanted" >/tmp/bootimus-disk
`, shellQuote(disk))
		return out.String()
	}
	fmt.Fprintf(&out, `find_disks() {
	found=""
	for entry in /sys/block/*; do
		name=${entry##*/}
		case "$name" in
			nvme*c*n*|*boot[0-9]*|*rpmb*) continue ;;
			sd*|hd*|vd*|xvd*|nvme*n*|mmcblk*) ;;
			*) continue ;;
		esac
		[ "$(cat "$entry/removable" 2>/dev/null)" = 1 ] && continue
		case "$(readlink -f "$entry")" in */usb*) continue ;; esac
		[ "$(cat "$entry/size" 2>/dev/null || echo 0)" -ge %d ] || continue
		found="$found /dev/$name"
	done
}
for attempt in 1 2 3 4 5 6 7 8 9 10; do
	find_disks
	[ -n "$found" ] && break
	sleep 1
done
set -- $found
[ $# -gt 0 ] || stop "Nothing was erased. No internal disk of 8 GB or more was found"
`, smallestDiskSectors)
	if choice == models.InstallDiskOnly {
		out.WriteString(`[ $# -eq 1 ] || stop "Nothing was erased. This machine has more than one disk, so choose one:$found"
`)
	}
	out.WriteString("echo \"$1\" >/tmp/bootimus-disk\n")
	return out.String()
}

func (m Machine) finishScript() string {
	obtain := fmt.Sprintf(`if command -v curl >/dev/null 2>&1; then
	curl -fsS --retry 5 %[1]s -o "$script"
else
	wget -q -O "$script" %[1]s
fi`, shellQuote(m.DocumentURL+DocumentFinal))
	if m.Standalone {
		obtain = "cp /tmp/bootimus-" + DocumentFinal + ` "$script"`
	}
	return "#!/bin/sh\n" + m.reporter() + fmt.Sprintf(`target=$1
shift
script="$target/root/bootimus-final.sh"
rm -f "$target/root/bootimus-result"
%s || { report failed "The system was installed, but its accounts could not be set up"; exit 0; }
chmod 700 "$script"
"$@" /bin/sh /root/bootimus-final.sh
code=$?
result=$(cat "$target/root/bootimus-result" 2>/dev/null)
rm -f "$script" "$target/root/bootimus-result"
if [ "$code" -eq 0 ]; then
	report completed ""
else
	report failed "${result:-The system was installed, but setting it up afterwards failed}"
fi
exit 0
`, obtain)
}

func (m Machine) finalScript() string {
	var out strings.Builder
	out.WriteString(`#!/bin/sh
umask 022
touch /var/log/bootimus-install.log
chmod 600 /var/log/bootimus-install.log
exec >>/var/log/bootimus-install.log 2>&1
stop() {
	echo "$1"
	echo "$1" >/root/bootimus-result
	exit 1
}
admins=""
for group in sudo wheel; do
	getent group $group >/dev/null && admins=$group && break
done
[ -n "$admins" ] || { groupadd -r wheel; admins=wheel; }
mkdir -p /etc/sudoers.d
echo "%$admins ALL=(ALL:ALL) ALL" >/etc/sudoers.d/10-bootimus-admins
chmod 440 /etc/sudoers.d/10-bootimus-admins
add_account() {
	id "$1" >/dev/null 2>&1 || useradd -m -s /bin/bash "$1" || stop "The account $1 could not be created"
	usermod -c "$2" -p "$3" "$1" || stop "The account $1 could not be set up"
	home=$(getent passwd "$1" | cut -d: -f6)
}
add_keys() {
	mkdir -p "$home/.ssh"
	cat >"$home/.ssh/authorized_keys"
	chmod 700 "$home/.ssh"
	chmod 600 "$home/.ssh/authorized_keys"
	chown -R "$1:$(id -gn "$1")" "$home/.ssh"
}
`)
	fmt.Fprintf(&out, `echo %[1]s >/etc/hostname
sed -i '/^127\.0\.1\.1[[:space:]]/d' /etc/hosts
echo "127.0.1.1 %[1]s" >>/etc/hosts
zone=%[2]s
if [ -f "/usr/share/zoneinfo/$zone" ]; then
	ln -sfn "../usr/share/zoneinfo/$zone" /etc/localtime
	[ ! -e /etc/timezone ] || echo "$zone" >/etc/timezone
fi
`, m.Hostname, shellQuote(m.Setup.Timezone))
	for i, account := range m.Setup.Accounts {
		hash := account.PasswordHash
		if hash == "" {
			hash = "*"
		}
		name := shellQuote(account.Username)
		fmt.Fprintf(&out, "add_account %s %s %s\n", name, shellQuote(account.FullName), shellQuote(hash))
		if len(account.SSHKeys) > 0 {
			fmt.Fprintf(&out, "printf '%%s\\n' %s | add_keys %s\n", quoteAll(account.SSHKeys), name)
		}
		if !account.Admin {
			continue
		}
		fmt.Fprintf(&out, "usermod -aG \"$admins\" %s\n", name)
		if account.PasswordHash == "" {
			fmt.Fprintf(&out, "echo %s >/etc/sudoers.d/20-bootimus-account-%d\nchmod 440 /etc/sudoers.d/20-bootimus-account-%d\n",
				shellQuote(account.Username+" ALL=(ALL:ALL) NOPASSWD: ALL"), i+1, i+1)
		}
	}
	if m.wantsSSH() {
		out.WriteString("systemctl enable ssh.service || systemctl enable sshd.service || stop \"The SSH server could not be switched on\"\n")
	}
	out.WriteString(m.repositoryScript())
	out.WriteString(m.packageScript())
	out.WriteString("command -v restorecon >/dev/null && restorecon -RF /home /etc/sudoers.d /etc/yum.repos.d\n")
	if m.Setup.Commands != "" {
		delimiter := "BOOTIMUS_END_OF_COMMANDS"
		for strings.Contains(m.Setup.Commands, delimiter) {
			delimiter += "_"
		}
		fmt.Fprintf(&out, `install -m 700 /dev/null /root/bootimus-commands.sh
cat >/root/bootimus-commands.sh <<'%s'
%s
%s
cd /root
case "$(head -c 2 /root/bootimus-commands.sh)" in
	'#!') /root/bootimus-commands.sh ;;
	*) /bin/sh -e /root/bootimus-commands.sh ;;
esac
code=$?
rm -f /root/bootimus-commands.sh
[ $code -eq 0 ] || stop "The system was installed, but the final commands failed with code $code. See /var/log/bootimus-install.log on the machine"
`, delimiter, strings.TrimRight(m.Setup.Commands, "\n"), delimiter)
	}
	out.WriteString("exit 0\n")
	return out.String()
}

func quoteAll(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = shellQuote(value)
	}
	return strings.Join(quoted, " ")
}

func (m Machine) packageScript() string {
	if len(m.Setup.Packages) == 0 {
		return ""
	}
	names := quoteAll(m.Setup.Packages)
	failed := ` || stop "The system was installed, but some packages were not. See /var/log/bootimus-install.log on the machine"` + "\n"
	switch AnswerType(m.Distro) {
	case "autoinstall", "preseed":
		return "export DEBIAN_FRONTEND=noninteractive\napt-get update\napt-get install -y " + names + failed
	case "kickstart":
		return "dnf install -y " + names + failed
	}
	return "pacman -S --noconfirm --needed " + names + failed
}

func (m Machine) repositoryScript() string {
	if m.Mirror == nil || m.Mirror.Format == mirror.FormatPacman {
		return ""
	}
	files := mirror.ClientConfig(m.Mirror, m.Setup.MirrorChannel, m.ServerURL, m.Held...)
	var out strings.Builder
	if m.Mirror.Format == mirror.FormatAPT {
		files = files[1:]
	} else {
		out.WriteString("for file in /etc/yum.repos.d/*.repo; do sed -i 's/^enabled=1/enabled=0/' \"$file\"; done\n")
	}
	for _, file := range files {
		fmt.Fprintf(&out, "printf '%%s' %s >%s\nchmod 644 %s\n", shellQuote(file.Content), shellQuote(file.Path), shellQuote(file.Path))
	}
	return out.String()
}
