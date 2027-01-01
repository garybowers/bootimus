#  镜像管理指南

管理 ISO 镜像、提取引导文件,以及处理 Debian/Ubuntu netboot 等特殊场景的完整指南。

##  目录

- [添加镜像](#添加镜像)
- [校验和与更新通知](#校验和与更新通知)
- [统一内核镜像 (UKI)](#统一内核镜像-uki)
- [OpenBSD 与 NetBSD](#openbsd-与-netbsd)
- [WinPE 与救援介质](#winpe-与救援介质)
- [自定义引导脚本](#自定义引导脚本)
- [Kernel 提取](#kernel-提取)
- [Netboot 支持](#netboot-支持)
- [Casper Live ISO 的内存要求](#casper-live-iso-的内存要求)
- [已支持的发行版](#已支持的发行版)
- [故障排查](#故障排查)

## 添加镜像

### 通过 Web 界面上传

1. 进入管理面板:`http://your-server:8081`
2. 点击 **"Upload ISO"** 按钮
3. 拖放 ISO 文件或点击浏览
4. 可选地添加描述
5. 勾选 **"Public"** 让所有客户端可访问
6. 点击 **"Upload"**

**上传限制**:每个文件 10GB

### 通过 API 上传

```bash
curl -u admin:password -X POST http://localhost:8081/api/images/upload \
  -F "file=@/path/to/ubuntu-24.04-live-server-amd64.iso" \
  -F "description=Ubuntu 24.04 LTS Server" \
  -F "public=true"
```

### 从 URL 下载

直接把 ISO 下载到服务器,无需本地上传:

**通过 Web 界面**:
1. 点击 **"Download from URL"** 按钮
2. 输入 ISO 下载 URL
3. 添加描述
4. 点击 **"Download"**

**通过 API**:
```bash
curl -u admin:password -X POST http://localhost:8081/api/images/download \
  -H "Content-Type: application/json" \
  -d '{
    "url": "https://releases.ubuntu.com/24.04/ubuntu-24.04-live-server-amd64.iso",
    "description": "Ubuntu 24.04 LTS Server"
  }'
```

**监控进度**:
```bash
curl -u admin:password http://localhost:8081/api/downloads/progress?filename=ubuntu-24.04-live-server-amd64.iso
```

### 后台任务

下载和提取在服务器上运行,因此离开页面或关闭浏览器后仍会继续。标题栏中的铃铛显示正在运行或等待的任务数量。点击可打开带进度的列表;任务完成或失败时会通知您,即使当时您不在。软件包镜像任务和磁盘映像任务也在同一列表中。

- **同时运行**:最多两个镜像下载、两个 netboot 或工具下载,以及两个提取任务。其余任务排队等待。
- **未完成的文件**:下载完整且校验和匹配后,文件才会使用真实名称。在此之前,它是隐藏的 `.bootimus-….partial` 文件,扫描会忽略它,引导菜单也不会提供它。
- **取消和重试**:取消会删除未完成的文件。重试会从头开始。
- **重启**:如果 Bootimus 停止,其任务会显示为**已中断**,可以重试,但不会自动恢复。
- **历史记录**:已结束的任务在列表中保留 30 天,最多 100 个。清空列表不会删除镜像。

上传则不同:文件来自您的浏览器,请在上传完成前保持页面打开。

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/jobs
curl -H "Authorization: Bearer $TOKEN" -X POST "http://localhost:8081/api/jobs/cancel?id=12"
curl -H "Authorization: Bearer $TOKEN" -X POST "http://localhost:8081/api/jobs/retry?id=12"
bootimus jobs
```

### 校验和与更新通知

**下载时校验。** 通过 **Get Images**(内建目录)获取 ISO 时,Bootimus 会在其旁边寻找已发布的校验和文件(`SHA256SUMS`、`sha256sum.txt` 及类似文件),并在下载流式进行的同时计算哈希。不匹配会导致下载失败并删除文件,因此被截断或被篡改的镜像绝不会进入引导菜单。从普通 URL 下载时,也可以通过向 `/api/images/download` 传入 `sha256` 或 `checksum_url` 进行校验:

```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/images/download \
  -H "Content-Type: application/json" \
  -d '{"url": "https://releases.ubuntu.com/24.04.4/ubuntu-24.04.4-live-server-amd64.iso",
       "checksum_url": "https://releases.ubuntu.com/24.04.4/SHA256SUMS"}'
```

已校验的镜像会在镜像列表中显示 **✓ Verified** 徽章,并在镜像属性面板中显示记录的 SHA-256。在没有已发布校验和的情况下下载的镜像,或手动上传的镜像,会标记为 **Unverified**;在属性面板中粘贴一个 SHA-256 或校验和文件的 URL,然后点击 **Verify**,即可在后台计算文件哈希(`POST /api/images/verify?filename=…`,用 `GET` 轮询同一 URL)。

**更新版本。** Bootimus 每天一次(以及在 **Settings → Housekeeping → Check now** 或 `POST /api/catalogue/check` 时)把已安装镜像与目录进行比较。从目录下载的镜像按其发行版和发布系列匹配,因此当 `24.04.4` 出现时,`ubuntu-24.04.3-desktop-amd64.iso` 会被标记;在此功能之前添加的镜像则按文件名形态匹配。被标记的镜像带有 **Update available** 徽章,属性面板中有 **Download newer version** 按钮,工具显示同样的徽章并带 **Download newer**,仪表盘会统计待处理的更新数量。允许远程配置更新时,检查使用在线目录;设置了 `--disable-remote-profiles` 时,则退回到二进制内置的目录。在 Housekeeping 下取消勾选 **Check the catalogue daily** 即可关闭。

### 用文件夹组织

放在子目录中的 ISO 会在引导菜单中自动分组:

```
/data/isos/
├── ubuntu-24.04.iso              # ungrouped
├── linux/                        # "linux" group
│   ├── debian-12.iso
│   └── servers/                  # "servers" subgroup under "linux"
│       └── truenas-scale.iso
└── windows/                      # "windows" group
    └── win11.iso
```

分组在启动时和扫描时自动创建。也可以通过管理 UI 的 Groups 标签手动管理。重命名或移动分组后,文件夹仍对应原来的分组;移到其他分组的镜像在下次扫描后也会留在那里。

### 编排引导菜单

每个镜像分组就是一个子菜单。**Boot Menu → Menu contents** 按菜单顺序列出所有条目,你可以:

- 创建、重命名、描述、嵌套、隐藏和删除子菜单
- 用箭头按钮或拖动来调整条目顺序
- 把镜像、子菜单和工具移入某个子菜单,或移回主菜单
- 添加自己的标题,并在每个菜单中添加或移除 **Boot from Local Disk**、**Drop to iPXE shell** 和 **Reboot**

每次更改都会立即保存,并显示在列表旁边的模拟器中。所有操作都可以只用键盘完成,只读用户可以查看编排结果。

- **不会自行改变。** 在你编排之前,菜单保持自动顺序。之后可用 **Restore automatic order** 恢复。在已编排的菜单中,分组的 **Order** 字段不再起作用。
- **访问规则依然有效。** 列表显示全部内容,而客户端只会得到它可以引导的镜像。如果子菜单中没有客户端可见的内容,该子菜单会对它隐藏;镜像密码照常询问。
- **不会丢失任何内容。** 新镜像和新分组会自动出现在菜单中。删除子菜单后,其中的镜像和子菜单移到主菜单,工具回到 Tools 菜单。主菜单始终提供 **Boot from Local Disk**,每个子菜单始终有返回项。
- **默认条目。** 如果客户端的下次引导镜像、配置文件镜像或 SAN 目标位于子菜单中,主菜单会预选该子菜单,子菜单再预选该条目。这时每个菜单各倒计时一次。

**通过 API**:
```bash
curl -u admin:password http://localhost:8081/api/boot-menu/layout

curl -u admin:password -X PUT http://localhost:8081/api/boot-menu/layout \
  -H "Content-Type: application/json" \
  -d '{"menus":[{"id":3,"entries":["image:debian-13.iso","tool:memtest86plus","heading:Leave","back"]}]}'
```

菜单 `0` 是主菜单,其他数字是分组 ID。列出的镜像或 `group:<id>` 会移到该菜单。完整的条目键列表见 API 参考。

### 扫描已有 ISO

如果你手动把 ISO 复制到数据目录(包括子目录):

1. 把 ISO 文件复制到 `/data/isos/` 目录(或子目录)
2. 在管理面板点击 **"Scan for ISOs"** 按钮
3. Bootimus 检测并注册新 ISO,并根据文件夹创建分组

**通过 API**:
```bash
curl -u admin:password -X POST http://localhost:8081/api/scan
```

## 统一内核镜像 (UKI)

统一内核镜像 (UKI) 是一个单独的 EFI 可执行文件,其中打包了 Linux 内核、它的 initrd 以及内核命令行。Bootimus 直接启动 UKI,无需提取。

**添加 UKI**:上传 `.efi` 文件、从 URL 下载,或复制到 `/data/isos/` 后扫描,方式与 ISO 完全相同。Bootimus 只登记属于 UKI 的 `.efi` 文件(带有 `.linux` 段的 EFI 可执行文件);其他 EFI 程序会被拒绝,ISO 提取目录中的文件也会被忽略。

**启动参数**:UKI 的 `.cmdline` 段中内嵌的命令行会在首次添加时复制到镜像的启动参数中,因此你可以在镜像属性中查看并修改它。Bootimus 使用以下方式启动该镜像:

```
kernel http://<server>:8080/isos/<image>.efi <boot parameters>
```

关闭 Secure Boot 时,这些参数会替换内嵌的命令行,所以内嵌命令行会被预先填入。开启 Secure Boot 时,大多数 UKI 内的 systemd-stub 会忽略这些参数,始终使用内嵌的命令行。

**仅限 UEFI**:UKI 是 EFI 程序,传统 BIOS 客户端无法启动它们。在 BIOS 客户端上选择 UKI 时,会显示需要 UEFI 的提示。

## OpenBSD 与 NetBSD

OpenBSD 和 NetBSD 不是从 Linux 风格的内核和 initrd 引导的。它们各自自带第二阶段网络加载程序,而该加载程序只会说 TFTP:它从 TFTP 服务器的根目录获取配置文件和安装内核。Bootimus 通过从安装 ISO 中提取这些文件并经由自己的 TFTP 服务器提供它们来支持两者,因此客户端必须能访问 TFTP 端口(PXE 本身已经需要这一点)。

**添加镜像**:OpenBSD 上传 `install77.iso`(或 `cd77.iso`),NetBSD 上传 `NetBSD-10.1-amd64.iso`,然后像其他 ISO 一样运行 **Extract Kernel/Initrd**。提取会把加载程序和安装内核复制到 ISO 旁边的 `bsd/` 文件夹中,并提取完整的 ISO 目录树,以便安装程序可以从 `http://<server>:8080/boot/<image>/iso/` 获取安装集。

| 发行版 | 从 ISO 中提取的加载程序 | 内核 |
|--------|--------------------------|------|
| OpenBSD | 来自 `/<version>/<arch>/` 的 `pxeboot`(BIOS)、`BOOTX64.EFI`、`BOOTIA32.EFI`、`BOOTAA64.EFI`(UEFI) | `bsd.rd` |
| NetBSD | 来自 `/<arch>/installation/misc/` 的 `pxeboot_ia32.bin`(BIOS),以及 ISO 自带时的 `bootx64.efi`(UEFI) | `netbsd-INSTALL.gz` |

**引导的工作方式**:菜单条目会链式加载 HTTP 端口上的一个小 iPXE 脚本,该脚本记录下这个客户端(按 IP 地址)选择了该镜像,然后从 `bsd/<image>/` 经 TFTP 链式加载对应的加载程序。在接下来的 15 分钟内,来自该 IP、针对加载程序在 TFTP 根目录寻找的那些文件(OpenBSD 的 `etc/boot.conf`、`etc/random.seed`、`bsd.rd`、`bsd`;NetBSD 的 `boot.cfg`、`EFI/NetBSD/boot.cfg`、`netbsd` 和 `netbsd-INSTALL.gz`)的请求都会由该镜像应答。配置文件即时生成,并把加载程序指向 `bsd/<image>/` 下的内核,因此显式路径同样可用。如果 ISO 缺少适用于该客户端固件的加载程序,客户端会看到相应提示并返回菜单。

**串口控制台及其他加载程序设置**:把额外的加载程序配置行放进镜像的 **Boot Parameters**,用分号分隔。对 OpenBSD,它们会追加到生成的 `boot.conf`,例如 `stty com0 115200;set tty com0`。对 NetBSD,它们会追加到生成的 `boot.cfg`,例如 `consdev=com0`。

**已知限制**:

- 此支持是新加入的,尚未在真实硬件上验证。请反馈哪些可用、哪些不可用。
- NetBSD 的 `pxeboot_ia32.bin` 加载后会自行进行一次 DHCP 交换,并读取 DHCP 的 `filename` 字段来决定使用 NFS 还是 TFTP。如果那里没有 `tftp:` 前缀,它默认使用 NFS,而 Bootimus 并不为此提供 NFS。如果加载程序报告无法打开 `boot.cfg` 或内核,请在其提示符下输入 `boot tftp:bsd/<image>/netbsd-INSTALL.gz`,或在你的 DHCP 服务器上给 NetBSD 客户端设置 `filename "tftp:boot.cfg";`。OpenBSD 的加载程序始终使用 TFTP,无需这一步。
- 按客户端的关联以 IP 地址为键,因此同一 NAT 地址后的两台客户端如果在 15 分钟内引导不同的 BSD 镜像,会收到相同的配置。
- 尚未接入 BSD 安装程序的自动安装。安装程序仍然可以通过 HTTP 从提取出的 ISO 目录树获取安装集。

## WinPE 与救援介质

Bootimus 通过 [wimboot](https://ipxe.org/wimboot) 引导 Windows 安装程序,同一路径现在也涵盖基于 WinPE 的救援介质,例如 Sergei Strelec 的 WinPE、Active@ Boot Disk 和 Hiren's BootCD PE。

**支持的布局**:任何带有 `BCD`(位于 `boot/` 或 `efi/microsoft/boot/` 下)、`boot/boot.sdi` 以及至少一个 `.wim` 文件的 ISO。安装介质还会有 `sources/install.wim` 或 `install.esd`;没有它的介质会被归类为 **WinPE / Rescue Media** 配置(`winpe`)而不是 **Windows**,因此不会对其应用自动安装或 SMB 处理。前四级目录中任何位置的 WIM 文件都能被找到,所以 Strelec 的 `SSTR/*.wim` 及类似布局无需重命名任何东西即可使用。

**选择 WIM**:提取后,镜像属性面板会列出找到的每个 WIM 及其大小。选择 wimboot 应加载的那个,如果一个 WIM 包含多个映像,再选择映像索引。只有索引大于一时才会把它加到 wimboot 行上,引导参数中显式的 `index=` 优先。同样的设置也可以通过 API 完成:

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"wim_path":"SSTR/strelec10x64Eng.wim","wim_index":1}' \
  "http://localhost:8081/api/images/winpe?filename=WinPE_Strelec.iso"
```

**引导方式**:如果所选的 WIM 自带 `BCD` 和 `boot.sdi`(Windows 安装介质位于 `\Windows\Boot\DVD\PCAT` 下),则只把该 WIM 发送给客户端,wimboot 从其中取出这两个文件。这避免了某些介质在使用 DVD 的 BCD 时出现的黑屏。不带这两个文件的 WIM(例如用 Windows ADK 的 `MakeWinPEMedia` 制作的 WinPE)会连同 ISO 中的 `BCD` 和 `boot.sdi` 一起发送。Bootimus 在提取镜像时以及每次保存其属性或 WIM 选择时用 `wimlib-imagex` 检查 WIM,因此由旧版本提取的镜像只需保存一次属性即可修正。引导参数仅限 wimboot 自己的选项(`rawbcd`、`rawwim`、`gui`、`linear`、`quiet`、`pause`、`index`、`initrdfile`),与 Windows 安装程序完全一致。

**限制**:

- 救援环境期望在自己的引导介质上找到的程序(例如 Strelec 的 `SSTR` 便携工具文件夹)不在 WIM 内,因此 PXE 引导后它们会缺失,除非该环境能自行通过网络获取。核心的 WinPE 桌面以及内置于 WIM 中的工具可以正常使用。
- 需要自带 BCD 条目的介质(自定义的 `bootmgr` 菜单、多 WIM 选择菜单)会直接引导进入所选的 WIM,而不显示那个菜单。可以改用[自定义引导脚本](#自定义引导脚本)来加载介质自带的引导文件。
- 目前还不能单独上传裸 `.wim` 文件;请把它们放到带有 `BCD` 和 `boot.sdi` 的 ISO 上,或使用完整的救援 ISO。

## 自定义引导脚本

每个镜像都可以带有自己的 iPXE 命令。填写镜像属性中的 **Custom Boot Script** 字段后,Bootimus 会发送这些命令来代替它本应生成的命令,并忽略该镜像的引导方式、引导参数、kernel 与 initrd 选择以及 WIM 选择。清空该字段即恢复生成的命令。

脚本周围的内容仍由 Bootimus 生成:菜单项、镜像密码提示、应答文件选择菜单,以及脚本结束后返回菜单的跳转。只需编写加载并启动镜像的命令,并在可能失败的命令后加上 `|| goto failed`,这样客户端会返回菜单:

```
kernel {{BASE_URL}}/wimboot
initrd {{BASE_URL}}/boot/{{CACHE_DIR}}/iso/Boot/BCD BCD
initrd {{BASE_URL}}/boot/{{CACHE_DIR}}/iso/Boot/boot.sdi boot.sdi
initrd {{BASE_URL}}/boot/{{CACHE_DIR}}/iso/sources/boot.wim boot.wim
boot || goto failed
```

占位符会针对每个客户端进行替换:

| 占位符 | 值 |
|--------|----|
| `{{BASE_URL}}` | 引导服务器的 URL,例如 `http://192.168.1.10:8080`。在副本上,对于副本尚未镜像的镜像,这是主服务器的 URL |
| `{{CACHE_DIR}}` | 镜像在 `/boot/` 下的文件夹,已做 URL 编码 |
| `{{FILENAME}}` | 在 `/isos/` 下提供的 ISO 文件名,已做 URL 编码 |
| `{{SERVER_ADDR}}` | 服务器地址,不含协议和端口 |
| `{{MAC}}` | 正在引导的客户端的 MAC 地址 |
| `{{SQUASHFS}}` | 已提取的 squashfs 的 URL(镜像有 squashfs 时) |
| `{{AUTOINSTALL_URL}}` | 为正在引导的客户端渲染的自动安装文件的 URL |

也可以通过 API 设置同一字段;空字符串会清除它:

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"boot_script":"chain {{BASE_URL}}/isos/{{FILENAME}} || goto failed"}' \
  "http://localhost:8081/api/images?filename=custom.iso"
```

注意事项:

- 脚本最多可包含 16 KiB 文本。
- 不会自动添加自动安装参数。镜像需要时,请自行把 `{{AUTOINSTALL_URL}}` 传给安装程序。
- 你定义的标签与菜单共用同一命名空间。请为它们加上有辨识度的前缀;`start`、`failed`、`local` 以及以 `iso`、`group` 或 `tool-` 开头的名称归 Bootimus 使用。
- 在客户端所在行点击 **Preview Menu**,即可查看该客户端实际收到的脚本。

## Kernel 提取

大多数现代 ISO 都支持通过 iPXE 的 `sanboot` 命令直接 HTTP 引导,即下载并引导整个 ISO。但提取 kernel 和 initrd 带来显著好处:

###  Kernel 提取的好处

- **更快的引导时间**:只下载 kernel/initrd(~100MB),而不是整个 ISO(1-10GB)
- **更少的带宽**:对多客户端网络至关重要
- **更好的兼容性**:某些 ISO 不能正确支持 `sanboot`
- **网络安装**:为 Debian/Ubuntu 安装器使用 netboot 文件
- **UEFI Secure Boot**:提取会检测 ISO 的已签名 shim,让 Secure Boot 客户端能够校验 kernel — 参见 [Secure Boot 指南](secure-boot.md)

基于 casper 的 live ISO(Ubuntu、Linux Mint 等)是第一条的例外:提取后客户端仍会把整个 ISO 下载到内存中。参见 [Casper Live ISO 的内存要求](#casper-live-iso-的内存要求)。

### 如何提取

**通过 Web 界面**:
1. 进入 **Images** 标签页
2. 找到你的 ISO 镜像
3. 点击 **"Extract"** 按钮
4. 等待提取完成

**通过 API**:
```bash
curl -u admin:password -X POST http://localhost:8081/api/images/extract \
  -H "Content-Type: application/json" \
  -d '{"filename": "ubuntu-24.04-live-server-amd64.iso"}'
```

### 手动提取

如果内置提取器不支持你的 ISO,你可以手动提取引导文件,bootimus 会自动检测到它们。

1. 创建一个与 ISO 同名(去掉 `.iso` 扩展名)的目录:
   ```bash
   mkdir -p data/isos/my-custom-distro/
   ```

2. 把 kernel 和 initrd 放进该目录,使用以下精确名称:
   ```
   data/isos/
   ├── my-custom-distro.iso
   └── my-custom-distro/
       ├── vmlinuz          # kernel
       └── initrd           # initrd/initramfs
   ```

3. 在管理面板点击 **"Scan for ISOs"**(或重启 bootimus)。镜像会被自动识别为已提取并设为 kernel 引导方法。

这对子目录中的 ISO 也有效:
```
data/isos/linux/my-custom-distro.iso
data/isos/linux/my-custom-distro/vmlinuz
data/isos/linux/my-custom-distro/initrd
```

### 提取了什么

Bootimus 自动检测发行版并提取:

- **Kernel**:`vmlinuz`(或 `linux`、`bzImage`)
- **Initrd**:`initrd`、`initrd.gz`、`initrd.lz`
- **Squashfs**(Ubuntu/Debian live):`filesystem.squashfs`
- **发行版元数据**:OS 类型、引导参数

**提取文件位置**:
```
/data/isos/
├── ubuntu-24.04.iso                    # Original ISO
└── ubuntu-24.04/                       # Extracted directory
    ├── vmlinuz                         # Kernel
    ├── initrd                          # Initrd
    └── casper/
        └── filesystem.squashfs         # Squashfs filesystem
```

### 自动选择引导方法

提取后,Bootimus 自动选择最优的引导方法:

| 发行版 | 引导方法 | 下载量 |
|--------------|-------------|-----------|
| Ubuntu、Linux Mint 及其他 casper live ISO | Kernel/initrd 搭配 `iso-url=` | 整个 ISO,下载到内存(参见 [Casper Live ISO 的内存要求](#casper-live-iso-的内存要求)) |
| Debian Live | Kernel/initrd 搭配 `fetch=` | 仅 squashfs |
| Ubuntu Server(netboot) | Netboot | ~50MB(netboot 文件) |
| Debian Installer(netboot) | Netboot | ~30MB(netboot 文件) |
| Arch Linux | HTTP boot | ~100MB(kernel/initrd) |
| Fedora/RHEL | HTTP boot | ~150MB(kernel/initrd + stage2) |

## Netboot 支持

某些安装器 ISO(Debian、Ubuntu Server)不包含完整的操作系统 — 它们设计成在安装期间下载软件包。对它们,Bootimus 支持下载官方 netboot 文件。

Debian 和 Kali 的 netboot 文件通过 HTTPS 下载,并与发行版发布的 `SHA256SUMS` 文件核对。如果无法获取该文件或校验和不一致,则不会解压任何内容。内置启动工具在其项目发布校验和时也会以同样方式核对;无法核对的工具会记录在服务器日志中。

###  检测 Netboot 需求

当你提取 Debian 或 Ubuntu Server 安装器 ISO 时,Bootimus 会检测到它需要 netboot:

**指标**:
- ISO 包含 `/install/` 目录(而不是 `/casper/`)
- 安装器类型(而非 live/desktop)
- ISO 体积小(< 1GB)

**管理面板显示**:
-  "Netboot Required" 标记
- 📥 "Download Netboot" 按钮

### 下载 Netboot 文件

**通过 Web 界面**:
1. 进入 **Images** 标签页
2. 找到带 "Netboot Required" 标记的安装器 ISO
3. 点击 **"Download Netboot"** 按钮
4. 等待下载和提取

**通过 API**:
```bash
curl -u admin:password -X POST http://localhost:8081/api/images/netboot/download \
  -H "Content-Type: application/json" \
  -d '{"filename": "debian-13.2.0-amd64-netinst.iso"}'
```

### Netboot 文件是什么?

Netboot 文件是发行版提供的官方、最小化引导文件:

**Debian netboot**:
- 来源:`https://deb.debian.org/debian/dists/trixie/main/installer-amd64/current/images/netboot/netboot.tar.gz`
- 大小:~30MB
- 包含:`vmlinuz`、`initrd.gz`、安装器文件

**Ubuntu netboot**:
- 来源:`http://archive.ubuntu.com/ubuntu/dists/noble/main/installer-amd64/current/legacy-images/netboot/netboot.tar.gz`
- 大小:~50MB
- 包含:`vmlinuz`、`initrd.gz`、安装器文件

### Netboot 如何工作

1. **客户端引导**:下载 netboot kernel/initrd(~50MB)
2. **安装器启动**:netboot initrd 启动网络安装器
3. **软件包下载**:安装器从 Ubuntu/Debian 镜像站点下载软件包
4. **安装**:直接从互联网仓库安装操作系统

**好处**:
-  始终获取最新软件包(而不是过期的 ISO 软件包)
-  到 PXE 服务器的带宽最小(无需下载 ISO)
-  存储需求更小
-  官方签名的引导文件

### Debian Installer Netboot

**支持的 ISO**:
- `debian-*-netinst.iso` — 网络安装器
- 带 `/install/` 目录的小型 Debian 安装器 ISO

**检测**:
```
ISO structure:
├── install/
│   ├── vmlinuz
│   └── initrd.gz
```

**Netboot URL**:`https://deb.debian.org/debian/dists/trixie/main/installer-amd64/current/images/netboot/netboot.tar.gz`

**引导参数**:`priority=critical ip=dhcp`

### Ubuntu Server Netboot

**支持的 ISO**:
- `ubuntu-*-live-server-*.iso` — 带 `/install/` 目录的 live server 安装器
- 较旧的 Ubuntu server 安装器

**检测**:
```
ISO structure:
├── install/
│   ├── vmlinuz
│   └── initrd.gz
```

**Netboot URL**:`http://archive.ubuntu.com/ubuntu/dists/noble/main/installer-amd64/current/legacy-images/netboot/netboot.tar.gz`

**引导参数**:`ip=dhcp`

###  重要:Ubuntu Desktop vs Server

有**两种** Ubuntu ISO,引导方法不同:

| 类型 | ISO 名称模式 | 目录 | 引导方法 | Netboot? |
|------|------------------|-----------|-------------|----------|
| **Desktop/Live** | `ubuntu-*-desktop-*.iso` | `/casper/` | casper 搭配 `iso-url=` |  否 |
| **Server Installer** | `ubuntu-*-live-server-*.iso`(带 `/install/`) | `/install/` | Netboot |  是 |

**Ubuntu Desktop** (`/casper/`):
- 包含完整的 live OS
- 使用 casper 引导,搭配 `iso-url=`,整个 ISO 会被下载到客户端内存中(参见 [Casper Live ISO 的内存要求](#casper-live-iso-的内存要求))
- 不支持 netboot

**Ubuntu Server Installer** (`/install/`):
- 最小化网络安装器
- 需要 netboot 文件
- 安装期间下载软件包
- 效率高得多

## Casper Live ISO 的内存要求

Ubuntu Desktop 及其各衍生版本、Ubuntu Server live 安装器、Linux Mint、Pop!_OS、elementary OS 和 Zorin OS 都通过 casper(Ubuntu 的 live 引导系统)启动。通过网络引导时,这些镜像需要客户端有大量内存,因为整个 ISO 会被下载到内存中。

### Casper 镜像默认如何引导

提取后,casper 镜像使用 **Kernel/Initrd** 引导方法,其发行版 profile 提供如下命令行:

```
boot=casper initrd=initrd ds=nocloud ip=dhcp root=/dev/ram0 iso-url=http://<server>:8080/isos/<image>.iso
```

1. iPXE 从 Bootimus 加载提取出的 kernel 和 initrd。
2. casper 在 initrd 中运行,用一次 `wget` 下载完整的 ISO,并把它保存在 initramfs 的根文件系统中,而该文件系统位于内存里。
3. casper 以 loop 方式挂载下载的文件,并从中启动 live 系统。在整个 live 会话或安装期间,ISO 一直保留在内存中。

提取并不会减小这次下载:客户端仍会下载整个 ISO,且只下载一次。

`root=/dev/ram0` 正是为这次下载而加的。命令行中带有 `root=` 参数时,kernel 会把 initramfs 的根文件系统建成 ramfs,它没有大小限制。没有该参数时则使用 tmpfs,其上限是机器内存的一半。Ubuntu 官方的 netboot 说明也传入同样的参数。它们还加了 `ramdisk_size=`,该参数只影响旧式的 RAM disk 块设备,这里并不需要。

### 客户端需要多少内存

在整个会话期间,ISO 都以完整大小占用内存,此外还有解压后的 initrd,以及 live 系统或安装器自身所需的一切。这里没有精确的公式,因为最后一部分取决于发行版以及你在会话中做什么。作为起点,客户端的内存应不少于 ISO 的大小加上该发行版运行 live 模式所要求的内存。

[issue #283](https://github.com/garybowers/bootimus/issues/283) 中的情况是在 8 GB 内存的机器上引导 3.3 GB 的 Linux Mint ISO,这会给 live 系统留下约 4 GB,预计可以放下。

如果 ISO 放不下,客户端会在下载过程中或之后的会话中耗尽内存,而且不一定会说明原因。可以为客户端或虚拟机增加内存,引导更小的 ISO,或使用下文所述的 [NFS 引导方法](#iso-放不进内存时nfs-引导方法)。

### 症状:"No space left on device"

客户端正常加载 kernel 和 initrd。随后 `wget` 在下载 ISO 时显示进度,并在中途停止,报错:

```
No space left on device
```

live 系统不会启动。在 issue #283 中,这发生在 8 GB 内存的机器下载 3.3 GB ISO 到 94% 的时候。该消息并不表示客户端或 Bootimus 服务器的磁盘已满。

**原因**:kernel 命令行中没有 `root=` 参数。因此 initramfs 的根文件系统是一个上限为客户端内存一半的 tmpfs,ISO 加上解压后的 initrd 放不进这一半。出现这种情况有两种途径:

- 镜像是用 v0.1.27 到 v0.1.82 之间的 Bootimus 版本提取的。这些版本的 casper profile 缺少 `root=/dev/ram0`。Bootimus 在提取时把 profile 的这一行保存到镜像的**引导参数**中,之后一直使用保存下来的这一行,所以升级 Bootimus 不会改变已经提取的镜像。
- 镜像设置了不含 `root=` 参数的自定义**引导参数**。

**解决方案**:把 `root=/dev/ram0` 加入镜像的命令行。以下两种方式都可以:

- 点击镜像打开其属性,把 **Boot Parameters** 设为下面这一行,然后点击 **Save Properties**。任何版本都适用。

  ```
  boot=casper initrd=initrd ds=nocloud ip=dhcp root=/dev/ram0 iso-url={{BASE_URL}}/isos/{{FILENAME}}
  ```

- 把 Bootimus 或仅把发行版 profile(参见[更新 Profile](distro-profiles.md#更新-profile))升级到 casper profile 已包含 `root=/dev/ram0` 的版本。然后打开镜像属性,点击 **Boot Parameters** 旁边的 **Re-detect**,或者重新提取镜像。两者都会用 profile 当前的这一行替换已保存的内容,并丢弃自定义的引导参数。通过 API:

  ```bash
  curl -H "Authorization: Bearer $TOKEN" -X POST "http://localhost:8081/api/images/redetect?filename=ubuntu-24.04.4-desktop-amd64.iso"
  ```

### ISO 放不进内存时:NFS 引导方法

使用 **NFS Mount** 引导方法时,客户端仍然通过 HTTP 加载镜像提取出的 kernel 和 initrd,但随后 casper 不再下载 ISO,而是从 Bootimus 内置的 NFS 服务器挂载已提取的 ISO 内容。live 系统需要哪些文件,就从服务器读取哪些文件,因此 ISO 不会被复制到客户端内存中。Bootimus 使用以下参数引导镜像:

```
initrd=initrd root=/dev/nfs boot=casper netboot=nfs nfsroot=<server>:/<image name>/iso,vers=3,tcp,port=2049,mountport=2049,nolock ip=dhcp
```

**前提条件**:
- 已启用内置 NFS 服务器。它默认关闭:以 `--nfs-enabled` 启动 Bootimus,或在 `bootimus.yaml` 中设置 `nfs_enabled: true`。
- 除常规的 TFTP 和 HTTP 端口外,客户端还能访问 NFS 端口,默认是 `2049/tcp`,可用 `--nfs-port`(`bootimus.yaml` 中的 `nfs_port`)修改。
- 镜像已提取。提取会把 ISO 的全部内容解包到 ISO 旁边的 `<image name>/iso/` 目录,客户端挂载的正是这个目录,因此服务器需要为它留出磁盘空间。

**步骤**:
1. 启用 NFS 服务器后重启 Bootimus。
2. 在 **Images** 标签页中提取镜像(如果尚未提取)。
3. 点击镜像打开其属性,把 **Boot Method** 设为 **NFS Mount**(中文界面中为 **引导方式** 和 **NFS 挂载**),然后点击 **Save Properties**(**保存属性**)。
4. 引导客户端。镜像以这种方式启动时,iPXE 会输出 `Using NFS root (streamed, low memory)...`。

也可以通过 API 设置引导方法:

```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/images/boot-method \
  -H "Content-Type: application/json" \
  -d '{"filename": "ubuntu-24.04.4-desktop-amd64.iso", "boot_method": "nfs"}'
```

**限制**:
- NFS 引导方法始终使用 `boot=casper` 引导,因此只适用于 casper 镜像。它尚未在 Linux Mint 上测试过;在依赖它之前,请先在一台机器上试用。
- 只要 live 系统在运行,客户端就会持续从服务器读取数据。因此服务器必须在整个会话期间保持可达,而不仅仅是在引导阶段。
- 上面的命令行是固定的。使用这种引导方法时,镜像的**引导参数**以及为它指定的自动安装文件都不会生效。
- 该共享是只读的,但没有身份验证:一旦启用 NFS 服务器,任何能访问该端口的主机都可以读取 ISO 存储目录。
- 不支持启用 Secure Boot 的客户端。参见 [Secure Boot 指南](secure-boot.md)。

### `fetch=` 适用于 Debian Live,不适用于 casper

casper 没有 `fetch=` 参数。它的网络来源是 `url=` 和 `iso-url=`(两者行为相同,都会如上所述下载整个 ISO),以及 NFS 或 CIFS 挂载。

`fetch=` 属于 Debian 的 live-boot(`boot=live`)。Debian、Kali Linux、Parrot OS 和 Tails 的 profile 使用它。当提取过程找到镜像的 squashfs 时,这些镜像使用以下参数引导:

```
initrd=initrd boot=live priority=critical fetch={{SQUASHFS}}
```

`{{SQUASHFS}}` 会展开为已提取的 `filesystem.squashfs` 的 URL(参见[占位符](distro-profiles.md#占位符)),因此客户端下载的是 squashfs,而不是整个 ISO。

v0.1.62 之前的 Bootimus 版本也为 casper profile 提供过一行 `fetch=`。casper 会忽略它,这一行已被移除。如果用这类版本提取的镜像在其**引导参数**中仍然显示 `fetch=`,请按上文 "No space left on device" 一节所述替换它们。

## 已支持的发行版

### 完全测试

| 发行版 | Kernel 提取 | Netboot | 备注 |
|--------------|-------------------|---------|-------|
| **Arch Linux** |  是 |  N/A | `/arch/boot/x86_64/vmlinuz-linux` |
| **Fedora Workstation** |  是 |  N/A | `/isolinux/vmlinuz` |
| **Rocky Linux** |  是 |  N/A | `/isolinux/vmlinuz` |
| **Debian(installer)** |  是 |  是 | `/install/vmlinuz` + netboot |
| **Debian Live** |  是 |  否 | `/live/vmlinuz` |
| **Ubuntu Desktop** |  是 |  否 | `/casper/vmlinuz`,整个 ISO 下载到内存 |
| **Ubuntu Server** |  是 |  是 | `/install/vmlinuz` + netboot |
| **Pop!_OS** |  是 |  否 | `/casper/vmlinuz` |
| **TrueNAS SCALE** |  是 |  否 | 25.10.2.1：UEFI QEMU 安装及磁盘启动；下载完整 ISO |
| **Proxmox VE** |  是 |  否 | `/boot/linux26` + `/boot/initrd.img` |
| **openSUSE** |  是 |  N/A | `/boot/x86_64/loader/linux` |
| **NixOS** |  N/A |  N/A | Sanboot |

### 检测模式

Bootimus 通过扫描特定文件模式来检测发行版:

**Arch Linux**:
```
/arch/boot/x86_64/vmlinuz-linux
/arch/boot/x86_64/initramfs-linux.img
```

**Fedora/RHEL/Rocky**:
```
/isolinux/vmlinuz
/isolinux/initrd.img
```

**Ubuntu Desktop (casper)**:
```
/casper/vmlinuz or /casper/vmlinuz.efi
/casper/initrd or /casper/initrd.gz or /casper/initrd.lz
/casper/filesystem.squashfs
```

**Ubuntu Server Installer**:
```
/install/vmlinuz or /install.amd/vmlinuz
/install/initrd.gz or /install.amd/initrd.gz
```

**Debian Installer**:
```
/install/vmlinuz or /install.amd/vmlinuz
/install/initrd.gz or /install.amd/initrd.gz
```

**TrueNAS SCALE**:
```
/vmlinuz
/initrd.img
/live/filesystem.squashfs
/TrueNAS-SCALE.update
```

Bootimus 通过 `TrueNAS-SCALE.update` 文件识别 SCALE，并选择专用配置文件。照常提取内核/initrd；配置文件会下载完整 ISO，并将其挂载到 `/cdrom` 供安装程序使用。ISO 无需修改，安装程序须包含 systemd 254 或更高版本。

已使用 SCALE 25.10.2.1 在配备 8 GiB 内存的 UEFI QEMU 中验证：安装到新建虚拟磁盘后，从该磁盘启动。安装期间，完整 ISO 保留在内存中。其他版本、物理硬件和 Secure Boot 尚未测试；此配置文件不适用于基于 FreeBSD 的 TrueNAS CORE。

对于此前已提取的镜像，请重新提取以替换旧的 Debian 参数，然后检查自定义启动参数。

**Proxmox VE**:
```
/boot/linux26
/boot/initrd.img
```

## 故障排查

### 提取失败

**症状**:管理面板出现 "Extraction failed" 错误

**常见原因**:
1. **ISO 损坏**:重新下载 ISO
2. **不支持的 ISO**:检查该发行版是否被支持
3. **磁盘空间**:确保有足够空间用于提取
4. **权限**:检查数据目录的文件权限

**调试**:
```bash
# Check extraction logs
docker logs bootimus | grep -i extract

# Verify ISO integrity
sha256sum ubuntu.iso

# Check disk space
df -h /data/isos/

# Test manual mount
sudo mount -o loop ubuntu.iso /mnt
ls /mnt/casper/
sudo umount /mnt
```

### Netboot 下载失败

**症状**:"Netboot download failed" 错误

**常见原因**:
1. **网络连通性**:无法访问 Debian/Ubuntu 镜像站点
2. **URL 已变更**:镜像 URL 可能已被更新
3. **Tarball 提取失败**:下载损坏

**解决方案**:
```bash
# Test mirror connectivity
curl -I https://deb.debian.org/debian/dists/trixie/main/installer-amd64/current/images/netboot/netboot.tar.gz

# Check server logs
docker logs bootimus | grep -i netboot

# Manually verify netboot URL
wget http://archive.ubuntu.com/ubuntu/dists/noble/main/installer-amd64/current/legacy-images/netboot/netboot.tar.gz
tar -tzf netboot.tar.gz | grep vmlinuz
```

### 引导菜单显示错误的镜像类型

**症状**:镜像显示 "[kernel]" 标记但不以 kernel 方法引导

**原因**:数据库和文件系统不同步

**解决方案**:
```bash
# Re-extract kernel/initrd
curl -u admin:password -X POST http://localhost:8081/api/images/extract \
  -H "Content-Type: application/json" \
  -d '{"filename": "ubuntu-24.04.iso"}'

# Or re-scan ISOs
curl -u admin:password -X POST http://localhost:8081/api/scan
```

### Live ISO 引导因 "No space left on device" 中止

**症状**:Ubuntu、Linux Mint 或其他基于 casper 的 live ISO 加载了 kernel 和 initrd,随后 `wget` 在下载 ISO 的中途失败,报错 "No space left on device"

**原因**:镜像的 kernel 命令行中没有 `root=` 参数。因此 casper 下载 ISO 所用的 initramfs 根文件系统是一个上限为客户端内存一半的 tmpfs。用 Bootimus v0.1.27 到 v0.1.82 提取的镜像,以及不含 `root=` 的自定义引导参数,都会受到影响。该消息与服务器的磁盘空间无关。

**解决方案**:
1. 在镜像的**引导参数**中加入 `root=/dev/ram0`,或者升级 Bootimus 后在镜像属性中点击 **Re-detect**,载入 profile 当前的这一行
2. 如果客户端的内存根本装不下 ISO,请把镜像切换到 **NFS Mount** 引导方法

详情参见 [Casper Live ISO 的内存要求](#casper-live-iso-的内存要求)。

### 显示需要 Netboot 但没有下载按钮

**症状**:镜像显示 "Netboot Required" 但没有下载按钮

**原因**:未配置 Netboot URL 或检测失败

**解决方案**:
```bash
# Check image details
curl -u admin:password http://localhost:8081/api/images | jq '.data[] | select(.filename=="debian-13.2.0-amd64-netinst.iso")'

# Verify netboot_required and netboot_url fields
# If netboot_url is empty, the ISO detection may have failed

# Try re-extracting
curl -u admin:password -X POST http://localhost:8081/api/images/extract \
  -H "Content-Type: application/json" \
  -d '{"filename": "debian-13.2.0-amd64-netinst.iso"}'
```

## 下一步

-  查看 [管理控制台指南](admin.md) 管理镜像
-  阅读 [部署指南](deployment.md) 进行存储配置
-  配置 [DHCP 服务器](dhcp.md) 实现 PXE 引导
-  设置 [客户端管理](clients.md) 进行访问控制
