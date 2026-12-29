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
| `stable` | The same, unless you choose to approve updates first: then it only moves when you promote a snapshot |

You can rename this scheme to suit you: add and delete channels, and choose for each one whether it follows new snapshots.

Packages shared by several snapshots are stored once, so extra snapshots only take up the space of what changed.

## Quick Start

1. Open **Package Mirrors** and click **Add Mirror**.
2. Choose a distribution. Every setting can be changed. Under **New updates**, choose whether they reach your machines automatically (the default) or only after you approve them.
3. Click **Check Size** to see how much would be downloaded, then **Save**.
4. Click **Sync Now**. You can stop a sync at any time; the next one carries on from where it stopped.
5. If you chose to approve updates yourself, click **Promote** next to `stable`. Until you do, `stable` is empty and machines that use it get a "not found" (404) error. The page tells you which channels are still empty.
6. Click **Machine Setup** on a channel and copy the settings to your machines.

The same from the command line:

```bash
bootimus mirror presets
bootimus mirror add arch --preset arch
bootimus mirror plan arch
bootimus mirror sync arch
bootimus mirror client-config arch stable
```

The commands use the same configuration as the server (`--data-dir`, `--config` or environment variables) and can run while it is running.

## Holding Updates Back

By default, every sync releases its updates to all channels. To test them first, choose **Only release them to stable after I approve them** when you add a mirror (`--manual` on the command line), or untick **Releases updates automatically** next to `stable` later. `testing` then gets every update, and `stable` waits for you:

```bash
bootimus mirror sync arch                      # testing gets the new packages, stable does not
bootimus mirror compare arch stable testing    # what would change
bootimus mirror promote arch stable testing    # release what was tested
bootimus mirror rollback arch stable           # go back to the previous snapshot
```

A rollback changes what the channel offers. Machines that already installed the newer packages keep them until they are told to downgrade, for example with `pacman -Syuu` or `dnf distro-sync`; apt needs the older versions to be named or pinned.

The web page marks a channel **Behind** when a newer snapshot exists, and **Compare with Latest** lists the packages that would change.

## Holding Single Packages

If one package causes trouble, you can keep it at an older version and let everything else carry on. Under **Held and approved packages**, click **Hold Packages**, find the package and choose a version, the channels and a note. The hold stays in place through later syncs and promotions until you click **Stop Holding**.

```bash
bootimus mirror versions arch linux-firmware-atheros
bootimus mirror hold arch linux-firmware-atheros=20261124-1 --note "Wi-Fi drops"
bootimus mirror holds arch
bootimus mirror unhold arch linux-firmware-atheros
```

- Without a version, the package stays at the one the channel has now.
- Older versions come from earlier snapshots, or from the distribution's own archive. The Arch and Fedora presets include its address; for other mirrors, set **Archive of older packages** (`--archive`). Signatures are checked as they are during a sync.
- Machines that already installed the newer version go back with `pacman -Syuu` or `dnf distro-sync`.

### Dependency Checks

Before anything changes, Bootimus checks whether another package in the channel needs the newer version, including the libraries inside Arch packages. If so, it lists the problems and changes nothing. **Add What They Need** (`--with-needed`) adds the packages that belong together, and **Go Ahead Anyway** (`--force`) accepts the problems. `--dry-run` only checks.

The same check runs whenever the channel moves. If a new snapshot no longer works with a held package, the channel stays where it is and the page tells you why.

### Debian and Ubuntu

apt only accepts package lists signed by the distribution, so Bootimus cannot change them. A hold becomes a preferences file in **Machine Setup** instead: copy it to your machines again after every change. Unattended installs include it. The dependency checks do not cover apt mirrors, so hold packages that belong together at the same time.

## Approving Single Packages

When `stable` waits for your approval, you do not have to promote everything at once. Click **Compare with Latest**, tick the packages you have tested and click **Approve Selected**. Only those move to `stable`; everything else stays as it is.

```bash
bootimus mirror compare arch stable testing
bootimus mirror approve arch firefox --note "Tested by QA"
bootimus mirror approve arch curl --with-needed
```

The list shows who approved what, when and why. An approval ends by itself once the channel moves on from a snapshot that includes it. This works for pacman and rpm mirrors; for apt, promote a snapshot.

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

If a mirror has held or approved packages, Bootimus writes the package list of that channel itself. Arch and Fedora do not sign their lists, so nothing changes for their machines. If a distribution does sign them, that signature is missing from the changed list, and Bootimus tells you so. The packages keep their original signatures.

## Settings

| Setting | CLI flag | Default | Meaning |
|---------|----------|---------|---------|
| Storage location | `--location` | `default` | Where the files are kept; see [Storage](#storage). Change it later with **Move** or `bootimus mirror move` |
| New updates | `--manual` | Automatic | Whether `stable` gets updates automatically or waits for your approval; only when adding a mirror. Change it later for each channel |
| Automatic sync | `--schedule` | Off | Cron schedule, such as `0 3 * * 1`; empty means manual only |
| Snapshots to keep | `--keep` | 4 | Older snapshots are deleted after a sync, except those a channel uses; `0` keeps them all |
| Disk space to leave free | `--min-free` | 20 GB | A sync that would use this space does not start |
| Parallel downloads | `--parallel` | 6 | |
| Download limit | `--bandwidth` | None | In megabits per second |
| Archive of older packages | `--archive` | From the preset | Where held packages find older versions; `{name}`, `{initial}` and `{arch}` are filled in, and `none` switches it off |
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

- Single packages cannot be approved on apt mirrors, and dependency checks do not cover them.
- Promoting automatically after some days is not supported.
- [Replicas](multi-site.md) do not copy mirrors.
- apt `Contents` indexes (used by `apt-file`) are not mirrored.
