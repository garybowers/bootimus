# Bootimus 设备镜像

一个开箱即用的 Alpine Linux 镜像,开机直接进入一台可用的 Bootimus 服务器。把它写入 U 盘或挂载到虚拟机,接入你的客户端所在的网络,客户端即可从它进行 PXE 引导,无需改动你的 DHCP 服务器。

## 里面有什么

- **Alpine Linux 3.24**,带 `linux-lts` 内核以及常见 Realtek 和 Broadcom 有线网卡的固件
- **Bootimus**,使用其内置的 SQLite 数据库,并开启了 proxyDHCP 和 Windows SMB 服务器
- **Bootimus 运行时用到的工具**:`smbd`(Samba)用于 Windows 安装,`wimlib-imagex` 用于修补 `boot.wim` 和注入驱动,`bsdtar` 作为 ISO 提取的后备方案,`7z` 用于驱动压缩包,`ipmitool` 用于 BMC 串口重定向(serial-over-LAN)
- **OpenSSH 服务器**,用于基于密钥的远程管理
- **首次启动扩容**:根分区和文件系统会自动扩展,占满镜像所在的整个磁盘

## 下载预构建镜像

每个 [GitHub release](https://github.com/garybowers/bootimus/releases) 都附带 amd64 和 arm64 的设备镜像。根据你的运行方式选择文件:

| 文件 | 用途 |
| --- | --- |
| `bootimus-appliance-<version>-<arch>.img.xz` | 写入 U 盘或物理磁盘(压缩的 raw 镜像) |
| `bootimus-appliance-<version>-<arch>.qcow2` | Proxmox VE、KVM/libvirt 及其他基于 QEMU 的虚拟化平台 |
| `bootimus-appliance-<version>-<arch>.vmdk` | VMware Workstation、VMware Fusion 和 VirtualBox |

release 中的 `SHA256SUMS` 文件同样涵盖设备镜像:`sha256sum -c --ignore-missing SHA256SUMS`。

| 架构 | 固件 |
| --- | --- |
| amd64 | 传统 BIOS 和 UEFI |
| arm64 | 仅 UEFI |

设备镜像自身的引导加载程序没有签名,因此请在运行设备镜像的物理机或虚拟机上关闭 Secure Boot。这只影响设备镜像本身:它通过网络引导的客户端仍然可以借助 `secureboot-official` bootloader 集使用 Secure Boot(参见 [Secure Boot 指南](secure-boot.md))。

每个镜像大小为 2 GiB。至少需要 1 GiB 内存;提取大型 ISO 时 2 GiB 会更从容。

## 写入 U 盘

使用至少 4 GB 的 U 盘。上面的所有内容都会被擦除,首次启动时设备镜像会占用整个 U 盘来存放 ISO。

[balenaEtcher](https://etcher.balena.io) 可以直接写入 `.img.xz`。Rufus 及其他工具可能需要先解压出 `.img`(Windows 上用 7-Zip,Linux 和 macOS 上用 `xz -d`)。

在 Linux 上使用 `dd` 时,**务必仔细核对目标设备**;`dd` 会直接覆盖,不会询问:

```bash
lsblk
xz -dc bootimus-appliance-<version>-amd64.img.xz | sudo dd of=/dev/sdX bs=4M conv=fsync status=progress
```

通过目标机器的一次性引导菜单从 U 盘引导,或者在引导顺序中把 USB 调到前面。请先关闭 Secure Boot。

## 作为虚拟机运行

虚拟机的网络适配器必须以 **bridged**(桥接)方式接入你的 PXE 客户端所用的网络。NAT 和 host-only 网络不会传递 proxyDHCP 所响应的 DHCP 广播。

在首次启动前(或之后任何时候)扩大虚拟磁盘,为 ISO 腾出空间。设备镜像会在下次启动时把根文件系统扩展到新增空间。

### Proxmox VE

把 `.qcow2` 复制到 Proxmox 主机,然后:

```bash
qm create 9000 --name bootimus --memory 2048 --cores 2 --ostype l26 \
  --net0 virtio,bridge=vmbr0 --scsihw virtio-scsi-pci --serial0 socket
qm disk import 9000 bootimus-appliance-<version>-amd64.qcow2 local-lvm
qm set 9000 --scsi0 local-lvm:vm-9000-disk-0 --boot order=scsi0
qm disk resize 9000 scsi0 64G
qm start 9000
```

把 `9000`、`vmbr0` 和 `local-lvm` 替换为一个空闲的 VM ID、你的局域网网桥和你的存储。默认的 SeaBIOS 固件即可工作。如需 UEFI,在 `qm create` 中加上 `--bios ovmf`,并在 `qm disk import` 那一行之后运行 `qm set 9000 --efidisk0 local-lvm:1,efitype=4m,pre-enrolled-keys=0`,这样 Secure Boot 保持关闭。EFI 磁盘在导入之后才添加,导入的镜像就仍然是 `vm-9000-disk-0`,也就是下一条命令使用的名称。控制台横幅会显示在 VGA 控制台和串口控制台(`qm terminal 9000`)上。

### KVM 与 libvirt

```bash
sudo cp bootimus-appliance-<version>-amd64.qcow2 /var/lib/libvirt/images/bootimus.qcow2
sudo qemu-img resize /var/lib/libvirt/images/bootimus.qcow2 64G
sudo virt-install --name bootimus --memory 2048 --vcpus 2 --osinfo linux2022 --import \
  --disk /var/lib/libvirt/images/bootimus.qcow2,bus=virtio \
  --network bridge=br0,model=virtio \
  --graphics none --console pty,target_type=serial
```

`br0` 必须是位于 PXE 网络上的主机网桥。加上 `--boot uefi` 可改用 OVMF 而非 SeaBIOS 引导。

### VMware Workstation 与 Fusion

`.vmdk` 是一个单文件稀疏(monolithic sparse)磁盘,VMware 可以原样挂载。

1. 使用自定义向导新建虚拟机,并选择稍后安装操作系统。
2. 客户机操作系统:**Linux**,版本 **Other Linux 6.x kernel 64-bit**(或最接近的 64 位 Linux 选项)。
3. 在磁盘步骤中选择 **Use an existing virtual disk**,然后选中 `.vmdk`。如果 VMware 提示转换格式,保留现有格式。
4. 把网络适配器设为 **Bridged**。
5. 首次启动前,在 **Virtual Machine Settings → Hard Disk → Expand** 中扩大磁盘。

amd64 下 BIOS 和 UEFI 固件都可用。arm64 镜像仅支持 UEFI。

### VirtualBox

1. 新建虚拟机,类型选 **Linux**,版本选 **Other Linux (64-bit)**,不添加硬盘。
2. 在 **Settings → Storage** 中,把 `.vmdk` 添加到 SATA 控制器。
3. 在 **Settings → Network** 中,把适配器 1 连接到 **Bridged Adapter**。
4. 可选择勾选 **Settings → System → Enable EFI**;两种固件都可用。

VirtualBox 无法调整 VMDK 磁盘的大小。要给设备镜像更多空间,先把磁盘克隆为 VDI,再调整 VDI 的大小:

```bash
VBoxManage clonemedium disk bootimus-appliance-<version>-amd64.vmdk bootimus.vdi --format VDI
VBoxManage modifymedium disk bootimus.vdi --resize 65536
```

然后挂载 `bootimus.vdi` 代替 `.vmdk`。

## 首次启动

1. GRUB 等待三秒,然后启动 Alpine。启动信息会同时输出到屏幕和第一个串口。
2. Alpine 通过 DHCP 启用 `eth0`。
3. `bootimus-firstboot` 服务把根分区和文件系统扩展到磁盘上所有未使用的空间。
4. Bootimus 启动。首次启动时它会创建 `admin` 用户并设置随机密码;设备镜像把该密码保存到 `/var/lib/bootimus/admin-password.txt`(仅 root 可读)。
5. 控制台会在屏幕和串口控制台上显示类似下面的横幅:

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

6. 在网络中的另一台机器上打开管理界面,用 `admin` 和该密码登录。在 **Users** 页面通过 **Reset Password** 修改密码。
7. 上传或扫描 ISO。它们保存在 `/var/lib/bootimus/isos` 下,并立即提供给 PXE 客户端。

横幅在每次启动时重新生成,并在每次控制台或 SSH 登录后再次显示(随时运行 `bootimus-info` 可打印它)。只要 `admin-password.txt` 存在,密码行就会一直显示。把密码保存到安全的地方后,请运行 `bootimus-info --forget-password`,它会删除该文件并立即从控制台横幅中去掉这一行。如果手动删除该文件,这一行会留在登录前的屏幕上,直到下次启动或服务重启。生成的密码还记录在只有 root 可读的 `/var/log/bootimus.log` 中,因此请在首次登录后修改密码。如果密码丢失,可在控制台用 `bootimus user set-password admin` 重置。

## 登录设备镜像

- **控制台**:以 `root` 登录。在你用 `passwd` 设置密码之前,本地控制台(屏幕或串口)没有密码。因此,和大多数设备镜像一样,任何拥有物理访问或虚拟化平台控制台访问权限的人都能获得 root。
- **SSH**:`sshd` 运行在 22 端口,root 只接受密钥认证。请先在控制台把你的公钥添加到 `/root/.ssh/authorized_keys`。

登录 shell 会加载 `/etc/conf.d/bootimus`,因此 `bootimus user list` 或 `bootimus user set-password admin` 等 Bootimus CLI 命令无需额外参数即可作用于设备镜像的数据库。

## 磁盘布局与扩容

镜像使用 GPT 分区表:

| 分区 | 大小 | 内容 |
| --- | --- | --- |
| 1 | 1 MiB | BIOS 引导分区(用于传统 BIOS 的 GRUB) |
| 2 | 256 MiB | EFI 系统分区,FAT32,卷标 `BOOTIMUS`,挂载于 `/boot/efi` |
| 3 | 磁盘剩余部分 | ext4 根文件系统,卷标 `bootimus`:Alpine 以及 `/var/lib/bootimus` |

每次启动时,`bootimus-firstboot` 都会检查分区 3 之后是否有未使用的空间。如果有,它会运行 `growpart`(它还会把备份 GPT 头移到磁盘新的末尾),然后用 `resize2fs` 在线扩展 ext4 文件系统。这涵盖了两种情况:

- **U 盘或磁盘比镜像大**:从首次启动起就使用整个设备。
- **之后扩大了虚拟磁盘**:关机,在虚拟化平台中扩大磁盘,然后重新启动。如果虚拟化平台可以在虚拟机运行时扩大磁盘,则运行 `rc-service bootimus-firstboot restart`,无需重启。

控制台日志会显示扩展后的大小(`Root filesystem size: ... MiB`),横幅中的 **Storage** 行显示可用空间。

## 网络

`/etc/network/interfaces` 为 `eth0` 配置了 DHCP。如需静态地址,替换 `dhcp` 配置段:

```
auto eth0
iface eth0 inet static
    address 192.168.1.10/24
    gateway 192.168.1.1
```

并把你的 DNS 服务器写入 `/etc/resolv.conf`。用 `rc-service networking restart && rc-service bootimus restart` 使其生效。

启动时,设备镜像会告诉 Bootimus 向 PXE 客户端通告哪个地址:持有默认路由的接口的 IPv4 地址;没有默认路由时,则为第一个有地址的接口。在有多个网络的机器上,可在 `/etc/conf.d/bootimus` 中设置 `BOOTIMUS_SERVER_ADDR` 或 `BOOTIMUS_BIND_INTERFACE` 自行指定。如果 Bootimus 启动时设备还没有 IPv4 地址(例如网线插得晚,或 DHCP 服务器应答慢),一旦获得地址,Bootimus 会自行重启。

## 设置

`/etc/conf.d/bootimus` 以环境变量的形式保存 Bootimus 的设置。每个变量对应一个 `bootimus serve` 参数(运行 `bootimus serve --help` 查看完整列表):

| 变量 | 设备镜像默认值 | 用途 |
| --- | --- | --- |
| `BOOTIMUS_DATA_DIR` | `/var/lib/bootimus` | ISO、引导文件、SQLite 数据库、Samba 状态 |
| `BOOTIMUS_PROXY_DHCP_ENABLED` | `true` | 与你现有的 DHCP 服务器并存,响应 PXE 请求 |
| `BOOTIMUS_WINDOWS_SMB_ENABLED` | `true` | 运行 `smbd` 用于 Windows 无人值守安装 |
| `BOOTIMUS_HTTP_PORT` | `8080` | PXE HTTP 端口 |
| `BOOTIMUS_ADMIN_PORT` | `8081` | 管理界面端口 |
| `BOOTIMUS_TFTP_PORT` | `69` | TFTP 端口 |
| `BOOTIMUS_SERVER_ADDR` | 自动检测 | 向 PXE 客户端通告的地址 |
| `BOOTIMUS_BIND_INTERFACE` | 未设置 | 把所有监听器绑定到一个接口 |
| `BOOTIMUS_ADMIN_TLS_ENABLED` | 未设置 | 使用自签名证书通过 HTTPS 提供管理界面 |

用 `rc-service bootimus restart` 使更改生效。该服务在 `supervise-daemon` 下运行,Bootimus 退出时会被它重新启动,日志写入 `/var/log/bootimus.log`(服务启动时,若日志超过 10 MiB,则移至 `bootimus.log.1`)。

## 通过 SMB 安装 Windows

Bootimus 自行启动并管理它自己的 `smbd`;没有单独的 Samba 服务,也没有需要编辑的 `/etc/samba/smb.conf`。Bootimus 把配置写入 `/var/lib/bootimus/smb/smb.conf`,并为你在 **Images** 页面镜像属性中通过 **Patch SMB** 准备好的每个 Windows 镜像添加一个只读的访客共享。Windows 客户端始终通过 445 端口连接。Windows 工作流程参见 [Images](images.md) 和 [Auto-install](auto-install.md)。

## 注意事项

- **仅支持有线网络。** 不包含 Wi-Fi 固件,而且通过 Wi-Fi 进行 PXE 本来也不现实。
- **proxyDHCP 共存。** 如果网络中已有其他服务在通告 PXE 引导文件(dnsmasq、Windows WDS 服务器、另一个 Bootimus),两个代理会相互竞争。设置 `BOOTIMUS_PROXY_DHCP_ENABLED=false`,或关闭另一个。
- **设备镜像是有状态的。** ISO、客户端、设置和数据库都存放在设备镜像的磁盘上。请定期使用 Settings 中的 **Download Backup**,从 U 盘运行时尤其如此。
- **更新。** 新版本发布不会就地更新已有的设备镜像。要么把 release 中新的 `bootimus-linux-<arch>` 二进制文件复制覆盖 `/usr/local/bin/bootimus` 并运行 `rc-service bootimus restart`,要么启动一个全新镜像并恢复备份。`apk upgrade` 会更新 Alpine 软件包;内核更新也能正常工作,因为 GRUB 始终加载 `/boot/vmlinuz-lts` 和 `/boot/initramfs-lts`。

## 自行构建镜像

构建主机的要求:

- 装有 Docker 的 Linux,且能运行 `--privileged` 容器并使用 loop 设备
- Go(`go.mod` 中指定的版本),用于编译 Bootimus
- 约 4 GB 可用磁盘空间

```bash
make appliance          # the host's architecture
make appliance-amd64
make appliance-arm64
```

每次构建会在 `appliance/build/` 中生成三个文件:

- `bootimus-appliance-<version>-<arch>.img`(raw 磁盘镜像)
- `bootimus-appliance-<version>-<arch>.qcow2`(压缩的 qcow2)
- `bootimus-appliance-<version>-<arch>.vmdk`(单文件稀疏 VMDK)

构建在一个特权 `alpine` 容器中运行。它通过 HTTPS 从 Alpine 镜像站安装软件包,并用 Alpine 签名密钥校验;主机只需要 Docker。为另一种架构构建需要主机上有 `qemu-user-static` 和 `binfmt_misc`,或者在原生架构的机器上构建。如果仓库根目录已存在 `bootimus-linux-<arch>`(来自 `make binaries`),构建会直接复用它而不再编译。

`appliance/build.sh` 的设置,以环境变量传入:

| 变量 | 默认值 | 用途 |
| --- | --- | --- |
| `IMAGE_SIZE_BYTES` | `2147483648` (2 GiB) | 镜像大小;至少 1 GiB。设备镜像无论如何都会扩展到占满其磁盘,所以很少需要修改。 |
| `ALPINE_BRANCH` | `v3.24` | Alpine 发行分支 |
| `ALPINE_MIRROR` | `https://dl-cdn.alpinelinux.org/alpine` | Alpine 镜像站;必须是 `https://` |
| `VERSION` | `VERSION` 的内容 | 嵌入二进制文件和文件名中的版本号 |

要在 QEMU 中试用 amd64 镜像,运行 `make test-appliance`(UEFI;加上 `APPLIANCE_FIRMWARE=bios` 则使用 SeaBIOS)。它在一块 16 GiB 的写时复制磁盘上启动,因此构建出的镜像不会被改动,并把管理界面转发到 `http://localhost:18081`。`make test-appliance-boot` 运行 CI 在设备镜像每次改动时都会执行的无头检查:它分别以 UEFI 启动 raw 镜像、以 BIOS 启动 qcow2,各启动两次:第一次在 8 GiB 磁盘上,第二次在把该磁盘扩大到 12 GiB 之后。每次启动都会用控制台横幅中的密码登录,并检查根文件系统是否已扩展。CI 还会构建 arm64 镜像,并以同样方式在 UEFI 下启动。

## 自定义

- **`appliance/mkimage.sh`** 在构建容器内运行:分区、Alpine 软件包列表、GRUB 以及 qcow2 和 VMDK 转换。在这里的 `apk add` 列表中添加软件包。
- **`appliance/setup.sh`** 在新的根文件系统内运行:服务、串口控制台、主机名。
- **`appliance/overlay/`** 会原样复制到根文件系统中:
  - `etc/conf.d/bootimus`:Bootimus 设置
  - `etc/init.d/bootimus`、`etc/init.d/bootimus-firstboot`:OpenRC 服务
  - `etc/network/interfaces`:网络配置
  - `etc/profile.d/bootimus-motd.sh` 和 `usr/local/bin/bootimus-info`:登录和控制台横幅

任何改动后,重新运行 `make appliance`。
