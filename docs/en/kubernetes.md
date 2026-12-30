# Kubernetes

Bootimus can network-boot machines into an operating system made for Kubernetes. There are two ways to use it, both on the **Kubernetes** page:

- **Sidero Omni**: paste the PXE link that Omni gives you and choose machines. They join Omni by themselves, and Omni does the rest.
- **Your own clusters**: upload the machine configs you made for Talos Linux or Flatcar Container Linux, and Bootimus gives each machine the right one.

Bootimus only boots the machines. It does not create, upgrade or watch over clusters.

## Node Images

A **node image** is the kernel and initramfs that machines boot. Bootimus keeps its own copy, so machines can start while the place it came from is offline.

There are two ways to add one with **Add Node Image**:

| Tab | For | What you enter |
|-----|-----|----------------|
| **PXE link** | Omni, or any Talos image from an Image Factory | The link. Bootimus reads the version, processor type and factory from it, then starts the download |
| **Other image** | Clusters with your own configs | The provider (Talos or Flatcar), a version, and a schematic ID or release channel. Then click **Download** |

Downloads run in the background: you can leave the page, and the title bar shows their progress. The **State** column shows whether an image is downloading, ready or failed, and why it failed.

Links work for 64-bit Intel and AMD machines (amd64) and for ARM machines (arm64), and with a factory that you host yourself. Images added under **Other image** are for amd64.

## Boot Machines into Sidero Omni

> **Not yet tested against a real Omni account.** In virtual machines, with BIOS and with UEFI, a real Talos v1.15.0 image booted and connected to a stand-in for Omni. If you use Omni, please [tell us how it went](https://github.com/garybowers/bootimus/issues).

### Before you start

- The machines must be able to reach Omni, usually over the internet. The image itself comes from Bootimus, but registering does not work offline.
- Turn Secure Boot off on the machines. Secure Boot images are not supported yet, and Bootimus refuses their links.
- The machines must [network-boot from Bootimus](dhcp.md).

### Steps

1. In Omni, choose **Download Installation Media**, then the Talos version, bare metal, and the processor type of your machines. Copy the link called **PXE boot (iPXE script)**. It looks like `https://pxe.factory.talos.dev/pxe/<id>/v1.15.0/metal-amd64`.
2. In Bootimus, open **Kubernetes**, click **Add Node Image** and paste the link. If the factory has to build the image first, reading the link can take up to 2 minutes. The image is about 115 MB.
3. When its state is **Ready**, click **Boot Machines**. Tick machines that Bootimus knows, or type the MAC addresses of others. You can wake machines that are off with Wake-on-LAN.
4. Start the machines from the network, or restart them. They register with Omni and appear there.
5. In Omni, add them to a cluster. Omni installs Talos on their disks and restarts them.

If the state does not say **Joins by itself: join token included**, the link did not come from Omni. You can still use that image in a cluster of your own.

Only the machines you choose boot into Omni. Bootimus refuses a machine that belongs to a cluster here, is disabled, or has an unattended install or a disk imaging job waiting or running, and shows the reason next to it. A next-boot image that you had set for a chosen machine is dropped.

### What the states mean

**Omni Machines** lists the machines you chose:

| State | Meaning |
|-------|---------|
| **Waiting for network boot** | The machine gets the image the next time it starts from the network |
| **Not started in time** | It did not start within 24 hours, so it gets the normal boot menu again. Click **Boot into Omni Again** |
| **Booted into Omni** | Bootimus sent the whole image. Look for the machine in Omni |
| **Installed** | The machine has started from the network again since then. The boot menu now starts its own disk first |

Bootimus does not talk to Omni, so these states only show what Bootimus itself has seen.

- **Boot into Omni Again** repeats the first step at the next network boot. Omni decides what happens to the disk.
- **Mark Installed** makes the machine start from its own disk without waiting for another network boot. Bootimus then no longer gives it the image.
- **Remove** stops booting the machine into Omni. At its next network boot it gets the normal boot menu, or the image you set for it. Bootimus does not start an install or imaging task from a deployment profile on it. A machine that has registered stays in Omni until you remove it there.

### With a boot menu password

Chosen machines and nodes of your own clusters boot their image even while the [boot menu is locked](boot-passwords.md). Once Talos is installed, they get the locked menu at a network boot like every other machine. To let them go on to their own disk without anyone there, turn on **Default to local disk on the locked menu** and set a timeout, or make the disk the first boot device.

### If a machine restarts too early

A machine that restarts before Omni has installed Talos has nothing on its disk to start from.

- **UEFI**: Bootimus cannot tell that the disk is empty. Click **Boot into Omni Again**, then restart the machine.
- **BIOS**: the machine goes back to Omni by itself, for up to 24 hours after you chose it.

### Update to a newer version

Click **Update** next to the image and paste a new link. Machines keep booting the old copy until the new one is complete, and then the old files are deleted. The new link must be for the same processor type and, for an image that joins Omni, also come from Omni.

This changes what machines boot from the network. Upgrade machines that are already installed in Omni.

### Keep the link secret

**Anyone who has the link can add machines to your Omni account.** Treat it like a password.

- Bootimus shows that a join token is present, but never the token, the link or the schematic ID of an image that joins by itself. They are also kept out of the logs, the audit log and webhooks.
- Under **Other image** you type the schematic ID yourself. Until the download has shown that the image holds no join settings, only administrators can see that ID. If it does hold them, nobody can see it any more. So for images from Omni, use the link.
- The join token is stored in the Bootimus database, because machines need it to boot. Keep the database and its backups private.
- A login in the link, which some private factories use, is used for the download only and never stored. If you retry later, Bootimus may ask you to paste the link again.
- Only the machines you chose get the boot script and the image. As with any PXE server, a device on your network that copies the MAC address of such a machine could get them too, and with them the join token. This is possible for up to 24 hours after you chose the machine, even if Talos is already installed. Click **Mark Installed** once it is, and Bootimus stops giving them out at once.

If a link leaks, replace the join token in Omni, then update the image with a new link.

### Not supported yet

- Secure Boot images.
- Omni's API. Bootimus cannot list your Omni images or show the state of a machine in Omni.
- Choosing machines with [enrolment rules](deployment-profiles.md), and command-line commands.

## Your Own Clusters

Here you make the machine configs yourself, for example with `talosctl gen config`, and Bootimus gives them to the machines.

1. Add a node image and download it.
2. Under **Clusters**, click **Add Cluster**. Choose the node image and, if you like, a default install disk and extra kernel parameters.
3. Click **Configure** and paste or upload the control plane and worker configs: Talos machine configs (YAML) or Ignition (JSON) for Flatcar. **Load template** gives you an outline to fill in.
4. Under **Cluster Nodes**, choose the cluster and click **Add Node**. Enter the MAC address and role. The install disk and the config patch are optional.
5. Start the machine from the network within 24 hours. It boots the image and fetches its config from Bootimus.

At its next network boot the machine counts as installed, and the boot menu then starts its own disk first. **Reinstall** boots it into the image with its config again.

These placeholders are filled in for each machine, in the configs and in the config patch:

| Placeholder | Value |
|-------------|-------|
| `{{MAC}}` | MAC address |
| `{{HOSTNAME}}` | The client's name, or `node-` and the last six digits of the MAC address |
| `{{INSTALL_DISK}}` | The node's install disk, or the cluster's default |
| `{{CLUSTER_NAME}}` | Name of the cluster |
| `{{SERVER_ADDR}}` | Address of Bootimus |

For Talos, Bootimus also sets the hostname and the install disk in the config. The config patch is YAML that is merged over the result.

A config is only given out to a machine that you added, with a random key that is valid for 24 hours. If Bootimus has a hardware inventory of the machine, its UUID must match too. Configs hold the secrets of your cluster and are sent over plain HTTP, so keep the boot network private.

A machine belongs to a cluster here or boots into Omni, never both. Remove it from one before you add it to the other.

## Webhooks

Both ways send the same webhook events, which you turn on under **Settings → Webhook**: `node.approved` when you choose a machine, `node.install_started` when it has loaded the image or its config, and `node.install_completed` at its next network boot.

## Multiple Sites

Node images, clusters and nodes are not copied to [replicas](multi-site.md). Boot these machines from the primary.

## API

| Method | Endpoint | Description |
|--------|----------|-------------|
| `GET` | `/api/node-images` | List node images. The schematic ID is left out for images that join by themselves |
| `POST` | `/api/node-images/import` | Add an image from a link: `{url, name}`, or update one: `{url, id}`. Starts the download |
| `POST` | `/api/node-images` | Add an image by version: `{name, provider, version, image_ref}` |
| `POST` | `/api/node-images/download?id=<id>` | Download an image in the background |
| `DELETE` | `/api/node-images/delete?id=<id>` | Delete an image and its files. Refused while a cluster uses it or a machine is waiting to boot it |
| `GET` | `/api/node-images/nodes?id=<id>` | Machines that boot into an image by themselves; leave out `id` for all |
| `POST` | `/api/node-images/nodes/assign` | Choose machines: `{node_image_id, macs, reboot}`. Answers with a result for each machine |
| `GET` / `POST` | `/api/clusters` | List or add clusters |
| `PUT` / `DELETE` | `/api/clusters/update?id=<id>`, `/api/clusters/delete?id=<id>` | Change or delete a cluster |
| `GET` / `POST` | `/api/clusters/config?id=<id>` | Which configs a cluster has, or save them: `{control_plane_config, worker_config}` |
| `GET` | `/api/clusters/nodes?id=<id>` | Nodes of a cluster |
| `POST` | `/api/clusters/nodes/assign` | Add a node: `{mac, cluster_id, role, install_disk, config_patch, reboot}` |
| `POST` | `/api/clusters/nodes/reinstall`, `/mark-installed`, `/unassign` | Boot a machine into its image again, mark it installed, or remove it: `{mac}`. Also for Omni machines |
