# Bootimus-Appliance

Ein sofort lauffähiges Alpine-Linux-Image, das direkt in einen funktionierenden Bootimus-Server bootet. Schreib es auf einen USB-Stick oder häng es an eine virtuelle Maschine, verbinde es mit dem Netzwerk, in dem deine Clients sind, und sie können per PXE davon booten, ohne dass du deinen DHCP-Server ändern musst.

## Was drin ist

- **Alpine Linux 3.24** mit dem `linux-lts`-Kernel und Firmware für gängige kabelgebundene Netzwerkkarten von Realtek und Broadcom
- **Bootimus** mit seiner eingebauten SQLite-Datenbank, mit eingeschaltetem proxyDHCP und Windows-SMB-Server
- **Laufzeitwerkzeuge, die Bootimus nutzt**: `smbd` (Samba) für Windows-Installationen, `wimlib-imagex` für das Patchen von `boot.wim` und das Einbinden von Treibern, `bsdtar` als Ausweichlösung beim Entpacken von ISOs, `7z` für Treiberarchive und `ipmitool` für BMC-Serial-over-LAN
- **OpenSSH-Server** für schlüsselbasierte Fernadministration
- **Vergrößerung beim ersten Boot**: Root-Partition und Dateisystem wachsen auf die volle Größe des Datenträgers, auf dem das Image liegt

## Ein fertiges Image herunterladen

Jedes [GitHub-Release](https://github.com/garybowers/bootimus/releases) enthält Appliance-Images für amd64 und arm64. Wähle die Datei danach, wie du sie betreiben willst:

| Datei | Verwendung |
| --- | --- |
| `bootimus-appliance-<version>-<arch>.img.xz` | Schreiben auf einen USB-Stick oder eine physische Festplatte (komprimiertes Raw-Image) |
| `bootimus-appliance-<version>-<arch>.qcow2` | Proxmox VE, KVM/libvirt und andere QEMU-basierte Hypervisoren |
| `bootimus-appliance-<version>-<arch>.vmdk` | VMware Workstation, VMware Fusion und VirtualBox |

Die `SHA256SUMS`-Datei des Releases deckt auch die Appliance-Images ab: `sha256sum -c --ignore-missing SHA256SUMS`.

| Architektur | Firmware |
| --- | --- |
| amd64 | Legacy-BIOS und UEFI |
| arm64 | Nur UEFI |

Der Bootloader der Appliance selbst ist nicht signiert, also schalte Secure Boot auf dem Rechner oder der virtuellen Maschine aus, auf der die Appliance läuft. Das betrifft nur die Appliance selbst: Die Clients, die sie per Netzwerk bootet, können weiterhin Secure Boot über das Bootloader-Set `secureboot-official` nutzen (siehe den [Secure-Boot-Leitfaden](secure-boot.md)).

Jedes Image ist 2 GiB groß. Es braucht mindestens 1 GiB RAM; mit 2 GiB läuft es beim Entpacken großer ISOs komfortabler.

## Auf einen USB-Stick schreiben

Verwende einen Stick mit mindestens 4 GB. Alles darauf wird gelöscht, und beim ersten Boot nimmt die Appliance den gesamten Stick als ISO-Speicher in Beschlag.

[balenaEtcher](https://etcher.balena.io) schreibt die `.img.xz` direkt. Rufus und andere Tools brauchen eventuell zuerst die entpackte `.img` (7-Zip unter Windows, `xz -d` unter Linux und macOS).

Mit `dd` unter Linux gilt: **Prüfe das Zielgerät sorgfältig**; `dd` überschreibt ohne Nachfrage:

```bash
lsblk
xz -dc bootimus-appliance-<version>-amd64.img.xz | sudo dd of=/dev/sdX bs=4M conv=fsync status=progress
```

Boote den Zielrechner über sein einmaliges Boot-Menü vom Stick oder setze USB in der Boot-Reihenfolge nach oben. Schalte vorher Secure Boot aus.

## Als virtuelle Maschine betreiben

Der Netzwerkadapter der virtuellen Maschine muss **per Bridge** mit dem Netzwerk verbunden sein, das deine PXE-Clients nutzen. NAT- und Host-only-Netzwerke transportieren die DHCP-Broadcasts nicht, auf die proxyDHCP antwortet.

Vergrößere die virtuelle Festplatte vor dem ersten Boot (oder jederzeit später), um Platz für ISOs zu schaffen. Die Appliance erweitert ihr Root-Dateisystem beim nächsten Boot in den neuen Platz.

### Proxmox VE

Kopiere die `.qcow2` auf den Proxmox-Host, dann:

```bash
qm create 9000 --name bootimus --memory 2048 --cores 2 --ostype l26 \
  --net0 virtio,bridge=vmbr0 --scsihw virtio-scsi-pci --serial0 socket
qm disk import 9000 bootimus-appliance-<version>-amd64.qcow2 local-lvm
qm set 9000 --scsi0 local-lvm:vm-9000-disk-0 --boot order=scsi0
qm disk resize 9000 scsi0 64G
qm start 9000
```

Ersetze `9000`, `vmbr0` und `local-lvm` durch eine freie VM-ID, deine LAN-Bridge und deinen Speicher. Die Standard-Firmware SeaBIOS funktioniert. Für UEFI ergänze `qm create` um `--bios ovmf` und führe nach der Zeile `qm disk import` `qm set 9000 --efidisk0 local-lvm:1,efitype=4m,pre-enrolled-keys=0` aus, wodurch Secure Boot aus bleibt. Weil die EFI-Disk erst nach dem Import angelegt wird, bleibt das importierte Image `vm-9000-disk-0`, also der Name, den der nächste Befehl erwartet. Das Konsolen-Banner erscheint auf der VGA-Konsole und auf der seriellen Konsole (`qm terminal 9000`).

### KVM mit libvirt

```bash
sudo cp bootimus-appliance-<version>-amd64.qcow2 /var/lib/libvirt/images/bootimus.qcow2
sudo qemu-img resize /var/lib/libvirt/images/bootimus.qcow2 64G
sudo virt-install --name bootimus --memory 2048 --vcpus 2 --osinfo linux2022 --import \
  --disk /var/lib/libvirt/images/bootimus.qcow2,bus=virtio \
  --network bridge=br0,model=virtio \
  --graphics none --console pty,target_type=serial
```

`br0` muss eine Host-Bridge im PXE-Netzwerk sein. Füge `--boot uefi` hinzu, um mit OVMF statt SeaBIOS zu booten.

### VMware Workstation und Fusion

Die `.vmdk` ist eine monolithische Sparse-Disk, die VMware unverändert einbindet.

1. Erstelle eine neue virtuelle Maschine mit dem benutzerdefinierten Assistenten und wähle, das Betriebssystem später zu installieren.
2. Gastbetriebssystem: **Linux**, Version **Other Linux 6.x kernel 64-bit** (oder der nächstliegende 64-Bit-Linux-Eintrag).
3. Wähle beim Festplattenschritt **Use an existing virtual disk** und dann die `.vmdk`. Behalte das vorhandene Format, wenn VMware anbietet, sie zu konvertieren.
4. Stell den Netzwerkadapter auf **Bridged**.
5. Vergrößere vor dem ersten Boot die Festplatte unter **Virtual Machine Settings → Hard Disk → Expand**.

BIOS- und UEFI-Firmware funktionieren beide für amd64. Das arm64-Image ist nur für UEFI.

### VirtualBox

1. Erstelle eine neue virtuelle Maschine mit Typ **Linux**, Version **Other Linux (64-bit)** und ohne Festplatte.
2. Füge unter **Settings → Storage** die `.vmdk` dem SATA-Controller hinzu.
3. Verbinde unter **Settings → Network** Adapter 1 mit **Bridged Adapter**.
4. Setze optional den Haken bei **Settings → System → Enable EFI**; beide Firmware-Typen funktionieren.

VirtualBox kann VMDK-Festplatten nicht vergrößern. Um der Appliance mehr Platz zu geben, klone die Festplatte nach VDI und vergrößere stattdessen diese:

```bash
VBoxManage clonemedium disk bootimus-appliance-<version>-amd64.vmdk bootimus.vdi --format VDI
VBoxManage modifymedium disk bootimus.vdi --resize 65536
```

Binde dann `bootimus.vdi` anstelle der `.vmdk` ein.

## Erster Boot

1. GRUB wartet drei Sekunden und startet dann Alpine. Boot-Meldungen gehen sowohl auf den Bildschirm als auch auf die erste serielle Schnittstelle.
2. Alpine bringt `eth0` per DHCP hoch.
3. Der Dienst `bootimus-firstboot` erweitert Root-Partition und Dateisystem in jeden ungenutzten Platz auf der Festplatte.
4. Bootimus startet. Beim ersten Start legt es den Benutzer `admin` mit einem zufälligen Passwort an; die Appliance speichert dieses Passwort in `/var/lib/bootimus/admin-password.txt` (nur für root lesbar).
5. Die Konsole zeigt ein Banner wie dieses, auf dem Bildschirm und auf der seriellen Konsole:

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

6. Öffne das Admin-UI von einem anderen Rechner im Netzwerk und melde dich als `admin` mit diesem Passwort an. Ändere es mit **Reset Password** auf der Seite **Users**.
7. Lade ISOs hoch oder scanne sie ein. Sie werden unter `/var/lib/bootimus/isos` gespeichert und sofort an PXE-Clients ausgeliefert.

Das Banner wird bei jedem Boot neu erzeugt und nach jedem Konsolen- oder SSH-Login erneut angezeigt (führe `bootimus-info` aus, um es jederzeit auszugeben). Die Passwortzeile erscheint, solange `admin-password.txt` existiert. Sobald du das Passwort an einem sicheren Ort abgelegt hast, führe `bootimus-info --forget-password` aus: Der Befehl löscht die Datei und entfernt die Zeile sofort aus dem Konsolen-Banner. Löschst du die Datei von Hand, bleibt die Zeile bis zum nächsten Boot oder Neustart des Dienstes auf dem Anmeldebildschirm stehen. Das erzeugte Passwort steht außerdem in `/var/log/bootimus.log`, das nur root lesen kann; ändere es deshalb nach der ersten Anmeldung. Wenn du es verlierst, setze es an der Konsole mit `bootimus user set-password admin` zurück.

## An der Appliance anmelden

- **Konsole**: Melde dich als `root` an. An der lokalen Konsole (Bildschirm oder serielle Schnittstelle) gibt es kein Passwort, bis du mit `passwd` eines setzt. Wer physischen Zugang oder Zugang zur Hypervisor-Konsole hat, hat daher root-Rechte, wie bei den meisten Appliances.
- **SSH**: `sshd` läuft auf Port 22 und akzeptiert für root nur Schlüssel-Authentifizierung. Füge zuerst über die Konsole deinen öffentlichen Schlüssel zu `/root/.ssh/authorized_keys` hinzu.

Login-Shells laden `/etc/conf.d/bootimus`, sodass Bootimus-CLI-Befehle wie `bootimus user list` oder `bootimus user set-password admin` ohne zusätzliche Flags mit der Datenbank der Appliance arbeiten.

## Festplattenlayout und Vergrößerung

Das Image verwendet eine GPT-Partitionstabelle:

| Partition | Größe | Inhalt |
| --- | --- | --- |
| 1 | 1 MiB | BIOS-Boot-Partition (GRUB für Legacy-BIOS) |
| 2 | 256 MiB | EFI-Systempartition, FAT32, Label `BOOTIMUS`, eingehängt unter `/boot/efi` |
| 3 | Rest der Festplatte | ext4-Root-Dateisystem, Label `bootimus`: Alpine plus `/var/lib/bootimus` |

Bei jedem Boot prüft `bootimus-firstboot`, ob hinter Partition 3 ungenutzter Platz vorhanden ist. Falls ja, führt es `growpart` aus, das auch den Backup-GPT-Header an das neue Ende der Festplatte verschiebt, und vergrößert dann das ext4-Dateisystem im laufenden Betrieb mit `resize2fs`. Das deckt beide Fälle ab:

- **USB-Stick oder Festplatte größer als das Image**: Das gesamte Gerät wird ab dem ersten Boot genutzt.
- **Virtuelle Festplatte später vergrößert**: Fahre die VM herunter, vergrößere die Festplatte im Hypervisor und boote erneut. Wenn der Hypervisor die Festplatte bei laufender VM vergrößern kann, führe stattdessen `rc-service bootimus-firstboot restart` aus, statt neu zu starten.

Das Konsolenprotokoll zeigt die resultierende Größe (`Root filesystem size: ... MiB`), und die Zeile **Storage** im Banner zeigt den freien Platz.

## Netzwerk

`/etc/network/interfaces` konfiguriert DHCP auf `eth0`. Für eine statische Adresse ersetze den `dhcp`-Abschnitt:

```
auto eth0
iface eth0 inet static
    address 192.168.1.10/24
    gateway 192.168.1.1
```

und trage deinen DNS-Server in `/etc/resolv.conf` ein. Übernimm die Änderung mit `rc-service networking restart && rc-service bootimus restart`.

Beim Start teilt die Appliance Bootimus mit, welche Adresse es PXE-Clients ankündigen soll: die IPv4-Adresse der Schnittstelle mit der Default-Route oder, wenn es keine Default-Route gibt, die der ersten Schnittstelle mit einer Adresse. Setze `BOOTIMUS_SERVER_ADDR` oder `BOOTIMUS_BIND_INTERFACE` in `/etc/conf.d/bootimus`, um sie auf Rechnern mit mehr als einem Netzwerk selbst festzulegen. Hat die Appliance beim Start von Bootimus noch keine IPv4-Adresse, etwa weil das Kabel erst später eingesteckt wurde oder der DHCP-Server langsam geantwortet hat, startet Bootimus von selbst neu, sobald eine Adresse vorhanden ist.

## Einstellungen

`/etc/conf.d/bootimus` enthält die Bootimus-Einstellungen als Umgebungsvariablen. Jede entspricht einem Flag von `bootimus serve` (führe `bootimus serve --help` aus, um die vollständige Liste zu sehen):

| Variable | Standardwert der Appliance | Zweck |
| --- | --- | --- |
| `BOOTIMUS_DATA_DIR` | `/var/lib/bootimus` | ISOs, Boot-Dateien, SQLite-Datenbank, Samba-Zustand |
| `BOOTIMUS_PROXY_DHCP_ENABLED` | `true` | PXE-Anfragen neben deinem bestehenden DHCP-Server beantworten |
| `BOOTIMUS_WINDOWS_SMB_ENABLED` | `true` | `smbd` für unbeaufsichtigte Windows-Installationen ausführen |
| `BOOTIMUS_HTTP_PORT` | `8080` | PXE-HTTP-Port |
| `BOOTIMUS_ADMIN_PORT` | `8081` | Port des Admin-UI |
| `BOOTIMUS_TFTP_PORT` | `69` | TFTP-Port |
| `BOOTIMUS_SERVER_ADDR` | erkannt | An PXE-Clients angekündigte Adresse |
| `BOOTIMUS_BIND_INTERFACE` | nicht gesetzt | Alle Listener an eine einzige Schnittstelle binden |
| `BOOTIMUS_ADMIN_TLS_ENABLED` | nicht gesetzt | Admin-UI per HTTPS mit einem selbstsignierten Zertifikat ausliefern |

Übernimm Änderungen mit `rc-service bootimus restart`. Der Dienst läuft unter `supervise-daemon`, der Bootimus neu startet, wenn es sich beendet, und protokolliert nach `/var/log/bootimus.log` (beim Start des Dienstes nach `bootimus.log.1` verschoben, wenn das Protokoll größer als 10 MiB ist).

## Windows-Installationen über SMB

Bootimus startet und verwaltet sein eigenes `smbd`; es gibt keinen separaten Samba-Dienst und keine `/etc/samba/smb.conf` zum Bearbeiten. Bootimus schreibt seine Konfiguration nach `/var/lib/bootimus/smb/smb.conf` und fügt für jedes Windows-Image, das du mit **Patch SMB** in den Eigenschaften des Images auf der Seite **Images** vorbereitest, eine schreibgeschützte Gastfreigabe hinzu. Windows-Clients verbinden sich immer über Port 445. Zum Windows-Ablauf siehe [Images](images.md) und [Auto-Install](auto-install.md).

## Vorbehalte

- **Nur kabelgebundenes Netzwerk.** Es ist keine WLAN-Firmware enthalten, und PXE über WLAN ist ohnehin nicht praktikabel.
- **Koexistenz mit proxyDHCP.** Wenn etwas anderes im Netzwerk bereits PXE-Boot-Dateien ankündigt (dnsmasq, ein Windows-WDS-Server, ein weiteres Bootimus), konkurrieren zwei Proxys miteinander. Setze `BOOTIMUS_PROXY_DHCP_ENABLED=false` oder schalte den anderen ab.
- **Die Appliance ist zustandsbehaftet.** ISOs, Clients, Einstellungen und die Datenbank liegen auf der Festplatte der Appliance. Nutze regelmäßig **Download Backup** unter Settings, besonders wenn sie von einem USB-Stick läuft.
- **Aktualisieren.** Ein neues Release aktualisiert eine bestehende Appliance nicht an Ort und Stelle. Kopiere entweder die neue `bootimus-linux-<arch>`-Binary aus dem Release über `/usr/local/bin/bootimus` und führe `rc-service bootimus restart` aus, oder starte ein frisches Image und stelle ein Backup wieder her. `apk upgrade` aktualisiert die Alpine-Pakete; Kernel-Updates funktionieren weiterhin, weil GRUB immer `/boot/vmlinuz-lts` und `/boot/initramfs-lts` lädt.

## Das Image selbst bauen

Voraussetzungen auf dem Build-Host:

- Linux mit Docker, das `--privileged`-Container und Loop-Devices ausführen kann
- Go (die Version aus `go.mod`), um Bootimus zu kompilieren
- Etwa 4 GB freier Speicherplatz

```bash
make appliance          # the host's architecture
make appliance-amd64
make appliance-arm64
```

Jeder Build hinterlässt drei Dateien in `appliance/build/`:

- `bootimus-appliance-<version>-<arch>.img` (Raw-Disk-Image)
- `bootimus-appliance-<version>-<arch>.qcow2` (komprimiertes qcow2)
- `bootimus-appliance-<version>-<arch>.vmdk` (monolithisches Sparse-VMDK)

Der Build läuft in einem privilegierten `alpine`-Container. Er installiert Pakete vom Alpine-Mirror über HTTPS und prüft sie gegen die Alpine-Signaturschlüssel; der Host braucht nur Docker. Für die jeweils andere Architektur zu bauen erfordert `qemu-user-static` und `binfmt_misc` auf dem Host, oder du baust auf einem nativen Rechner. Wenn `bootimus-linux-<arch>` bereits im Wurzelverzeichnis des Repositorys existiert (aus `make binaries`), verwendet der Build diese Datei wieder, statt zu kompilieren.

Einstellungen für `appliance/build.sh`, als Umgebungsvariablen übergeben:

| Variable | Standard | Zweck |
| --- | --- | --- |
| `IMAGE_SIZE_BYTES` | `2147483648` (2 GiB) | Größe des Images; mindestens 1 GiB. Die Appliance wächst ohnehin auf die Größe ihrer Festplatte, daher muss das selten geändert werden. |
| `ALPINE_BRANCH` | `v3.24` | Alpine-Release-Branch |
| `ALPINE_MIRROR` | `https://dl-cdn.alpinelinux.org/alpine` | Alpine-Mirror; muss `https://` sein |
| `VERSION` | Inhalt von `VERSION` | Version, die in die Binary und die Dateinamen eingebettet wird |

Um ein amd64-Image in QEMU auszuprobieren, führe `make test-appliance` aus (UEFI; ergänze `APPLIANCE_FIRMWARE=bios` für SeaBIOS). Es bootet auf einer 16-GiB-Copy-on-Write-Festplatte, sodass das gebaute Image unverändert bleibt, und leitet das Admin-UI an `http://localhost:18081` weiter. `make test-appliance-boot` führt die Headless-Prüfung aus, die CI bei jeder Änderung an der Appliance ausführt: Sie bootet das Raw-Image unter UEFI und das qcow2 unter BIOS jeweils zweimal: zuerst auf einer 8-GiB-Festplatte, dann erneut, nachdem diese Festplatte auf 12 GiB vergrößert wurde. Bei jedem Boot meldet sie sich mit dem Passwort aus dem Konsolen-Banner an und prüft, dass das Root-Dateisystem gewachsen ist. CI baut außerdem das arm64-Image und bootet es auf dieselbe Weise unter UEFI.

## Anpassen

- **`appliance/mkimage.sh`** läuft im Build-Container: Partitionierung, die Alpine-Paketliste, GRUB sowie die Konvertierung nach qcow2 und VMDK. Füge hier Pakete zur `apk add`-Liste hinzu.
- **`appliance/setup.sh`** läuft im neuen Root-Dateisystem: Dienste, serielle Konsole, Hostname.
- **`appliance/overlay/`** wird unverändert in das Root-Dateisystem kopiert:
  - `etc/conf.d/bootimus`: Bootimus-Einstellungen
  - `etc/init.d/bootimus`, `etc/init.d/bootimus-firstboot`: die OpenRC-Dienste
  - `etc/network/interfaces`: Netzwerkkonfiguration
  - `etc/profile.d/bootimus-motd.sh` und `usr/local/bin/bootimus-info`: das Login- und Konsolen-Banner

Führe nach jeder Änderung erneut `make appliance` aus.
