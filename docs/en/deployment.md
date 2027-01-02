#  Deployment Guide

Complete guide for deploying Bootimus in various environments with networking and storage configurations.

##  Table of Contents

- [Quick Start](#quick-start)
- [Docker Deployment](#docker-deployment)
- [Binary Deployment](#binary-deployment)
- [Networking Configuration](#networking-configuration)
- [Storage Configuration](#storage-configuration)
- [Backup and Restore](#backup-and-restore)
- [Securing the Admin Interface](#securing-the-admin-interface)
- [Database Options](#database-options)
- [Remote Updates & Privacy](#remote-updates--privacy)
- [Production Deployment](#production-deployment)
- [Multi-Site](#multi-site)

## Quick Start

### Docker (Recommended)

```bash
# Create data directory
mkdir -p data

# Run with SQLite (no database container needed)
docker run -d \
  --name bootimus \
  --cap-add NET_BIND_SERVICE \
  -p 69:69/udp \
  -p 8080:8080/tcp \
  -p 8081:8081/tcp \
  -v $(pwd)/data:/data \
  garybowers/bootimus:latest

# Check logs for admin password
docker logs bootimus | grep "Password"

# Access admin interface
open http://localhost:8081
```

### Standalone Binary

```bash
# Download binary
wget https://github.com/garybowers/bootimus/releases/latest/download/bootimus-linux-amd64
wget https://github.com/garybowers/bootimus/releases/latest/download/SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS
chmod +x bootimus-linux-amd64

# Create data directory
mkdir -p data

# Run (SQLite mode - no database required)
./bootimus-linux-amd64 serve

# Admin panel: http://localhost:8081
# Admin password shown in startup logs
```

## Docker Deployment

### Docker Compose with PostgreSQL

```bash
# Clone repository
git clone https://github.com/garybowers/bootimus
cd bootimus

# Start with PostgreSQL
docker-compose up -d

# View logs
docker-compose logs -f bootimus
```

The Docker Compose stack includes:
- **Bootimus server**: Main PXE/HTTP boot server
- **PostgreSQL**: Database for client/image management
- **Health checks**: Automatic service monitoring
- **Persistent storage**: Data volumes for ISOs and database

### Directory Structure

Bootimus automatically creates subdirectories:
- `/data/isos/` - ISO image files and extracted boot files (in subdirectories per ISO)
- `/data/bootloaders/` - Custom bootloader files (optional)
- `/data/bootimus.db` - SQLite database (if using SQLite mode)

## Networking Configuration

### Default Internal Bridge Network

By default, containers use an internal bridge network with port forwarding:

```yaml
networks:
  bootimus_net:
    driver: bridge
    ipam:
      config:
        - subnet: 172.20.0.0/16
          gateway: 172.20.0.1
```

- **Bootimus server**: `172.20.0.3`
- **PostgreSQL**: `172.20.0.2`
- **Access from host**: Via port forwarding (e.g., `localhost:8081`)

### Bridged Network with Static IP on LAN

For production PXE environments, you may want the container directly on your LAN with a static IP.

#### Step 1: Find Your Network Interface

```bash
ip addr show  # Linux
# Look for your primary interface (e.g., eth0, ens33, enp0s3)
```

#### Step 2: Edit docker-compose.yml

Uncomment the `host_bridge` network sections:

```yaml
services:
  bootimus:
    networks:
      # Comment out internal bridge
      # bootimus_net:
      #   ipv4_address: 172.20.0.3
      # Enable host bridge
      host_bridge:
        ipv4_address: 192.168.1.100  # Your desired static IP
    environment:
      BOOTIMUS_SERVER_ADDR: 192.168.1.100  # Set static server address

networks:
  # Uncomment and configure for your LAN
  host_bridge:
    driver: macvlan
    driver_opts:
      parent: eth0  # Your network interface
    ipam:
      config:
        - subnet: 192.168.1.0/24      # Your LAN subnet
          gateway: 192.168.1.1         # Your LAN gateway
          ip_range: 192.168.1.100/32   # Container static IP
```

#### Step 3: Configure Network Details

Update these values for your network:
- `parent`: Your host's network interface (e.g., `eth0`, `ens33`)
- `subnet`: Your LAN subnet (e.g., `192.168.1.0/24`)
- `gateway`: Your router's IP (e.g., `192.168.1.1`)
- `ip_range`: The static IP for Bootimus (e.g., `192.168.1.100/32`)
- `BOOTIMUS_SERVER_ADDR`: Same as the static IP

#### Step 4: Start Container

```bash
docker-compose down
docker-compose up -d
```

#### Step 5: Verify Connectivity

```bash
# From another machine on the LAN
curl http://192.168.1.100:8081

# Ping the container
ping 192.168.1.100
```

###  Important Notes for Macvlan Networking

- **Macvlan networking**: Container appears as a separate device on your LAN
- **Host cannot reach container**: The host machine cannot directly communicate with macvlan containers. Use a separate VM/container for admin access, or create a macvlan interface on the host.
- **DHCP conflicts**: Ensure the static IP is outside your DHCP range or reserved in your DHCP server
- **Firewall rules**: Container bypasses host firewall - configure container firewall separately if needed

### Accessing Macvlan Containers from Host

If you need to access the macvlan container from the host machine:

```bash
# Create a macvlan interface on the host
sudo ip link add macvlan0 link eth0 type macvlan mode bridge
sudo ip addr add 192.168.1.101/32 dev macvlan0
sudo ip link set macvlan0 up
sudo ip route add 192.168.1.100/32 dev macvlan0

# Now you can access the container from the host
curl http://192.168.1.100:8081
```

## Binary Deployment

### System Requirements

- **OS**: Linux (amd64, arm64, armv7)
- **Privileges**: Root required for port 69 (TFTP), or use non-privileged ports
- **Disk**: 10GB+ for ISO storage
- **Memory**: 512MB minimum, 2GB+ recommended

### Installation

```bash
# Download binary for your architecture
wget https://github.com/garybowers/bootimus/releases/latest/download/bootimus-linux-amd64
wget https://github.com/garybowers/bootimus/releases/latest/download/SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS

# Make executable
chmod +x bootimus-linux-amd64

# Move to system location
sudo mv bootimus-linux-amd64 /usr/local/bin/bootimus

# Create data directory
sudo mkdir -p /opt/bootimus/data

# Create systemd service
sudo nano /etc/systemd/system/bootimus.service
```

### Systemd Service

```ini
[Unit]
Description=Bootimus PXE/HTTP Boot Server
After=network.target

[Service]
Type=simple
User=root
WorkingDirectory=/opt/bootimus
ExecStart=/usr/local/bin/bootimus serve --data-dir /opt/bootimus/data
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
```

```bash
# Enable and start service
sudo systemctl daemon-reload
sudo systemctl enable bootimus
sudo systemctl start bootimus

# Check status
sudo systemctl status bootimus

# View logs
sudo journalctl -u bootimus -f
```

## Storage Configuration

### Data Directory Structure

```
/opt/bootimus/data/
├── isos/                           # ISO files
│   ├── ubuntu-24.04.iso           # ISO file
│   ├── ubuntu-24.04/              # Extracted boot files
│   │   ├── vmlinuz
│   │   ├── initrd
│   │   └── casper/
│   │       └── filesystem.squashfs
│   └── debian-12.iso
├── bootloaders/                    # Custom bootloaders (optional)
├── bootimus.db                     # SQLite database (if using SQLite)
└── .admin_password                 # Generated admin password
```

### Separate ISO and Bootloader Directories

By default the ISO images and the custom bootloader sets live in `isos/` and `bootloaders/` inside the data directory. Either can be placed elsewhere, for example to keep ISOs on a larger volume:

| Setting | Flag | Environment variable | Default |
|---------|------|----------------------|---------|
| `iso_dir` | `--iso-dir` | `BOOTIMUS_ISO_DIR` | `<data_dir>/isos` |
| `bootloaders_dir` | `--bootloaders-dir` | `BOOTIMUS_BOOTLOADERS_DIR` | `<data_dir>/bootloaders` |
| `mirrors_dir` | `--mirrors-dir` | `BOOTIMUS_MIRRORS_DIR` | `<data_dir>/mirrors` |

```bash
bootimus serve --data-dir /opt/bootimus/data --iso-dir /mnt/images
```

- Bootimus creates the directories if they are missing. It does not move existing files: to relocate an install, stop Bootimus, move the directory's contents and start it again with the new setting.
- The NFS, NBD and SMB services and the `/isos/` and `/boot/` URLs all serve from the configured ISO directory. The URLs themselves do not change.
- The ISO directory must not be the data directory or contain it, and the two directories must not be the same or sit inside one another. Bootimus refuses to start with such a layout.
- Backups leave out the ISO directory wherever it is. Bootloader sets are always stored in the archive as `bootloaders/` and are restored into the configured bootloaders directory.
- In Docker, mount the extra volume and set the environment variable, for example `-v /mnt/images:/images -e BOOTIMUS_ISO_DIR=/images`.
- `mirrors_dir` holds [package mirrors](package-mirrors.md), which can take up hundreds of gigabytes. The same layout rules apply, and backups leave it out.

### Disk Space Requirements

- **ISOs**: 1-10GB per ISO
- **Extracted files**: 100MB-3GB per ISO
- **Database**: < 100MB
- **Recommended**: 50GB+ for multiple ISOs

### Storage Best Practises

1. **Use SSD**: Faster boot times for clients
2. **Regular backups**: Backup database and ISOs
3. **Monitor disk space**: Set up alerts for low disk space
4. **Clean old ISOs**: Remove unused ISOs to free space

## Backup and Restore

### Taking a backup

**Settings → Backup → Download Backup** (or `GET /api/backup/export`) produces a `.tar.gz` containing a consistent snapshot of the database (`bootimus.db` for SQLite, a `pg_dump` as `bootimus.sql` for PostgreSQL) plus everything else in the data directory except the `isos/` and `tools/` folders, which are reproducible downloads.

```bash
curl -H "Authorization: Bearer $TOKEN" -o bootimus-backup.tar.gz \
  http://localhost:8081/api/backup/export
```

If the export fails part-way, for example because a file cannot be read, Bootimus aborts the transfer instead of finishing the archive. `curl` then exits with an error, and the partial file fails `gzip -t` and is rejected by restore, so check the exit status in backup scripts. A file that grows while it is read is saved at the length it had when the export reached it.

### Restoring a backup

Upload a backup from **Settings → Backup → Upload and Restore**, or with the API:

```bash
curl -H "Authorization: Bearer $TOKEN" -F backup=@bootimus-backup.tar.gz \
  http://localhost:8081/api/backup/import
```

The archive is validated (gzip tar, no absolute or `..` paths, no symbolic links, a database at the top level, 2 GiB limit) and unpacked into `<data_dir>/.restore-pending/`. Nothing changes while Bootimus is running: the live database cannot be swapped under an active server. The restore is applied the next time Bootimus starts, before the database is opened:

1. **SQLite**: the current `bootimus.db` is renamed to `bootimus.db.pre-restore` (replacing any older copy), WAL and journal files are removed, and the restored database takes its place.
2. **PostgreSQL**: the dump is replayed with `psql` against the configured database. `psql` must be on `PATH`; the Docker image ships `postgresql-client`, standalone installs need it alongside `pg_dump`. The backup kind must match the configured database, so a SQLite backup cannot be restored into a PostgreSQL deployment. The dump is read first, both on upload and before the restore, and refused if it holds anything other than the tables, data and settings `pg_dump` writes, such as a `psql` command or a function.
3. The remaining files (bootloader sets, auto-install files, custom files, driver packs) are copied over the data directory. Existing files with the same name are replaced; files that are not in the backup are left alone.

If any step fails Bootimus logs the error and exits without starting, and the staged restore is left in place so you can fix the cause (for example a missing `psql`) and start again. Remove `<data_dir>/.restore-pending/` by hand, or use **Cancel** in the Settings page before restarting, to abandon a restore.

The Settings page shows a **Restore staged** notice until the restart happens. `GET /api/backup/import` reports the same, and `DELETE /api/backup/import` discards it.

### Keeping the configuration in version control

A backup is a complete copy of the server, but a binary one. To keep your settings as text, for example in Git, export them as one YAML file:

```bash
bootimus config export /srv/bootimus-config/bootimus-export.yaml
```

The command saves the file to the path you give, and replaces an existing one. The server can keep running. In the admin interface, **Settings → Configuration File → Export Configuration** downloads the same file as `bootimus-export.yaml`, and so does `GET /api/config/export`. The file has a fixed order and no timestamps, so two exports differ only where the configuration does. Bootimus does not run Git itself: commit the file however you like.

**In the file**: the boot menu and its submenus, images, SAN targets, deployment profiles, client groups, static clients, enrolment rules, schedules, tools, your own distro profiles, package mirrors and housekeeping.

**Never in the file**: users, two-factor secrets, API tokens, BMC, CHAP and boot passwords, the account passwords and product keys of deployment profiles, and the webhook. The list `secrets_omitted` at the end names those that were left out. Kubernetes clusters, node images, ISOs, uploaded files and discovered clients are not in the file either.

> [!WARNING]
> Text that you wrote yourself is exported as it is. If you put a password in a boot parameter, a boot script, a variable, a final command or a URL, it is in the file. Auto-install files often contain passwords, so they are left out unless you add `--include-auto-install` or tick the box.

To read a file back, use **Settings → Configuration File → Review Import**, or:

```bash
bootimus config import bootimus-export.yaml --dry-run
bootimus config import bootimus-export.yaml
```

- You see every change before it is applied. If anything in the file is wrong, nothing is changed.
- Passwords that are saved on the server are kept. Afterwards, Bootimus lists the ones you still have to enter, and the ISOs and other files that are missing. Until you enter them, images and menus with a boot password stay locked, and profiles do not install machines.
- Items that are not in the file stay, unless you add `--prune` or tick the box to delete them. A section that is missing from the file is left alone altogether. Package mirrors, built-in and downloaded tools, machines in a Kubernetes cluster and images whose ISO is on the server are never deleted.
- In a script, add `--yes` to apply the changes without a question.
- After an import on the command line, restart a running server so that schedules and mirrors use the new settings. An import in the admin interface needs no restart.

#### ISOs on a new server

ISOs are too large for the file, so it only describes them: name, boot settings, SHA-256 checksum and download address. Bootimus remembers the address of every ISO it downloads. For one that you uploaded or copied, enter it under **Download address** in the image properties. User names, passwords and everything after a `?` are removed from the address before it is saved.

After an import, the dialog and the **Images** page list the ISOs that are missing. For each one you can:

- click **Download**, after changing the address if it no longer works
- or copy the file to the path shown, click **Look Again** and then **Check and Extract**

**Prepare All** does this for every image that has an address or a copied file. On the command line, add `--download-isos`: the running server picks up the work within 15 seconds, or when it next starts.

Bootimus compares each file with the checksum, extracts its boot files and keeps the imported boot settings. Debian and Kali netboot files are downloaded again if the old server had them. Until an image is ready, it stays out of the boot menu, and a scan does not remove it.

> [!NOTE]
> Distributions remove old releases, and Windows download links expire, so some addresses stop working. If the file you get is not the same one, Bootimus does not use it unless you click **Use It Anyway**. ISOs that were uploaded or copied before version 0.2.2 have no checksum in the file unless you verified them. ISOs downloaded before that version have no address in it, so enter it yourself.

## Securing the Admin Interface

The admin interface speaks plain HTTP by default, so login tokens, BMC passwords and backups cross the network unencrypted. Turn on TLS for anything beyond a lab on your desk.

### Self-signed certificate

```bash
./bootimus serve --admin-tls
```

On first start Bootimus generates an ECDSA P-256 certificate valid for ten years, stores it as `<data_dir>/tls/admin.crt` and `admin.key` (mode 0600) and reuses it on every later start. The subject alternative names cover the server address, the host name, `localhost` and the loopback addresses. The SHA-256 fingerprint is logged at startup and shown under **Server Info** so you can compare it with what your browser reports.

Browsers will warn about the certificate until you trust it:

- **Firefox**: open the admin URL, choose *Advanced* → *Accept the Risk and Continue*.
- **Chrome / Edge**: open the admin URL, click *Advanced* → *Proceed*, or import `admin.crt` into the system trust store to silence the warning permanently.
- **curl**: pass `--cacert data/tls/admin.crt`, or `-k` to skip verification.

Delete the two files and restart to generate a fresh certificate, for example after changing the server address.

### Your own certificate

```bash
./bootimus serve --admin-tls --admin-tls-cert /etc/bootimus/admin.pem --admin-tls-key /etc/bootimus/admin-key.pem
```

Both files must be PEM. The certificate file may contain the full chain. Bootimus requires TLS 1.2 or newer. After renewing the files, send `SIGHUP` to the process and the new certificate is picked up without a restart:

```bash
kill -HUP $(pidof bootimus)
```

If the reload fails the previous certificate stays in use and the error is logged.

Configuration file equivalent:

```yaml
admin_tls:
  enabled: true
  cert_file: /etc/bootimus/admin.pem
  key_file: /etc/bootimus/admin-key.pem
  redirect_port: 8082   # optional: plain HTTP here redirects to HTTPS
```

Environment variables: `BOOTIMUS_ADMIN_TLS_ENABLED`, `BOOTIMUS_ADMIN_TLS_CERT_FILE`, `BOOTIMUS_ADMIN_TLS_KEY_FILE`, `BOOTIMUS_ADMIN_TLS_SELF_SIGNED`, `BOOTIMUS_ADMIN_TLS_REDIRECT_PORT`.

### Notes

- Only the admin port changes. The boot port stays HTTP because iPXE clients fetch kernels and menus from it, and the admin UI keeps building ISO and file links with `http://` for that reason.
- OIDC sign-in sets its state cookie with the `Secure` flag whenever the request arrived over TLS, so set `oidc.redirect_url` to the `https://` address of the admin interface.
- A reverse proxy such as Caddy, nginx or Traefik in front of the admin port remains a good alternative when you already run one; leave `admin_tls.enabled` off in that case and terminate TLS at the proxy.

## Database Options

### SQLite Mode (Default)

SQLite is **enabled by default** - no configuration required!

```bash
# Run with SQLite (default)
./bootimus serve

# Database automatically created at: <data_dir>/bootimus.db
```

**Benefits**:
-  Zero configuration
-  Single file database
-  Perfect for single-server deployments
-  Easy backups (just copy the file)

**Limitations**:
-  Lower concurrency than PostgreSQL
-  Single-server only (no clustering)

### PostgreSQL Mode

For enterprise deployments with high concurrency:

#### Configuration File Method

```yaml
# bootimus.yaml
db:
  host: postgres.example.com
  port: 5432
  user: bootimus
  password: secretpassword
  name: bootimus
  sslmode: require
```

#### Environment Variable Method

```bash
export BOOTIMUS_DB_HOST=postgres.example.com
export BOOTIMUS_DB_PORT=5432
export BOOTIMUS_DB_USER=bootimus
export BOOTIMUS_DB_PASSWORD=secretpassword
export BOOTIMUS_DB_NAME=bootimus
export BOOTIMUS_DB_SSLMODE=require

./bootimus serve
```

**Benefits**:
-  High concurrency
-  Multi-server deployments
-  Advanced replication
-  Better performance at scale

**Requirements**:
- PostgreSQL 12+ server
- Network connectivity to database
- Additional infrastructure

## Remote Updates & Privacy

Bootimus is self-hosted and does **not** phone home in the background. It ships
with a full catalogue of distro and tool profiles embedded in the binary, so it
is fully functional with no outbound internet access.

The **only** time Bootimus contacts an external service is when an operator
**explicitly** triggers a profile/tool update — via the "Check for Updates"
buttons in the admin UI, the `bootimus profiles update` CLI command, or the
`POST /api/profiles/update` and `POST /api/tools/update` endpoints. Each of
those performs an unauthenticated `GET` of a static JSON file on GitHub
(`raw.githubusercontent.com/garybowers/bootimus/main/...`) and sends no system
information or identifiers.

To guarantee no remote contact ever happens (e.g. air-gapped deployments), run
with remote updates disabled:

```bash
bootimus serve --disable-remote-profiles
# or in bootimus.yaml:  disable_remote_profiles: true
# or via env:           BOOTIMUS_DISABLE_REMOTE_PROFILES=true
```

See the [Distro Profiles guide](distro-profiles.md#remote-updates--privacy) for
full details.

## Production Deployment

### Docker with SQLite (Simplest)

```bash
docker run -d \
  --name bootimus \
  --restart unless-stopped \
  --cap-add NET_BIND_SERVICE \
  -p 69:69/udp \
  -p 8080:8080/tcp \
  -p 8081:8081/tcp \
  -v /opt/bootimus/data:/data \
  garybowers/bootimus:latest
```

### Docker Compose with PostgreSQL

```yaml
version: '3.8'

services:
  bootimus:
    image: garybowers/bootimus:latest
    container_name: bootimus
    restart: unless-stopped
    cap_add:
      - NET_BIND_SERVICE
    ports:
      - "69:69/udp"
      - "8080:8080/tcp"
      - "8081:8081/tcp"
    volumes:
      - ./data:/data
      - ./bootimus.yaml:/app/bootimus.yaml
    environment:
      - BOOTIMUS_DB_HOST=postgres
      - BOOTIMUS_DB_PASSWORD=secretpassword
    depends_on:
      - postgres

  postgres:
    image: postgres:17-alpine
    container_name: bootimus-db
    restart: unless-stopped
    environment:
      - POSTGRES_USER=bootimus
      - POSTGRES_PASSWORD=secretpassword
      - POSTGRES_DB=bootimus
    volumes:
      - postgres_data:/var/lib/postgresql/data

volumes:
  postgres_data:
```

### Configuration Options

Bootimus uses sensible defaults and requires minimal configuration.

#### Configuration Precedence

1. Command-line flags (highest priority)
2. Environment variables (prefixed with `BOOTIMUS_`)
3. Configuration file (`bootimus.yaml`)

#### Example Configuration File

```yaml
# bootimus.yaml
tftp_port: 69
http_port: 8080
admin_port: 8081
data_dir: ./data          # Base data directory
iso_dir: ""                # ISO images and extracted boot files (default: <data_dir>/isos)
bootloaders_dir: ""        # Custom bootloader sets (default: <data_dir>/bootloaders)
mirrors_dir: ""            # Package mirrors (default: <data_dir>/mirrors)
server_addr: ""           # Auto-detected if not specified
bind_interface: ""        # Tie all listeners to one NIC, e.g. eth0 (Linux only; all interfaces if not specified)

# Database configuration (optional)
# If no db.host is specified, SQLite is used automatically
db:
  host: localhost       # Leave empty for SQLite
  port: 5432
  user: bootimus
  password: bootimus
  name: bootimus
  sslmode: disable
```

#### Environment Variables

```bash
# Server settings
export BOOTIMUS_TFTP_PORT=69
export BOOTIMUS_HTTP_PORT=8080
export BOOTIMUS_ADMIN_PORT=8081
export BOOTIMUS_ADMIN_TLS_ENABLED=true          # HTTPS admin interface, self-signed unless cert and key are set
export BOOTIMUS_DATA_DIR=/var/lib/bootimus/data
export BOOTIMUS_ISO_DIR=/mnt/images
export BOOTIMUS_BOOTLOADERS_DIR=/var/lib/bootimus/bootloaders
export BOOTIMUS_MIRRORS_DIR=/var/lib/bootimus/mirrors
export BOOTIMUS_SERVER_ADDR=192.168.1.100

# Database settings (PostgreSQL only)
export BOOTIMUS_DB_HOST=postgres      # Empty = SQLite
export BOOTIMUS_DB_PORT=5432
export BOOTIMUS_DB_USER=bootimus
export BOOTIMUS_DB_PASSWORD=secret
export BOOTIMUS_DB_NAME=bootimus
export BOOTIMUS_DB_SSLMODE=disable

./bootimus serve
```

### Hiding the Sponsor Link

`bootimus serve` prints a link to the project's sponsor page at startup. To hide it:

```bash
bootimus serve --disable-sponsors
# or in bootimus.yaml:  disable_sponsors: true
# or via env:           BOOTIMUS_DISABLE_SPONSORS=true
```

## Troubleshooting

### Permission Denied on Port 69

```bash
# Run as root
sudo ./bootimus serve

# Or use Docker with NET_BIND_SERVICE capability
docker run --cap-add NET_BIND_SERVICE ...

# Or use non-privileged port
./bootimus serve --tftp-port 6969
```

### Database Connection Failed

```bash
# Check SQLite database
ls -la data/bootimus.db

# For PostgreSQL, test connection
psql -h localhost -U bootimus -d bootimus

# Check PostgreSQL logs
docker logs bootimus-db
```

### Container Cannot Be Reached on LAN

```bash
# Verify macvlan configuration
docker network inspect bootimus_host_bridge

# Check IP address assignment
docker exec bootimus ip addr show

# Verify routing
ip route | grep 192.168.1.100

# Check firewall
sudo iptables -L -n | grep 192.168.1.100
```

### Out of Disk Space

```bash
# Check disk usage
df -h /opt/bootimus/data

# Find large files
du -sh /opt/bootimus/data/*

# Clean up old ISOs
rm /opt/bootimus/data/isos/old-image.iso

# Scan for new ISOs to update database
curl -u admin:password -X POST http://localhost:8081/api/scan
```

## Multi-Site

Branch offices can run a read-only replica that mirrors this instance and boots local clients from local copies. See the [Multi-Site guide](multi-site.md).

## Next Steps

-  Read [Image Management Guide](images.md) for ISO handling
-  See [Admin Console Guide](admin.md) for management
-  Configure [DHCP Server](dhcp.md) for PXE booting
