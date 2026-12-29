# Package Mirrors

Bootimus can keep local copies of Linux package repositories and decide when their updates reach your machines. It works with **pacman** (Arch Linux), **apt** (Debian, Ubuntu) and **rpm** (Fedora, RHEL, openSUSE) repositories. Ready-made settings are included for Arch, Debian, Ubuntu and Fedora, and you can add any other repository in one of those formats.

Nothing syncs by itself. A mirror only downloads when you start a sync, unless you give it a schedule.

## How It Works

- A **sync** copies the packages that are new upstream and creates a **snapshot**: the exact state of the repository at that moment. If nothing changed, no snapshot is created.
- A **channel** is what machines point at. Each channel uses one snapshot, and its machines only see the packages in it.
- **Promoting** a snapshot moves a channel to it. That is how updates are released.

New mirrors have two channels:

| Channel | Behaviour |
|---------|-----------|
| `testing` | Moves to every new snapshot after a sync |
| `stable` | Empty until you promote a snapshot, and only moves when you promote again |

You can rename this scheme to suit you: add and delete channels, and choose for each one whether it follows new snapshots.

Packages shared by several snapshots are stored once, so extra snapshots only take up the space of what changed.

## Quick Start

1. Open **Package Mirrors** and click **Add Mirror**.
2. Choose a distribution. Every setting can be changed.
3. Click **Check Size** to see how much would be downloaded, then **Save**.
4. Click **Sync Now**. You can stop a sync at any time; the next one carries on from where it stopped.
5. Click **Promote** next to `stable`. This step is easy to miss: until you do it, `stable` is empty and machines that use it get a "not found" (404) error. The page tells you which channels are still empty.
6. Click **Machine Setup** on a channel and copy the settings to your machines.

The same from the command line:

```bash
bootimus mirror presets
bootimus mirror add arch --preset arch
bootimus mirror plan arch
bootimus mirror sync arch
bootimus mirror promote arch stable
bootimus mirror client-config arch stable
```

The commands use the same configuration as the server (`--data-dir`, `--config` or environment variables) and can run while it is running.

## Holding Updates Back

```bash
bootimus mirror sync arch                      # testing gets the new packages, stable does not
bootimus mirror compare arch stable testing    # what would change
bootimus mirror promote arch stable testing    # release what was tested
bootimus mirror rollback arch stable           # go back to the previous snapshot
```

A rollback changes what the channel offers. Machines that already installed the newer packages keep them until they are told to downgrade, for example with `pacman -Syuu` or `dnf distro-sync`; apt needs the older versions to be named or pinned.

The web page marks a channel **Behind** when a newer snapshot exists, and **Compare with Latest** lists the packages that would change.

## Included Presets

| Preset | Contents | Approximate size |
|--------|----------|------------------|
| `arch` | core, extra, multilib | 115 GB |
| `debian-13`, `debian-12` | main, contrib, non-free, non-free-firmware for amd64 | 122 GB, 97 GB |
| `debian-13-security`, `debian-12-security` | Security updates | 18 GB, 19 GB |
| `ubuntu-26.04`, `ubuntu-24.04` | Release, updates and security for amd64 | 320 GB, 555 GB |
| `fedora-44`, `fedora-43` | Everything and updates for x86_64 | 188 GB, 193 GB |

The sizes are for one snapshot and grow over time. **Check Size** gives the current figure. To save space, remove components, suites or repositories you do not need.

Debian publishes security updates in a separate repository, so add its security preset as a second mirror.

## Other Distributions and Repositories

Choose **Another distribution or repository…** in the form, or pass the settings on the command line:

```bash
bootimus mirror add docker --format apt \
  --upstream https://download.docker.com/linux/debian \
  --repo trixie --component stable --arch amd64 \
  --verify --key-file docker.asc

bootimus mirror add rocky-9 --format rpm \
  --upstream https://dl.rockylinux.org/pub/rocky \
  --repo '9/BaseOS/{arch}/os' --repo '9/AppStream/{arch}/os' --arch x86_64
```

| Setting | pacman | apt | rpm |
|---------|--------|-----|-----|
| Repositories | Repository names, such as `core` | Suites, such as `trixie` | Paths under the URL; `{arch}` is filled in |
| Components | - | Such as `main` | - |
| Repository at the URL itself | - | `./` | `/` |
| Layout | Where a repository sits, `{repo}/os/{arch}` by default | - | - |

Later upstream URLs are fallbacks, used in order when an earlier one fails.

### Sharing Presets

**Export Preset** (or `bootimus mirror export <name>`) writes a mirror's settings to a JSON file. Load it in the form on another server, or use `bootimus mirror add <name> --file preset.json`.

Presets can also be published in a distro profile, in its `package_mirrors` list. They are then offered in the form next to the included ones, and presets in the official profiles arrive through **Check for Updates**. See [Distro Profiles](distro-profiles.md#package-mirror-presets).

## Signatures

Machines check signatures with their own keys, exactly as they do with the official mirrors. Bootimus does not re-sign anything. It can also check them while syncing, so a tampered upstream is noticed before anything is published:

| Format | What is checked while syncing |
|--------|-------------------------------|
| pacman | The signature of every package. For Arch, the packagers' keys come from `archlinux-keyring` and must be certified by at least three of the distribution's master keys |
| apt | The signature on the index, which covers the checksum of every package |
| rpm | The signature on the index, if the upstream provides one |

The Arch, Debian and Ubuntu presets have this switched on. **Fedora does not sign its repository index**, so for Fedora the sync relies on HTTPS and checksums, and the machines check the signature of each package. Every download is always compared with the checksum in the index.

If a check fails, the sync fails and every channel stays on its current snapshot.

## Settings

| Setting | CLI flag | Default | Meaning |
|---------|----------|---------|---------|
| Storage location | `--location` | `default` | Where the files are kept; see [Storage](#storage). Change it later with **Move** or `bootimus mirror move` |
| Automatic sync | `--schedule` | Off | Cron schedule, such as `0 3 * * 1`; empty means manual only |
| Snapshots to keep | `--keep` | 4 | Older snapshots are deleted after a sync, except those a channel uses; `0` keeps them all |
| Disk space to leave free | `--min-free` | 20 GB | A sync that would use this space does not start |
| Parallel downloads | `--parallel` | 6 | |
| Download limit | `--bandwidth` | None | In megabits per second |
| Accept an expired index | `--allow-expired` | Off | For apt suites that are no longer updated |
| Serve this mirror | `--enabled` | On | When off, the mirror is not served and its schedule does not run |

Change them with **Edit** or `bootimus mirror set <name>`.

## Storage

Mirrors are stored in `mirrors/` in the data directory unless you choose another place. They can be large, so each one can live on its own disk or in its own folder.

Under **Storage** on the Package Mirrors page, click **Add Storage Location**, then choose it when you add a mirror. Each location shows its free space. On the command line:

```bash
bootimus mirror location add big-disk /mnt/big/mirrors
bootimus mirror location list
bootimus mirror add debian --preset debian-13 --location big-disk
```

- Bootimus creates the folder if the one above it exists. It must not overlap the data, ISO or bootloader directories, or another storage location.
- In Docker, mount the disk into the container first, for example `-v /mnt/big:/big`, and use the path inside the container.
- `--mirrors-dir` moves the default location itself to [another disk](deployment.md#separate-iso-and-bootloader-directories).
- Backups include the settings but not the downloaded packages.

### Moving a Mirror

Click **Move** on a mirror, or run `bootimus mirror move debian big-disk`. Machines can keep installing during the move. When files are copied to another disk, the checksum of every package is checked, and the old copy is only deleted once the new one is complete. A stopped move leaves the mirror where it was.

### When a Disk Is Missing

Bootimus leaves small marker files in a storage location. If they are not there, for example because the disk is not mounted, syncs stop with an error instead of filling the disk underneath, and machines get an error until the disk is back.

If the disk is now mounted somewhere else, **Edit** the location or run `bootimus mirror location set big-disk /new/path`. If it is lost, point the location at an empty folder with `--take-over` and sync again. New snapshots are created, and channels that do not follow them have to be promoted again.

### Using a NAS

Mount the NFS or SMB share on the server like any other disk, then add a folder on it as a storage location:

```bash
mount -t nfs4 192.168.1.20:/export /mnt/nas
bootimus mirror location add nas /mnt/nas/mirrors
```

In Docker, let Docker mount the share. Start the container with `-v nas:/nas` and use `/nas/mirrors` as the folder:

```bash
docker volume create -d local -o type=nfs4 -o o=addr=192.168.1.20,rw -o device=:/export nas
bootimus mirror location add nas /nas/mirrors
```

- Only put mirrors on the share. Keep the data directory on a local disk, because the SQLite database in it does not work reliably on network shares.
- Bootimus must be allowed to write to the share. For SMB, mount it with the `uid` of the account Bootimus runs as.
- If the NAS stops answering, its mirrors return an error after a few seconds, and mirrors stored elsewhere carry on. When it is back, everything continues without a restart. A sync or move that was already running waits for the NAS.

## Addresses

Mirrors are served over HTTP on the boot port, without a login:

```
http://<server>:8080/mirror/<name>/<channel>/
http://<server>:8080/mirror/<name>/snapshot-<id>/
```

The second form always serves the same snapshot, which is useful for a build that must be repeatable.

## Unattended Installs

[Auto-install files](auto-install.md) can install from a mirror, so new machines start with the packages you released.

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

To give groups of machines different channels, set a [variable](auto-install.md#variables) such as `channel` on each client group and write `{{VAR.channel}}` in place of `stable`.

## Limits

- Channels move whole snapshots. Holding back a single package, or promoting automatically after some days, is not supported.
- [Replicas](multi-site.md) do not copy mirrors.
- apt `Contents` indexes (used by `apt-file`) are not mirrored.
