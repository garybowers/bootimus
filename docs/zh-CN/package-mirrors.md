# 软件包镜像

Bootimus 可以保存 Linux 软件源的本地副本,并决定其更新何时到达您的机器。它支持 **pacman**(Arch Linux)、**apt**(Debian、Ubuntu)和 **rpm**(Fedora、RHEL、openSUSE)软件源。内置了 Arch、Debian、Ubuntu 和 Fedora 的现成设置,也可以添加采用这些格式的任何其他软件源。

不会自动同步任何内容。只有在您启动同步时镜像才会下载,除非您为它设置了计划。

## 工作原理

- **同步**会复制上游的新软件包并创建一个**快照**,即软件源在那一刻的确切状态。如果没有变化,则不会创建快照。
- **通道**是机器所指向的地址。每个通道使用一个快照,其机器只能看到其中的软件包。
- **发布**快照(Promote)会把通道切换到该快照。更新就是这样发布的。

新镜像有两个通道:

| 通道 | 行为 |
|------|------|
| `testing` | 每次同步后切换到新快照 |
| `stable` | 在您发布快照之前为空,之后只有再次发布时才会切换 |

您可以按需调整:添加和删除通道,并为每个通道选择是否跟随新快照。

多个快照共有的软件包只存储一份,因此额外的快照只占用变更部分的空间。

## 快速开始

1. 打开 **Package Mirrors**,点击 **Add Mirror**。
2. 选择发行版。所有设置都可以修改。
3. 点击 **Check Size** 查看下载大小,然后点击 **Save**。
4. 点击 **Sync Now**。可以随时停止同步,下一次会从停止处继续。
5. 点击 `stable` 旁边的 **Promote**。这一步很容易遗漏:在此之前 `stable` 为空,使用它的机器会收到"未找到"(404) 错误。页面会提示哪些通道仍为空。
6. 在通道上点击 **Machine Setup**,把设置复制到您的机器。

命令行方式:

```bash
bootimus mirror presets
bootimus mirror add arch --preset arch
bootimus mirror plan arch
bootimus mirror sync arch
bootimus mirror promote arch stable
bootimus mirror client-config arch stable
```

这些命令使用与服务器相同的配置(`--data-dir`、`--config` 或环境变量),并且可以在服务器运行时执行。

## 暂缓更新

```bash
bootimus mirror sync arch                      # testing 获得新软件包,stable 不变
bootimus mirror compare arch stable testing    # 将会有哪些变化
bootimus mirror promote arch stable testing    # 发布已测试的内容
bootimus mirror rollback arch stable           # 回到上一个快照
```

回滚会改变通道提供的内容。已经安装较新软件包的机器会保留它们,直到执行降级,例如 `pacman -Syuu` 或 `dnf distro-sync`;apt 则需要指定或固定旧版本。

当存在更新的快照时,网页会将通道标记为 **Behind**,**Compare with Latest** 会列出将发生变化的软件包。

## 内置预设

| 预设 | 内容 | 大致大小 |
|------|------|----------|
| `arch` | core、extra、multilib | 115 GB |
| `debian-13`、`debian-12` | amd64 的 main、contrib、non-free、non-free-firmware | 122 GB、97 GB |
| `debian-13-security`、`debian-12-security` | 安全更新 | 18 GB、19 GB |
| `ubuntu-26.04`、`ubuntu-24.04` | amd64 的发布版、更新和安全更新 | 320 GB、555 GB |
| `fedora-44`、`fedora-43` | x86_64 的 Everything 和更新 | 188 GB、193 GB |

以上大小针对单个快照,并会随时间增长。**Check Size** 给出当前数值。要节省空间,请移除不需要的组件、suite 或软件源。

Debian 在单独的软件源中发布安全更新,因此请把其安全预设添加为第二个镜像。

## 其他发行版和软件源

在表单中选择 **Another distribution or repository…**,或在命令行中指定设置:

```bash
bootimus mirror add docker --format apt \
  --upstream https://download.docker.com/linux/debian \
  --repo trixie --component stable --arch amd64 \
  --verify --key-file docker.asc

bootimus mirror add rocky-9 --format rpm \
  --upstream https://dl.rockylinux.org/pub/rocky \
  --repo '9/BaseOS/{arch}/os' --repo '9/AppStream/{arch}/os' --arch x86_64
```

| 设置 | pacman | apt | rpm |
|------|--------|-----|-----|
| 软件源 | 软件源名称,例如 `core` | Suite,例如 `trixie` | URL 下的路径;`{arch}` 会自动替换 |
| 组件 | - | 例如 `main` | - |
| 软件源就在该 URL | - | `./` | `/` |
| 布局 | 软件源所在位置,默认 `{repo}/os/{arch}` | - | - |

后面的上游 URL 为备用,在前面的失败时按顺序使用。

### 共享预设

**Export Preset**(或 `bootimus mirror export <name>`)会把镜像的设置写入 JSON 文件。在另一台服务器的表单中加载它,或使用 `bootimus mirror add <name> --file preset.json`。

预设也可以在发行版 Profile 的 `package_mirrors` 列表中发布。它们会与内置预设一起出现在表单中,官方 Profile 中的预设则通过 **Check for Updates** 获取。参见[发行版 Profile](distro-profiles.md#软件包镜像预设)。

## 签名

机器使用自己的密钥检查签名,与使用官方镜像时完全一样。Bootimus 不会重新签名。它也可以在同步时检查签名,以便在发布之前发现被篡改的上游:

| 格式 | 同步时检查的内容 |
|------|------------------|
| pacman | 每个软件包的签名。对于 Arch,打包者的密钥来自 `archlinux-keyring`,并且必须由发行版的至少三个主密钥认证 |
| apt | 索引的签名,索引包含每个软件包的校验和 |
| rpm | 索引的签名(如果上游提供) |

Arch、Debian 和 Ubuntu 预设已启用此功能。**Fedora 不对其软件源索引签名**,因此同步依赖 HTTPS 和校验和,由机器检查每个软件包的签名。每次下载都会与索引中的校验和进行比较。

如果检查失败,同步也会失败,所有通道都保持在当前快照。

## 设置

| 设置 | CLI 参数 | 默认值 | 含义 |
|------|----------|--------|------|
| Storage location | `--location` | `default` | 文件的存放位置,见[存储](#存储)。之后可用 **Move** 或 `bootimus mirror move` 更改 |
| Automatic sync | `--schedule` | 关闭 | Cron 计划,例如 `0 3 * * 1`;留空表示仅手动 |
| Snapshots to keep | `--keep` | 4 | 同步后删除较旧的快照,通道使用的除外;`0` 表示全部保留 |
| Disk space to leave free | `--min-free` | 20 GB | 会占用这部分空间的同步不会启动 |
| Parallel downloads | `--parallel` | 6 | 并行下载数 |
| Download limit | `--bandwidth` | 无 | 单位为 Mbit/s |
| Accept an expired index | `--allow-expired` | 关闭 | 用于不再更新的 apt suite |
| Serve this mirror | `--enabled` | 开启 | 关闭后不再提供该镜像,也不执行其计划 |

使用 **Edit** 或 `bootimus mirror set <name>` 进行修改。

## 存储

除非您选择其他位置,否则镜像存放在数据目录的 `mirrors/` 中。它们可能很大,因此每个镜像都可以放在自己的磁盘或文件夹中。

在 Package Mirrors 页面的 **Storage** 下点击 **Add Storage Location**,然后在添加镜像时选择该位置。每个位置都会显示可用空间。命令行方式:

```bash
bootimus mirror location add big-disk /mnt/big/mirrors
bootimus mirror location list
bootimus mirror add debian --preset debian-13 --location big-disk
```

- 如果上级文件夹存在,Bootimus 会创建该文件夹。它不能与数据目录、ISO 目录、引导加载程序目录或其他存储位置重叠。
- 在 Docker 中,请先将磁盘挂载到容器,例如 `-v /mnt/big:/big`,并使用容器内的路径。
- `--mirrors-dir` 可将默认位置本身放到[另一块磁盘](deployment.md#单独的-iso-目录和引导加载程序目录)上。
- 备份包含设置,但不包含已下载的软件包。

### 移动镜像

在镜像上点击 **Move**,或运行 `bootimus mirror move debian big-disk`。移动期间机器可以继续安装。复制到另一块磁盘时会检查每个软件包的校验和,只有新副本完整后才会删除旧副本。如果中途停止,镜像会留在原处。

### 磁盘缺失时

Bootimus 会在存储位置中留下小的标记文件。如果这些文件不存在(例如磁盘未挂载),同步会报错停止,而不会写满其下层的磁盘;在磁盘恢复之前,机器会收到错误。

如果磁盘现在挂载在其他位置,请用 **Edit** 或 `bootimus mirror location set big-disk /new/path` 修改该位置。如果磁盘已丢失,请使用 `--take-over` 将该位置指向一个空文件夹并重新同步。这会创建新的快照,未跟随新快照的通道需要重新发布。

### 使用 NAS

像挂载其他磁盘一样,在服务器上挂载 NFS 或 SMB 共享,然后将其中的文件夹添加为存储位置:

```bash
mount -t nfs4 192.168.1.20:/export /mnt/nas
bootimus mirror location add nas /mnt/nas/mirrors
```

在 Docker 中,请让 Docker 挂载共享。使用 `-v nas:/nas` 启动容器,并将 `/nas/mirrors` 用作文件夹:

```bash
docker volume create -d local -o type=nfs4 -o o=addr=192.168.1.20,rw -o device=:/export nas
bootimus mirror location add nas /nas/mirrors
```

- 共享上只存放镜像。请将数据目录保留在本地磁盘上,因为其中的 SQLite 数据库在网络共享上无法可靠工作。
- Bootimus 必须对共享有写入权限。对于 SMB,请使用运行 Bootimus 的账户的 `uid` 进行挂载。
- 如果 NAS 停止响应,其中的镜像会在几秒后返回错误,存放在其他位置的镜像则继续工作。NAS 恢复后,一切会自动继续,无需重启。已在进行的同步或移动会等待 NAS。

## 地址

镜像通过引导端口以 HTTP 提供,无需登录:

```
http://<server>:8080/mirror/<name>/<channel>/
http://<server>:8080/mirror/<name>/snapshot-<id>/
```

第二种形式始终提供同一个快照,适用于需要可重复的构建。

## 无人值守安装

[自动安装文件](auto-install.md)可以从镜像安装,这样新机器一开始就使用您发布的软件包。

**Debian (preseed)**

```
d-i mirror/country string manual
d-i mirror/http/hostname string {{SERVER_ADDR}}:{{SERVER_PORT}}
d-i mirror/http/directory string /mirror/debian-13/stable
d-i mirror/http/proxy string
```

**Ubuntu (autoinstall)**

```yaml
apt:
  geoip: false
  mirror-selection:
    primary:
      - uri: "{{SERVER_URL}}/mirror/ubuntu-24.04/stable"
  security:
    - arches: [amd64]
      uri: "{{SERVER_URL}}/mirror/ubuntu-24.04/stable"
```

**Fedora (kickstart)**

```
url --url={{SERVER_URL}}/mirror/fedora-44/stable/releases/44/Everything/x86_64/os/
repo --name=updates --baseurl={{SERVER_URL}}/mirror/fedora-44/stable/updates/44/Everything/x86_64/
```

要为不同的机器组提供不同的通道,请在每个客户端组上设置一个[变量](auto-install.md#变量),例如 `channel`,并用 `{{VAR.channel}}` 代替 `stable`。

## 限制

- 通道以整个快照为单位切换。不支持只暂缓单个软件包,也不支持在若干天后自动发布。
- [副本](multi-site.md)不会复制镜像。
- 不镜像 apt 的 `Contents` 索引(由 `apt-file` 使用)。
