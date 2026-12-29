package unattended

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"bootimus/internal/mirror"
	"bootimus/internal/models"

	yaml "go.yaml.in/yaml/v3"
)

const diskPlaceholder = "BOOTIMUS_DISK"

func (m Machine) fetch(document string) string {
	return "curl -fsS --retry 5 " + shellQuote(m.DocumentURL+document) + " -o /tmp/bootimus-" + document
}

func (m Machine) place(document string) string {
	if !m.Standalone {
		return m.fetch(document)
	}
	if document == DocumentFinish {
		return embed(DocumentFinal, m.finalScript()) + "\n" + embed(document, m.finishScript())
	}
	return embed(document, m.diskScript())
}

func (m Machine) next() string {
	if m.Standalone {
		return "\n"
	}
	return " && "
}

func embed(document, content string) string {
	delimiter := "END_OF_" + strings.ToUpper(strings.ReplaceAll(document, ".", "_"))
	for strings.Contains(content, delimiter) {
		delimiter += "_"
	}
	return "cat >/tmp/bootimus-" + document + " <<'" + delimiter + "'\n" + content + delimiter
}

func (m Machine) checkMirror(formats ...string) error {
	if m.Mirror == nil {
		return nil
	}
	for _, format := range formats {
		if m.Mirror.Format == format {
			return nil
		}
	}
	return fmt.Errorf("the package mirror %s is not for %s", m.Mirror.Name, m.Distro)
}

func ubuntuAnswer(m Machine) (string, error) {
	if err := m.checkMirror(mirror.FormatAPT); err != nil {
		return "", err
	}
	type list = []any
	type dict = map[string]any
	layout := dict{"name": "direct", "match": dict{"path": diskPlaceholder}}
	if m.Setup.Layout == models.InstallLayoutLVM {
		layout["name"], layout["sizing-policy"] = "lvm", "all"
	}
	install := dict{
		"version":           1,
		"refresh-installer": dict{"update": false},
		"locale":            m.locale(),
		"keyboard":          dict{"layout": m.Setup.Keyboard},
		"timezone":          m.Setup.Timezone,
		"ssh":               dict{"install-server": m.wantsSSH()},
		"storage":           dict{"layout": layout},
		"user-data":         dict{"hostname": m.Hostname, "users": list{}},
		"shutdown":          "reboot",
		"early-commands": list{
			m.place(DocumentDisk) + m.next() + "sh /tmp/bootimus-" + DocumentDisk +
				" && sed -i \"s|" + diskPlaceholder + "|$(cat /tmp/bootimus-disk)|\" /autoinstall.yaml",
		},
		"late-commands": list{
			m.place(DocumentFinish) + m.next() + "sh /tmp/bootimus-" + DocumentFinish + " /target curtin in-target --target=/target --",
		},
		"error-commands": list{
			"curl -fsS --retry 5 " + shellQuote(m.CallbackURL+"&status=failed&message=The%20Ubuntu%20installer%20stopped%20with%20an%20error"),
		},
	}
	if base := m.mirrorBase(); base != "" {
		install["apt"] = dict{
			"geoip":            false,
			"mirror-selection": dict{"primary": list{dict{"uri": base}}},
			"security":         list{dict{"arches": list{"default"}, "uri": base}},
		}
	}
	var out bytes.Buffer
	out.WriteString("#cloud-config\n")
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(dict{"autoinstall": install}); err != nil {
		return "", err
	}
	return out.String(), encoder.Close()
}

func debianAnswer(m Machine) (string, error) {
	if err := m.checkMirror(mirror.FormatAPT); err != nil {
		return "", err
	}
	host, directory, protocol := "deb.debian.org", "/debian", "http"
	if base := m.mirrorBase(); base != "" {
		host, directory, _ = strings.Cut(strings.TrimPrefix(base, "http://"), "/")
		directory = "/" + directory
	}
	method := "regular"
	if m.Setup.Layout == models.InstallLayoutLVM {
		method = "lvm"
	}
	get := func(document string) string {
		if m.Standalone {
			return extractCommand(document)
		}
		return "wget -q -O /tmp/bootimus-" + document + " " + shellQuote(m.DocumentURL+document)
	}
	finish := get(DocumentFinish)
	if m.Standalone {
		finish = get(DocumentFinal) + " && " + finish
	}
	include := "sudo curl"
	if m.wantsSSH() {
		include += " openssh-server"
	}
	lines := []string{
		"d-i debian-installer/locale string " + m.locale(),
		"d-i keyboard-configuration/xkb-keymap select " + m.Setup.Keyboard,
		"d-i netcfg/choose_interface select auto",
		"d-i netcfg/hostname string " + m.Hostname,
		"d-i netcfg/get_hostname string " + m.Hostname,
		"d-i netcfg/get_domain string",
		"d-i hw-detect/load_firmware boolean true",
		"d-i mirror/country string manual",
		"d-i mirror/protocol string " + protocol,
		"d-i mirror/http/hostname string " + host,
		"d-i mirror/http/directory string " + directory,
		"d-i mirror/http/proxy string",
	}
	if m.Mirror != nil {
		lines = append(lines, "d-i apt-setup/services-select multiselect")
	}
	lines = append(lines,
		"d-i passwd/root-login boolean true",
		"d-i passwd/root-password-crypted password *",
		"d-i passwd/make-user boolean false",
		"d-i clock-setup/utc boolean true",
		"d-i clock-setup/ntp boolean true",
		"d-i time/zone string "+m.Setup.Timezone,
		"d-i partman/early_command string "+get(DocumentDisk)+" && sh /tmp/bootimus-"+DocumentDisk+
			" && debconf-set partman-auto/disk \"$(cat /tmp/bootimus-disk)\" && debconf-set grub-installer/bootdev \"$(cat /tmp/bootimus-disk)\"",
		"d-i partman-auto/method string "+method,
		"d-i partman-auto/choose_recipe select atomic",
		"d-i partman-auto-lvm/guided_size string max",
		"d-i partman-lvm/device_remove_lvm boolean true",
		"d-i partman-md/device_remove_md boolean true",
		"d-i partman-lvm/confirm boolean true",
		"d-i partman-lvm/confirm_nooverwrite boolean true",
		"d-i partman-partitioning/confirm_write_new_label boolean true",
		"d-i partman/choose_partition select finish",
		"d-i partman/confirm boolean true",
		"d-i partman/confirm_nooverwrite boolean true",
		"d-i partman-efi/non_efi_system boolean true",
		"d-i apt-setup/cdrom/set-first boolean false",
		"tasksel tasksel/first multiselect standard",
		"d-i pkgsel/include string "+include,
		"d-i pkgsel/upgrade select full-upgrade",
		"popularity-contest popularity-contest/participate boolean false",
		"d-i grub-installer/only_debian boolean true",
		"d-i grub-installer/with_other_os boolean true",
		"d-i preseed/late_command string "+finish+" && sh /tmp/bootimus-"+DocumentFinish+" /target in-target",
		"d-i finish-install/reboot_in_progress note",
	)
	if m.Standalone {
		lines = append(lines, "")
		lines = append(lines, commented(DocumentDisk, m.diskScript())...)
		lines = append(lines, commented(DocumentFinish, m.finishScript())...)
		lines = append(lines, commented(DocumentFinal, m.finalScript())...)
	}
	return strings.Join(lines, "\n") + "\n", nil
}

func extractCommand(document string) string {
	return "wget -q -O /tmp/bootimus-answers \"$(debconf-get preseed/url)\" && sed -n 's/^#" + document + "|//p' /tmp/bootimus-answers >/tmp/bootimus-" + document
}

func commented(document, content string) []string {
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	for i, line := range lines {
		lines[i] = "#" + document + "|" + line
	}
	return lines
}

func kickstartAnswer(m Machine) (string, error) {
	if !m.Media.HasInstaller {
		return "", errors.New("this image has no unattended installer; use the server, DVD or network install image instead of a live one, and extract its boot files")
	}
	if err := m.checkMirror(mirror.FormatRPM); err != nil {
		return "", err
	}
	sources, err := m.kickstartSources()
	if err != nil {
		return "", err
	}
	layout := m.Setup.Layout
	if layout == "" {
		layout = models.InstallLayoutPlain
	}
	lines := []string{
		"text",
		"lang " + m.locale(),
		"keyboard --xlayouts=" + m.Setup.Keyboard,
		"timezone " + m.Setup.Timezone + " --utc",
		"network --bootproto=dhcp --hostname=" + m.Hostname,
	}
	lines = append(lines, sources...)
	lines = append(lines,
		"rootpw --lock",
		"firstboot --disabled",
		"%include /tmp/bootimus-disk.ks",
		"bootloader",
		"autopart --nohome --type="+layout,
		"reboot",
		"",
		"%packages",
		"@core",
		"curl",
		"sudo",
	)
	if m.wantsSSH() {
		lines = append(lines, "openssh-server")
	}
	lines = append(lines,
		"%end",
		"",
		"%pre --erroronfail --interpreter=/bin/sh",
		m.place(DocumentDisk)+m.next()+"sh /tmp/bootimus-"+DocumentDisk+" || exit 1",
		"disk=$(cat /tmp/bootimus-disk)",
		"disk=${disk#/dev/}",
		"printf 'ignoredisk --only-use=%s\\nzerombr\\nclearpart --all --initlabel --drives=%s\\n' \"$disk\" \"$disk\" >/tmp/bootimus-disk.ks",
		"%end",
		"",
		"%post --nochroot --interpreter=/bin/sh",
		m.place(DocumentFinish)+m.next()+"sh /tmp/bootimus-"+DocumentFinish+" /mnt/sysimage chroot /mnt/sysimage",
		"%end",
		"",
		"%onerror --interpreter=/bin/sh",
		"curl -fsS --retry 5 "+shellQuote(m.CallbackURL+"&status=failed&message=The%20installer%20stopped%20with%20an%20error"),
		"%end",
	)
	return strings.Join(lines, "\n") + "\n", nil
}

func (m Machine) kickstartSources() ([]string, error) {
	if m.Mirror != nil {
		base := m.mirrorBase()
		var lines []string
		for i, repository := range m.Mirror.Repositories {
			address := base + "/" + strings.Trim(strings.NewReplacer("{arch}", "x86_64").Replace(repository), "/") + "/"
			if i == 0 {
				lines = append(lines, "url --url="+address)
				continue
			}
			lines = append(lines, fmt.Sprintf("repo --name=mirror-%d --baseurl=%s", i, address))
		}
		if len(lines) == 0 {
			return nil, fmt.Errorf("the package mirror %s has no repositories", m.Mirror.Name)
		}
		return lines, nil
	}
	if m.Media.HasPackages {
		return nil, nil
	}
	version := m.Media.Version
	if version == "" {
		return nil, errors.New("this image holds no packages and its version is not known; extract its boot files again, or choose a package mirror")
	}
	switch m.Distro {
	case "fedora":
		return []string{fmt.Sprintf("url --mirrorlist=https://mirrors.fedoraproject.org/mirrorlist?repo=fedora-%s&arch=x86_64", version)}, nil
	case "rocky":
		return []string{
			fmt.Sprintf("url --mirrorlist=https://mirrors.rockylinux.org/mirrorlist?arch=x86_64&repo=BaseOS-%s", version),
			fmt.Sprintf("repo --name=AppStream --mirrorlist=https://mirrors.rockylinux.org/mirrorlist?arch=x86_64&repo=AppStream-%s", version),
		}, nil
	case "alma":
		return []string{
			fmt.Sprintf("url --mirrorlist=https://mirrors.almalinux.org/mirrorlist/%s/baseos", version),
			fmt.Sprintf("repo --name=AppStream --mirrorlist=https://mirrors.almalinux.org/mirrorlist/%s/appstream", version),
		}, nil
	}
	major, _, _ := strings.Cut(version, ".")
	return []string{
		fmt.Sprintf("url --metalink=https://mirrors.centos.org/metalink?repo=centos-baseos-%s-stream&arch=x86_64", major),
		fmt.Sprintf("repo --name=AppStream --metalink=https://mirrors.centos.org/metalink?repo=centos-appstream-%s-stream&arch=x86_64", major),
	}, nil
}

func (m Machine) DropsBootParam(param string) bool {
	if AnswerType(m.Distro) != "kickstart" {
		return false
	}
	if strings.HasPrefix(param, "inst.repo=") {
		return m.Mirror != nil || !m.Media.HasPackages
	}
	return strings.HasPrefix(param, "root=live:") || param == "rd.live.image"
}

func archAnswer(m Machine) (string, error) {
	if err := m.checkMirror(mirror.FormatPacman); err != nil {
		return "", err
	}
	if m.Setup.Layout == models.InstallLayoutLVM {
		return "", errors.New("profiles cannot install Arch Linux on LVM; choose the standard disk layout")
	}
	mirrorlist := ""
	if m.Mirror != nil {
		mirrorlist = "printf '%s' " + shellQuote(mirror.ClientConfig(m.Mirror, m.Setup.MirrorChannel, m.ServerURL)[0].Content) + " >/etc/pacman.d/mirrorlist\n"
	}
	return "#!/bin/bash\n" + m.reporter() + fmt.Sprintf(`failed() { stop "The Arch Linux install stopped at: $step"; }
step="starting"
set -E
trap failed ERR
systemctl is-system-running --wait >/dev/null 2>&1 || true
timedatectl set-ntp true
%[1]sstep="choosing the disk"
%[2]s
sh /tmp/bootimus-%[3]s || exit 1
disk=$(cat /tmp/bootimus-disk)
part=$disk
case "$disk" in *[0-9]) part="${disk}p" ;; esac
step="partitioning $disk"
wipefs -af "$disk"
sfdisk --wipe always --wipe-partitions always "$disk" <<'PARTITIONS'
label: gpt
size=1MiB, type=21686148-6449-6E6F-744E-656564454649
size=1GiB, type=uefi
type=linux
PARTITIONS
udevadm settle
mkfs.fat -F 32 "${part}2"
mkfs.ext4 -F "${part}3"
mount "${part}3" /mnt
mount --mkdir -o umask=0077 "${part}2" /mnt/boot
step="installing packages"
pacstrap -K /mnt base linux linux-firmware grub efibootmgr sudo curl%[4]s
genfstab -U /mnt >>/mnt/etc/fstab
step="setting up the system"
arch-chroot /mnt ln -sf %[5]s /etc/localtime
arch-chroot /mnt hwclock --systohc || true
sed -i 's/^#\(en_US.UTF-8 \)/\1/; s/^#\(%[6]s \)/\1/' /mnt/etc/locale.gen
arch-chroot /mnt locale-gen
echo 'LANG=%[6]s' >/mnt/etc/locale.conf
echo 'KEYMAP=%[7]s' >/mnt/etc/vconsole.conf
echo '%[8]s' >/mnt/etc/hostname
printf '127.0.0.1 localhost\n::1 localhost\n127.0.1.1 %[8]s\n' >/mnt/etc/hosts
printf '[Match]\nType=ether\nKind=!*\n\n[Network]\nDHCP=yes\n' >/mnt/etc/systemd/network/20-wired.network
arch-chroot /mnt systemctl enable systemd-networkd systemd-resolved systemd-timesyncd
step="installing the boot loader"
if [ -d /sys/firmware/efi ]; then
	arch-chroot /mnt grub-install --target=x86_64-efi --efi-directory=/boot --bootloader-id=Arch
	arch-chroot /mnt grub-install --target=x86_64-efi --efi-directory=/boot --removable
else
	arch-chroot /mnt grub-install --target=i386-pc "$disk"
fi
arch-chroot /mnt grub-mkconfig -o /boot/grub/grub.cfg
step="setting up the accounts"
%[9]s
sh /tmp/bootimus-%[10]s /mnt arch-chroot /mnt
ln -sf ../run/systemd/resolve/stub-resolv.conf /mnt/etc/resolv.conf
trap - ERR
umount -R /mnt || true
reboot
`, mirrorlist, m.place(DocumentDisk), DocumentDisk, map[bool]string{true: " openssh"}[m.wantsSSH()],
		shellQuote("/usr/share/zoneinfo/"+m.Setup.Timezone), m.locale(), consoleKeymap(m.Setup.Keyboard), m.Hostname,
		m.place(DocumentFinish), DocumentFinish), nil
}
