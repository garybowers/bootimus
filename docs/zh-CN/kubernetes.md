# Kubernetes

Bootimus 可以通过网络把机器启动到为 Kubernetes 设计的操作系统中。有两种方式,都在 **Kubernetes** 页面上:

- **Sidero Omni**:粘贴 Omni 提供的 PXE 链接并选择机器。它们会自行加入 Omni,其余工作由 Omni 完成。
- **自有集群**:上传您为 Talos Linux 或 Flatcar Container Linux 编写的机器配置,Bootimus 会把对应的配置交给每台机器。

Bootimus 只负责启动机器,不会创建、升级或监控集群。

## 节点镜像

**节点镜像**是机器启动所用的内核和 initramfs。Bootimus 保存自己的副本,因此即使来源处于离线状态,机器也能启动。

**Add Node Image** 提供两种添加方式:

| 标签页 | 适用于 | 需要输入的内容 |
|--------|--------|----------------|
| **PXE link** | Omni,或 Image Factory 的任何 Talos 镜像 | 链接。Bootimus 会从中读取版本、处理器类型和 factory 地址,然后开始下载 |
| **Other image** | 使用自有配置的集群 | 提供方(Talos 或 Flatcar)、版本,以及 schematic ID 或发布通道。然后点击 **Download** |

下载在后台运行:您可以离开页面,标题栏会显示进度。**State** 列显示镜像是正在下载、已就绪还是失败,以及失败原因。

链接适用于 64 位 Intel 和 AMD 机器 (amd64) 以及 ARM 机器 (arm64),也支持您自行托管的 factory。通过 **Other image** 添加的镜像适用于 amd64。

## 启动机器进入 Sidero Omni

> **尚未用真实的 Omni 账户测试过。** 在采用 BIOS 和 UEFI 的虚拟机中,真实的 Talos v1.15.0 镜像已成功启动并连接到模拟的 Omni。如果您使用 Omni,请[告诉我们结果如何](https://github.com/garybowers/bootimus/issues)。

### 开始之前

- 机器必须能够访问 Omni,通常是通过互联网。镜像本身来自 Bootimus,但注册无法离线进行。
- 请在机器上关闭 Secure Boot。暂不支持 Secure Boot 镜像,Bootimus 会拒绝此类链接。
- 机器必须[从 Bootimus 进行网络启动](dhcp.md)。

### 步骤

1. 在 Omni 中选择 **Download Installation Media**,然后选择 Talos 版本、裸机 (bare metal) 和机器的处理器类型。复制名为 **PXE boot (iPXE script)** 的链接,形如 `https://pxe.factory.talos.dev/pxe/<id>/v1.15.0/metal-amd64`。
2. 在 Bootimus 中打开 **Kubernetes**,点击 **Add Node Image** 并粘贴链接。如果 factory 需要先构建镜像,读取链接最多可能需要 2 分钟。镜像约 115 MB。
3. 状态变为 **Ready** 后,点击 **Boot Machines**。勾选 Bootimus 已知的机器,或输入其他机器的 MAC 地址。可以通过 Wake-on-LAN 唤醒已关机的机器。
4. 从网络启动这些机器,或重新启动它们。它们会向 Omni 注册并显示在那里。
5. 在 Omni 中将它们加入集群。Omni 会在它们的磁盘上安装 Talos 并重新启动它们。

如果状态中没有 **Joins by itself: join token included**,说明该链接不是来自 Omni。您仍可在自有集群中使用该镜像。

只有您选择的机器会启动进入 Omni。如果机器在此处属于某个集群、已被禁用,或有无人值守安装或磁盘镜像任务正在等待或进行,Bootimus 会拒绝它,并在旁边显示原因。您之前为所选机器设置的下次启动镜像会被取消。

### 状态的含义

**Omni Machines** 列出您选择的机器:

| 状态 | 含义 |
|------|------|
| **Waiting for network boot** | 机器下次从网络启动时会获得镜像 |
| **Not started in time** | 它未在 24 小时内启动,因此又会得到普通启动菜单。请点击 **Boot into Omni Again** |
| **Booted into Omni** | Bootimus 已发送完整镜像。请在 Omni 中查找该机器 |
| **Installed** | 此后机器又从网络启动过一次。启动菜单现在会优先启动它自己的磁盘 |

Bootimus 不与 Omni 通信,因此这些状态只反映 Bootimus 自己看到的情况。

- **Boot into Omni Again** 会在下次网络启动时重复第一步。磁盘如何处理由 Omni 决定。
- **Mark Installed** 让机器从自己的磁盘启动,无需等待下一次网络启动。此后 Bootimus 不再向它提供镜像。
- **Remove** 不再让机器启动进入 Omni。下次从网络启动时,它会得到普通启动菜单,或您为它设置的镜像。Bootimus 不会在它上面启动部署配置文件中的安装或磁盘镜像任务。已注册的机器会保留在 Omni 中,直到您在那里将其移除。

### 设置了启动菜单密码时

即使[启动菜单已锁定](../en/boot-passwords.md),所选机器和自有集群的节点也会启动其镜像。Talos 安装完成后,它们从网络启动时会像其他机器一样看到锁定的菜单。若要让它们在无人操作时进入自己的磁盘,请启用 **Default to local disk on the locked menu** 并设置超时,或将磁盘设为第一启动设备。

### 如果机器过早重新启动

如果机器在 Omni 安装 Talos 之前重新启动,其磁盘上没有可启动的内容。

- **UEFI**:Bootimus 无法得知磁盘是空的。请点击 **Boot into Omni Again**,然后重新启动机器。
- **BIOS**:在您选择该机器后的 24 小时内,它会自行回到 Omni。

### 更新到较新版本

点击镜像旁边的 **Update** 并粘贴新链接。新副本下载完成之前,机器继续启动旧副本,之后旧文件会被删除。新链接必须适用于相同的处理器类型;对于会加入 Omni 的镜像,新链接也必须来自 Omni。

这改变的是机器从网络启动的内容。已安装的机器请在 Omni 中升级。

### 妥善保管链接

**任何拥有该链接的人都能向您的 Omni 账户添加机器。** 请像对待密码一样对待它。

- Bootimus 会显示存在加入令牌,但绝不显示令牌、链接,也不显示会自行加入的镜像的 schematic ID。它们也不会出现在日志、审计日志和 webhook 中。
- 在 **Other image** 中,您需要自己输入 schematic ID。在下载确认镜像不含加入设置之前,只有管理员能看到该 ID。如果镜像含有加入设置,此后任何人都看不到它。因此,对于来自 Omni 的镜像,请使用链接。
- 加入令牌保存在 Bootimus 数据库中,因为机器启动时需要它。请妥善保管数据库及其备份。
- 某些私有 factory 会在链接中包含登录凭据。它仅用于下载,绝不保存。如果您稍后重试,Bootimus 可能会要求您重新粘贴链接。
- 只有您选择的机器会获得启动脚本和镜像。与任何 PXE 服务器一样,网络中复制了此类机器 MAC 地址的设备也可能获得它们,并由此获得加入令牌。在您选择该机器后的 24 小时内都有这种可能,即使 Talos 已经安装。安装完成后请点击 **Mark Installed**,Bootimus 会立即停止提供它们。

如果链接泄露,请在 Omni 中更换加入令牌,然后用新链接更新镜像。

### 暂不支持

- Secure Boot 镜像。
- Omni 的 API。Bootimus 无法列出您的 Omni 镜像,也无法显示机器在 Omni 中的状态。
- 通过注册规则选择机器,以及命令行命令。

## 自有集群

在这种方式下,您自行编写机器配置(例如使用 `talosctl gen config`),由 Bootimus 交给机器。

1. 添加节点镜像并下载。
2. 在 **Clusters** 下点击 **Add Cluster**。选择节点镜像,并可按需设置默认安装磁盘和额外的内核参数。
3. 点击 **Configure**,粘贴或上传控制平面和 worker 的配置:Talos 机器配置 (YAML),或用于 Flatcar 的 Ignition (JSON)。**Load template** 会提供可填写的模板。
4. 在 **Cluster Nodes** 下选择集群并点击 **Add Node**。输入 MAC 地址和角色。安装磁盘和配置补丁为可选项。
5. 在 24 小时内从网络启动机器。它会启动镜像并从 Bootimus 获取配置。

机器下次从网络启动时即视为已安装,此后启动菜单会优先启动它自己的磁盘。**Reinstall** 会让它带着配置再次启动到镜像。

以下占位符会在配置和配置补丁中按机器填写:

| 占位符 | 值 |
|--------|----|
| `{{MAC}}` | MAC 地址 |
| `{{HOSTNAME}}` | 客户端名称,或 `node-` 加 MAC 地址的最后六位 |
| `{{INSTALL_DISK}}` | 节点的安装磁盘,或集群的默认值 |
| `{{CLUSTER_NAME}}` | 集群名称 |
| `{{SERVER_ADDR}}` | Bootimus 的地址 |

对于 Talos,Bootimus 还会在配置中设置主机名和安装磁盘。配置补丁是合并到结果之上的 YAML。

配置只会交给您添加的机器,并使用有效期为 24 小时的随机密钥。如果 Bootimus 有该机器的硬件清单,其 UUID 也必须匹配。配置包含集群的机密信息,并通过未加密的 HTTP 发送,因此请保持启动网络私有。

一台机器要么在此处属于某个集群,要么启动进入 Omni,不能两者兼有。请先将其从一处移除,再添加到另一处。

## Webhook

两种方式发送相同的 webhook 事件,可在 **Settings → Webhook** 中启用:选择机器时发送 `node.approved`,机器加载镜像或配置后发送 `node.install_started`,下次网络启动时发送 `node.install_completed`。

## 多站点

节点镜像、集群和节点不会复制到[副本](multi-site.md)。请从主服务器启动这些机器。

## API

| 方法 | Endpoint | 描述 |
|------|----------|------|
| `GET` | `/api/node-images` | 列出节点镜像。对于自行加入的镜像,不返回 schematic ID |
| `POST` | `/api/node-images/import` | 通过链接添加镜像:`{url, name}`,或更新镜像:`{url, id}`。会开始下载 |
| `POST` | `/api/node-images` | 按版本添加镜像:`{name, provider, version, image_ref}` |
| `POST` | `/api/node-images/download?id=<id>` | 在后台下载镜像 |
| `DELETE` | `/api/node-images/delete?id=<id>` | 删除镜像及其文件。有集群正在使用或有机器等待启动它时会被拒绝 |
| `GET` | `/api/node-images/nodes?id=<id>` | 启动到自行加入的镜像的机器;省略 `id` 则列出全部 |
| `POST` | `/api/node-images/nodes/assign` | 选择机器:`{node_image_id, macs, reboot}`。返回每台机器的结果 |
| `GET` / `POST` | `/api/clusters` | 列出或添加集群 |
| `PUT` / `DELETE` | `/api/clusters/update?id=<id>`、`/api/clusters/delete?id=<id>` | 修改或删除集群 |
| `GET` / `POST` | `/api/clusters/config?id=<id>` | 集群拥有哪些配置,或保存配置:`{control_plane_config, worker_config}` |
| `GET` | `/api/clusters/nodes?id=<id>` | 集群的节点 |
| `POST` | `/api/clusters/nodes/assign` | 添加节点:`{mac, cluster_id, role, install_disk, config_patch, reboot}` |
| `POST` | `/api/clusters/nodes/reinstall`、`/mark-installed`、`/unassign` | 让机器再次启动到其镜像、标记为已安装或移除:`{mac}`。也适用于 Omni 机器 |
