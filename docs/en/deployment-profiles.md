# Deployment Profiles and Enrolment Rules

A deployment profile is a named bundle of the settings that decide what a client boots into: an image, how to install it (accounts, disk, language, packages), a SAN target, a bootloader set and an optional first-boot action. Assign a profile to a client or to a client group and every member gets those settings each time it boots. Edit the profile and the change applies to all of them immediately, because nothing is copied into the clients. Machines that are already installed are not changed; install settings apply to the next install.

## Table of Contents

- [What a profile holds](#what-a-profile-holds)
- [Precedence](#precedence)
- [First-boot actions](#first-boot-actions)
- [Creating and assigning profiles](#creating-and-assigning-profiles)
- [Effective settings](#effective-settings)
- [Examples](#examples)
- [Via API](#via-api)
- [Auto-enrolment rules](#auto-enrolment-rules)

## What a profile holds

| Field | Effect at boot |
|-------|----------------|
| Image | Always offered in the client's menu, even if it is private and not in the client's or group's allowed list |
| Install settings | Accounts, disk, language, packages and final commands; Bootimus writes the answer file from them. See [Install Without Writing a File](auto-install.md#install-without-writing-a-file) |
| Auto-install file | Your own answer file, instead of install settings. Used for images that have an unattended install, unless the client has its own file |
| SAN target and "boot from SAN by default" | Adds the SAN entry to the menu and, when ticked, makes it the entry the menu falls through to |
| Bootloader set | The iPXE binaries served to the client by proxyDHCP and TFTP |
| Public images | Show or hide public images for members, or leave the client's own setting alone |
| First-boot action | Install the profile's image unattended once, or deploy a Clonezilla disk image, on the client's next boot |

## Precedence

Every field is resolved separately, from the most specific source to the least:

1. The client's own value, set on the client itself.
2. The client's profile.
3. The profile of the client's group.
4. The client group's own value, for the fields a group carries (auto-install file, bootloader set, SAN target).
5. The global default.

So a client that has a bootloader set of its own keeps it even if its profile names another one, and a group profile only matters for clients that have neither the value nor a profile of their own. A client whose public images are switched off keeps them off whatever its profile says; a client that shows public images follows the profile.

The "boot from SAN by default" flag is an exception: it is on when any of the client, its profile, its group's profile or its group has it on.

## First-boot actions

First-boot actions are for new machines. A machine that has booted a [node image](kubernetes.md), for Sidero Omni or a cluster, never gets one by itself, not even after you remove it there.

**Install the image.** The first time a client with this profile boots from the network, it installs the profile's image without anyone choosing. It does this once. As soon as the installer has fetched its settings the install counts as used, so a machine that fails halfway, or never reports back, boots from its disk instead of being erased again. To install it again, tick it in **Clients** and click **Install**.

With install settings, the machine shows a ten-second notice before it starts, with a way to skip it. With your own auto-install file, the image is the default menu entry until the installer has fetched the file. A pending next-boot action wins over that default.

> **Anyone on the boot network can ask for an install.** A machine is known only by what it reports about itself, and a program on the same network can report the same thing. With a first-boot install, whatever matches the client, group or enrolment rule is given the install settings, including accounts, password hashes, SSH keys and any secrets in your commands or answer file. Nobody is there to type the image's password, so it isn't asked for. Keep the boot network separate from other machines, give these installs accounts of their own, and change or remove temporary secrets afterwards. To hand settings only to machines you have chosen, leave the first-boot action off and click **Install** for each machine.

**Deploy the disk image.** The first time a client with this profile requests its menu, Bootimus queues a Clonezilla deploy of the chosen [disk image](disk-imaging.md) to the client's first disk and boots it straight into that job. The job is queued once per client and image; cancel it from **Disk Images** if you change your mind. Disk imaging must be ready (NFS enabled and the Clonezilla tool downloaded), otherwise the attempt is logged and the normal menu is served.

## Creating and assigning profiles

1. Open **Clients** → **Deployment Profiles** and click **Add Deployment Profile**.
2. Choose the image, how to install it, the SAN target, bootloader set and first-boot action you want; leave anything blank that the client or group should keep deciding for itself.
3. Assign it: edit a client and pick the profile under **Deployment Profile**, or edit a client group so every member inherits it.

Clients with their own profile show it as a badge in the client list. **Duplicate** starts a new profile from an existing one and keeps its saved passwords. Deleting a profile clears it from every client and group that used it, and cancels installs that were waiting for it.

## Effective settings

Because a value can come from several places, the client editor shows an **Effective settings** block that lists what is actually in force for that machine and where each value came from: the client itself, its profile, its group's profile, its group or the default. The same information is available from `GET /api/clients/effective?mac=<MAC>`, and the menu preview reports which profile applied.

## Examples

**Zero-touch Ubuntu install.** Create a profile with the Ubuntu image, install settings and the first-boot action set to install. Assign it to a client group. New machines added to that group install themselves the next time they PXE boot, and boot from their own disk afterwards.

**Different accounts for different machines.** Create one profile per kind of machine, for example `web-servers` with your team's SSH keys and `classroom` with a shared student account. Leave the image blank to choose the operating system each time you click **Install**.

**Lab iSCSI boot.** Create a profile with the lab's SAN target and "boot from SAN by default" ticked, and assign it to the lab's client group. Every lab machine then falls through to its iSCSI disk after the menu timeout, while the rest of the menu remains available for rescue work.

**Golden image deploy.** Capture a reference machine with **Capture Disk**, then create a profile whose first-boot action deploys that disk image. Assign the profile to a client when it needs reimaging; the deploy is queued on its next menu request and the job appears under **Disk Images**.

## Via API

```bash
# Create a profile
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"name":"lab-ubuntu","image_filename":"ubuntu-24.04-live-server-amd64.iso","auto_install_file":"ubuntu/lab.yaml","first_boot_action":"install"}' \
  http://localhost:8081/api/deployment-profiles

# Create a profile with install settings
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"name":"web-servers","setup":{"system":"linux","language":"en_GB","keyboard":"gb","timezone":"Europe/London","packages":["htop"],"accounts":[{"username":"ops","admin":true,"ssh_keys":["ssh-ed25519 AAAA..."]}]}}' \
  http://localhost:8081/api/deployment-profiles

# Erase two machines and install them now
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"clients":["aa:bb:cc:dd:ee:ff","aa:bb:cc:dd:ee:00"],"profile_id":2,"image_filename":"debian-13.iso","start":"now"}' \
  http://localhost:8081/api/installs/order

# Assign it to a client
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"profile_id":1}' "http://localhost:8081/api/clients?mac=aa:bb:cc:dd:ee:ff"

# See what is in force for that client and where each value comes from
curl -H "Authorization: Bearer $TOKEN" "http://localhost:8081/api/clients/effective?mac=aa:bb:cc:dd:ee:ff"
```

Client groups take `profile_id` in the same way through `PUT /api/client-groups/update?id=<id>`.

## Auto-enrolment rules

Profiles decide what a client gets; enrolment rules decide which clients get which profile, without anyone touching the admin UI. A rule matches on what Bootimus already knows about a machine from its first PXE boot: the MAC address, the hardware inventory that iPXE reports (manufacturer, product, serial number, UUID) and the firmware it booted with. The first matching rule, in priority order, places the client in a client group and a deployment profile, can mark it static and can give it a name.

Rules run when a client is discovered and again on every inventory report while the client is still unenrolled. Because the inventory arrives before the same boot's menu request, a brand-new machine gets its profile, and with it a first-boot action, on the very first boot.

### What rules touch

Rules only act on discovered clients that no human has managed yet: non-static clients with no group, no profile and no earlier rule match. Within that, each setting is applied only where the client has nothing: an existing name is kept even if the rule has a name pattern. Once a client has been enrolled it is never re-evaluated, so later manual changes stick. Disabling or deleting a rule does not undo the enrolments it made.

### Conditions

| Condition | Matches when |
|-----------|--------------|
| MAC prefix | The client's MAC starts with the prefix; colons, dashes and case are ignored, so `aa:bb:cc`, `AA-BB-CC` and `aabbcc` are the same |
| Manufacturer contains | The inventory manufacturer contains the text, case-insensitive |
| Product contains | The inventory product contains the text, case-insensitive |
| Serial matches | The serial number matches the Go regular expression |
| UUID prefix | The SMBIOS UUID starts with the prefix |
| Firmware | `bios`, `uefi` or `arm64`, taken from the platform and architecture iPXE reports |

Every filled-in condition must hold. A rule with no conditions is rejected.

### Name patterns

The name pattern is applied to unnamed clients and may use `{{MAC}}`, `{{MAC_SUFFIX}}` (the last six hex digits), `{{SERIAL}}`, `{{PRODUCT}}`, `{{MANUFACTURER}}` and `{{HOSTNAME_SAFE}}`, which is the serial number, or the MAC suffix when there is no serial, reduced to lower-case letters, digits and dashes so it can double as a hostname. Values that come from the machine are cleaned before they are used: anything other than letters, digits, spaces and `. _ + -` is replaced, and each value is cut at 64 characters.

### Trying rules out

The rule editor shows how many existing clients the conditions would match as you type, with the names they would receive, and marks the ones that are already managed. **Apply to existing clients** runs every enabled rule over the discovered clients that nothing has placed yet, for example after importing rules into an installation that already has a backlog of unknown machines. Each match is logged, counted on the rule and sent as a `client.auto_enrolled` webhook event when that event is enabled.

### Via API

```bash
# Create a rule: UEFI Dell machines go to the lab group and profile, become static and are named after their serial
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"name":"lab-dell","priority":10,"enabled":true,"manufacturer_contains":"Dell","firmware":"uefi","client_group_id":1,"profile_id":1,"make_static":true,"name_pattern":"lab-{{HOSTNAME_SAFE}}"}' \
  http://localhost:8081/api/enrolment-rules

# Dry run against the clients Bootimus already knows
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"manufacturer_contains":"Dell","firmware":"uefi","name_pattern":"lab-{{HOSTNAME_SAFE}}"}' \
  http://localhost:8081/api/enrolment-rules/test

# Enrol the backlog of unmanaged discovered clients
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/enrolment-rules/apply
```
