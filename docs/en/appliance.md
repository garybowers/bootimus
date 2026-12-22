# Bootimus Appliance

A ready-to-run Alpine Linux image that boots straight into a working Bootimus server. Write it to a USB stick or attach it to a virtual machine, connect it to the network your clients are on, and they can PXE-boot from it without changes to your DHCP server.

## What's inside

- **Alpine Linux 3.24** with the `linux-lts` kernel and firmware for common Realtek and Broadcom wired network cards
- **Bootimus** using its built-in SQLite database, with proxyDHCP and the Windows SMB server switched on
- **Runtime tools Bootimus uses**: `smbd` (Samba) for Windows installs, `wimlib-imagex` for `boot.wim` patching and driver injection, `bsdtar` for ISO extraction fallback, `7z` for driver archives and `ipmitool` for BMC serial-over-LAN
- **OpenSSH server** for key-based remote administration
- **First-boot resize**: the root partition and filesystem grow to fill whatever disk the image is on

## Downloading a pre-built image

Each [GitHub release](https://github.com/garybowers/bootimus/releases) carries appliance images for amd64 and arm64. Pick the file for how you will run it:

| File | Use it for |
| --- | --- |
| `bootimus-appliance-<version>-<arch>.img.xz` | Writing to a USB stick or physical disk (compressed raw image) |
| `bootimus-appliance-<version>-<arch>.qcow2` | Proxmox VE, KVM/libvirt and other QEMU-based hypervisors |
| `bootimus-appliance-<version>-<arch>.vmdk` | VMware Workstation, VMware Fusion and VirtualBox |

The release's `SHA256SUMS` file covers the appliance images too: `sha256sum -c --ignore-missing SHA256SUMS`.

| Architecture | Firmware |
| --- | --- |
| amd64 | Legacy BIOS and UEFI |
| arm64 | UEFI only |

The appliance's own boot loader is not signed, so turn off Secure Boot on the machine or virtual machine that runs the appliance. This only affects the appliance itself: the clients it netboots can still use Secure Boot through the `secureboot-official` bootloader set (see the [Secure Boot guide](secure-boot.md)).

Every image is 2 GiB. It needs at least 1 GiB of RAM; 2 GiB is more comfortable when extracting large ISOs.

## Writing to a USB stick

Use a stick of at least 4 GB. Everything on it is erased, and on first boot the appliance takes over the whole stick for ISO storage.

[balenaEtcher](https://etcher.balena.io) writes the `.img.xz` directly. Rufus and other tools may need the `.img` extracted first (7-Zip on Windows, `xz -d` on Linux and macOS).

With `dd` on Linux, **check the target device carefully**; `dd` overwrites without asking:

```bash
lsblk
xz -dc bootimus-appliance-<version>-amd64.img.xz | sudo dd of=/dev/sdX bs=4M conv=fsync status=progress
```

Boot the target machine from the stick using its one-time boot menu, or move USB up its boot order. Turn off Secure Boot first.

## Running as a virtual machine

The virtual machine's network adapter must be **bridged** onto the network your PXE clients use. NAT and host-only networks do not carry the DHCP broadcasts that proxyDHCP answers.

Enlarge the virtual disk before the first boot (or at any later time) to make room for ISOs. The appliance grows its root filesystem into the new space at the next boot.

### Proxmox VE

Copy the `.qcow2` to the Proxmox host, then:

```bash
qm create 9000 --name bootimus --memory 2048 --cores 2 --ostype l26 \
  --net0 virtio,bridge=vmbr0 --scsihw virtio-scsi-pci --serial0 socket
qm disk import 9000 bootimus-appliance-<version>-amd64.qcow2 local-lvm
qm set 9000 --scsi0 local-lvm:vm-9000-disk-0 --boot order=scsi0
qm disk resize 9000 scsi0 64G
qm start 9000
```

Replace `9000`, `vmbr0` and `local-lvm` with a free VM ID, your LAN bridge and your storage. The default SeaBIOS firmware works. For UEFI, add `--bios ovmf` to `qm create` and run `qm set 9000 --efidisk0 local-lvm:1,efitype=4m,pre-enrolled-keys=0` after the `qm disk import` line, which keeps Secure Boot off. Adding the EFI disk only after the import leaves the imported image as `vm-9000-disk-0`, the name the next command expects. The console banner appears on the VGA console and on the serial console (`qm terminal 9000`).

### KVM with libvirt

```bash
sudo cp bootimus-appliance-<version>-amd64.qcow2 /var/lib/libvirt/images/bootimus.qcow2
sudo qemu-img resize /var/lib/libvirt/images/bootimus.qcow2 64G
sudo virt-install --name bootimus --memory 2048 --vcpus 2 --osinfo linux2022 --import \
  --disk /var/lib/libvirt/images/bootimus.qcow2,bus=virtio \
  --network bridge=br0,model=virtio \
  --graphics none --console pty,target_type=serial
```

`br0` must be a host bridge on the PXE network. Add `--boot uefi` to boot with OVMF instead of SeaBIOS.

### VMware Workstation and Fusion

The `.vmdk` is a monolithic sparse disk that VMware attaches as it is.

1. Create a new virtual machine with the custom wizard and choose to install the operating system later.
2. Guest operating system: **Linux**, version **Other Linux 6.x kernel 64-bit** (or the closest 64-bit Linux entry).
3. At the disk step choose **Use an existing virtual disk** and select the `.vmdk`. Keep the existing format if VMware offers to convert it.
4. Set the network adapter to **Bridged**.
5. Before the first boot, enlarge the disk under **Virtual Machine Settings → Hard Disk → Expand**.

BIOS and UEFI firmware both work for amd64. The arm64 image is UEFI-only.

### VirtualBox

1. Create a new virtual machine with type **Linux**, version **Other Linux (64-bit)**, and no hard disk.
2. Under **Settings → Storage**, add the `.vmdk` to the SATA controller.
3. Under **Settings → Network**, attach adapter 1 to **Bridged Adapter**.
4. Optionally tick **Settings → System → Enable EFI**; both firmware types work.

VirtualBox cannot resize VMDK disks. To give the appliance more space, clone the disk to VDI and resize that instead:

```bash
VBoxManage clonemedium disk bootimus-appliance-<version>-amd64.vmdk bootimus.vdi --format VDI
VBoxManage modifymedium disk bootimus.vdi --resize 65536
```

Then attach `bootimus.vdi` in place of the `.vmdk`.

## First boot

1. GRUB waits three seconds, then starts Alpine. Boot messages go to both the screen and the first serial port.
2. Alpine brings up `eth0` with DHCP.
3. The `bootimus-firstboot` service grows the root partition and filesystem into any unused space on the disk.
4. Bootimus starts. On its first start it creates the `admin` user with a random password; the appliance saves that password to `/var/lib/bootimus/admin-password.txt` (readable by root only).
5. The console shows a banner like this, on screen and on the serial console:

   ```
      ____              __  _
     / __ )____  ____  / /_(_)___ ___  __  _______
    / __  / __ \/ __ \/ __/ / __ `__ \/ / / / ___/
   / /_/ / /_/ / /_/ / /_/ / / / / / / /_/ (__  )
   \____/\____/\____/\__/_/_/ /_/ /_/\__,_/____/

     Appliance: bootimus 0.1.80
     Admin UI:  http://192.168.1.42:8081
     PXE HTTP:  http://192.168.1.42:8080
     TFTP:      192.168.1.42:69 (proxyDHCP on)
     SMB:       \\192.168.1.42\ (read-only guest share per image after Images -> Patch SMB)
     Storage:   57.1G free of 62.4G for ISOs

     Initial admin password: 3kT!x9...  (username: admin)
     Run bootimus-info --forget-password once you have saved it.
   ```

6. Open the admin UI from another machine on the network and sign in as `admin` with that password. Change it with **Reset Password** on the **Users** page.
7. Upload or scan ISOs. They are stored under `/var/lib/bootimus/isos` and served to PXE clients straight away.

The banner is regenerated at every boot and shown again after each console or SSH login (run `bootimus-info` to print it at any time). The password line appears for as long as `admin-password.txt` exists. Once you have stored the password somewhere safe, run `bootimus-info --forget-password`, which deletes the file and takes the line off the console banner straight away. If you delete the file by hand, the line stays on the pre-login screen until the next boot or service restart. The generated password is also recorded in `/var/log/bootimus.log`, which only root can read, so change it after your first sign-in. If you lose it, reset it from the console with `bootimus user set-password admin`.

## Signing in to the appliance

- **Console**: log in as `root`. There is no password on the local console (screen or serial port) until you set one with `passwd`. Anyone with physical or hypervisor console access therefore has root, as with most appliances.
- **SSH**: `sshd` runs on port 22 and only accepts key authentication for root. Add your public key to `/root/.ssh/authorized_keys` from the console first.

Login shells load `/etc/conf.d/bootimus`, so Bootimus CLI commands such as `bootimus user list` or `bootimus user set-password admin` work against the appliance's database without extra flags.

## Disk layout and resizing

The image uses a GPT partition table:

| Partition | Size | Contents |
| --- | --- | --- |
| 1 | 1 MiB | BIOS boot partition (GRUB for legacy BIOS) |
| 2 | 256 MiB | EFI system partition, FAT32, label `BOOTIMUS`, mounted at `/boot/efi` |
| 3 | Rest of the disk | ext4 root filesystem, label `bootimus`: Alpine plus `/var/lib/bootimus` |

At every boot `bootimus-firstboot` checks for unused space after partition 3. If there is any, it runs `growpart`, which also moves the backup GPT header to the new end of the disk, then grows the ext4 filesystem online with `resize2fs`. That covers both cases:

- **USB stick or disk larger than the image**: the whole device is used from the first boot.
- **Virtual disk enlarged later**: power off, enlarge the disk in the hypervisor and boot again. If the hypervisor can grow the disk while the VM is running, run `rc-service bootimus-firstboot restart` instead of rebooting.

The console log shows the resulting size (`Root filesystem size: ... MiB`), and the banner's **Storage** line shows the free space.

## Network

`/etc/network/interfaces` configures DHCP on `eth0`. For a static address, replace the `dhcp` stanza:

```
auto eth0
iface eth0 inet static
    address 192.168.1.10/24
    gateway 192.168.1.1
```

and put your DNS server in `/etc/resolv.conf`. Apply it with `rc-service networking restart && rc-service bootimus restart`.

At start-up the appliance tells Bootimus which address to advertise to PXE clients: the IPv4 address of the interface holding the default route, or the first interface with an address when there is no default route. Set `BOOTIMUS_SERVER_ADDR` or `BOOTIMUS_BIND_INTERFACE` in `/etc/conf.d/bootimus` to choose it yourself on machines with more than one network. If the appliance has no IPv4 address when Bootimus starts, for example because the cable was plugged in late or the DHCP server was slow to answer, Bootimus restarts by itself as soon as an address appears.

## Settings

`/etc/conf.d/bootimus` holds the Bootimus settings as environment variables. Each matches a `bootimus serve` flag (run `bootimus serve --help` for the full list):

| Variable | Appliance default | Purpose |
| --- | --- | --- |
| `BOOTIMUS_DATA_DIR` | `/var/lib/bootimus` | ISOs, boot files, SQLite database, Samba state |
| `BOOTIMUS_PROXY_DHCP_ENABLED` | `true` | Answer PXE requests next to your existing DHCP server |
| `BOOTIMUS_WINDOWS_SMB_ENABLED` | `true` | Run `smbd` for unattended Windows installs |
| `BOOTIMUS_HTTP_PORT` | `8080` | PXE HTTP port |
| `BOOTIMUS_ADMIN_PORT` | `8081` | Admin UI port |
| `BOOTIMUS_TFTP_PORT` | `69` | TFTP port |
| `BOOTIMUS_SERVER_ADDR` | detected | Address advertised to PXE clients |
| `BOOTIMUS_BIND_INTERFACE` | unset | Bind every listener to one interface |
| `BOOTIMUS_ADMIN_TLS_ENABLED` | unset | Serve the admin UI over HTTPS with a self-signed certificate |

Apply changes with `rc-service bootimus restart`. The service runs under `supervise-daemon`, which restarts Bootimus if it exits, and logs to `/var/log/bootimus.log` (moved to `bootimus.log.1` when the service starts and the log is over 10 MiB).

## Windows installs over SMB

Bootimus starts and manages its own `smbd`; there is no separate Samba service or `/etc/samba/smb.conf` to edit. Bootimus writes its configuration to `/var/lib/bootimus/smb/smb.conf` and adds one read-only guest share for each Windows image you prepare with **Patch SMB** in the image's properties on the **Images** page. Windows clients always connect on port 445. See [Images](images.md) and [Auto-install](auto-install.md) for the Windows workflow.

## Caveats

- **Wired networking only.** No Wi-Fi firmware is included, and PXE over Wi-Fi is not practical anyway.
- **proxyDHCP coexistence.** If something else on the network already advertises PXE boot files (dnsmasq, a Windows WDS server, another Bootimus), two proxies will compete. Set `BOOTIMUS_PROXY_DHCP_ENABLED=false` or turn off the other one.
- **The appliance is stateful.** ISOs, clients, settings and the database live on the appliance's disk. Use **Download Backup** in Settings regularly, especially when running from a USB stick.
- **Updating.** A new release does not update an existing appliance in place. Either copy the new `bootimus-linux-<arch>` binary from the release over `/usr/local/bin/bootimus` and run `rc-service bootimus restart`, or start a fresh image and restore a backup. `apk upgrade` updates the Alpine packages; kernel updates keep working because GRUB always loads `/boot/vmlinuz-lts` and `/boot/initramfs-lts`.

## Building the image yourself

Requirements on the build host:

- Linux with Docker able to run `--privileged` containers and loop devices
- Go (the version in `go.mod`) to compile Bootimus
- About 4 GB of free disk space

```bash
make appliance          # the host's architecture
make appliance-amd64
make appliance-arm64
```

Each build leaves three files in `appliance/build/`:

- `bootimus-appliance-<version>-<arch>.img` (raw disk image)
- `bootimus-appliance-<version>-<arch>.qcow2` (compressed qcow2)
- `bootimus-appliance-<version>-<arch>.vmdk` (monolithic sparse VMDK)

The build runs in a privileged `alpine` container. It installs packages from the Alpine mirror over HTTPS and verifies them against the Alpine signing keys; the host only needs Docker. Building for the other architecture needs `qemu-user-static` and `binfmt_misc` on the host, or build on a native machine. If `bootimus-linux-<arch>` already exists in the repository root (from `make binaries`), the build reuses it instead of compiling.

Settings for `appliance/build.sh`, passed as environment variables:

| Variable | Default | Purpose |
| --- | --- | --- |
| `IMAGE_SIZE_BYTES` | `2147483648` (2 GiB) | Size of the image; at least 1 GiB. The appliance grows to fill its disk anyway, so this rarely needs changing. |
| `ALPINE_BRANCH` | `v3.24` | Alpine release branch |
| `ALPINE_MIRROR` | `https://dl-cdn.alpinelinux.org/alpine` | Alpine mirror; must be `https://` |
| `VERSION` | contents of `VERSION` | Version embedded in the binary and the file names |

To try an amd64 image in QEMU, run `make test-appliance` (UEFI; add `APPLIANCE_FIRMWARE=bios` for SeaBIOS). It boots on a 16 GiB copy-on-write disk so the built image is left untouched, and forwards the admin UI to `http://localhost:18081`. `make test-appliance-boot` runs the headless check that CI runs on every change to the appliance: it boots the raw image under UEFI and the qcow2 under BIOS, each twice: first on an 8 GiB disk, then again after enlarging that disk to 12 GiB. Every boot signs in with the password from the console banner and checks that the root filesystem grew. CI also builds the arm64 image and boots it the same way under UEFI.

## Customising

- **`appliance/mkimage.sh`** runs inside the build container: partitioning, the Alpine package list, GRUB and the qcow2 and VMDK conversion. Add packages to the `apk add` list here.
- **`appliance/setup.sh`** runs inside the new root filesystem: services, serial console, hostname.
- **`appliance/overlay/`** is copied into the root filesystem as it is:
  - `etc/conf.d/bootimus`: Bootimus settings
  - `etc/init.d/bootimus`, `etc/init.d/bootimus-firstboot`: the OpenRC services
  - `etc/network/interfaces`: network configuration
  - `etc/profile.d/bootimus-motd.sh` and `usr/local/bin/bootimus-info`: the login and console banner

Run `make appliance` again after any change.
