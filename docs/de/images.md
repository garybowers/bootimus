#  Leitfaden zur Image-Verwaltung

Kompletter Leitfaden zur Verwaltung von ISO-Images, zum Extrahieren von Boot-Dateien und zur Behandlung von Sonderfällen wie Debian-/Ubuntu-Netboot.

##  Inhaltsverzeichnis

- [Images hinzufügen](#images-hinzufügen)
- [Prüfsummen und Update-Benachrichtigungen](#prüfsummen-und-update-benachrichtigungen)
- [Unified Kernel Images (UKI)](#unified-kernel-images-uki)
- [OpenBSD und NetBSD](#openbsd-und-netbsd)
- [WinPE und Rettungsmedien](#winpe-und-rettungsmedien)
- [Eigenes Boot-Skript](#eigenes-boot-skript)
- [Kernel-Extraktion](#kernel-extraktion)
- [Netboot-Unterstützung](#netboot-unterstützung)
- [Speicherbedarf von Casper-Live-ISOs](#speicherbedarf-von-casper-live-isos)
- [Unterstützte Distributionen](#unterstützte-distributionen)
- [Fehlersuche](#fehlersuche)

## Images hinzufügen

### Upload per Web-Oberfläche

1. Zum Admin-Panel navigieren: `http://your-server:8081`
2. Auf Button **"Upload ISO"** klicken
3. ISO-Datei per Drag & Drop oder Klick auswählen
4. Optional Beschreibung hinzufügen
5. **"Public"** anhaken, um sie für alle Clients verfügbar zu machen
6. **"Upload"** klicken

**Upload-Limits**: 10 GB pro Datei

### Upload per API

```bash
curl -u admin:password -X POST http://localhost:8081/api/images/upload \
  -F "file=@/path/to/ubuntu-24.04-live-server-amd64.iso" \
  -F "description=Ubuntu 24.04 LTS Server" \
  -F "public=true"
```

### Von URL herunterladen

ISOs direkt auf den Server laden, ohne lokalen Upload:

**Per Web-Oberfläche**:
1. Auf Button **"Download from URL"** klicken
2. ISO-Download-URL eingeben
3. Beschreibung hinzufügen
4. **"Download"** klicken

**Per API**:
```bash
curl -u admin:password -X POST http://localhost:8081/api/images/download \
  -H "Content-Type: application/json" \
  -d '{
    "url": "https://releases.ubuntu.com/24.04/ubuntu-24.04-live-server-amd64.iso",
    "description": "Ubuntu 24.04 LTS Server"
  }'
```

**Fortschritt überwachen**:
```bash
curl -u admin:password http://localhost:8081/api/downloads/progress?filename=ubuntu-24.04-live-server-amd64.iso
```

### Aufgaben im Hintergrund

Downloads und Extraktionen laufen auf dem Server und gehen deshalb weiter, wenn du die Seite verlässt oder den Browser schließt. Die Glocke in der Titelleiste zeigt, wie viele Aufgaben laufen oder warten. Sie öffnet eine Liste mit dem Fortschritt und meldet, wenn eine Aufgabe fertig ist oder fehlschlägt, auch wenn du gerade nicht da warst. Aufgaben von Paketspiegeln und Festplatten-Images stehen in derselben Liste.

- **Gleichzeitig**: bis zu zwei Image-Downloads, zwei Netboot- oder Tool-Downloads und zwei Extraktionen. Der Rest wartet.
- **Unfertige Dateien**: Ein Download bekommt seinen richtigen Namen erst, wenn er vollständig ist und die Prüfsumme stimmt. Bis dahin ist er eine versteckte Datei `.bootimus-….partial`, die Scans ignorieren und das Boot-Menü nie anbietet.
- **Abbrechen und wiederholen**: Abbrechen entfernt die unfertige Datei. Wiederholen beginnt von vorn.
- **Neustarts**: Wird Bootimus beendet, erscheinen seine Aufgaben als **Unterbrochen** und lassen sich wiederholen. Von selbst starten sie nicht wieder.
- **Verlauf**: Beendete Aufgaben bleiben 30 Tage in der Liste, höchstens 100. Beim Leeren der Liste werden keine Images gelöscht.

Uploads sind anders: Die Datei kommt aus deinem Browser. Lass die Seite geöffnet, bis der Upload fertig ist.

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/jobs
curl -H "Authorization: Bearer $TOKEN" -X POST "http://localhost:8081/api/jobs/cancel?id=12"
curl -H "Authorization: Bearer $TOKEN" -X POST "http://localhost:8081/api/jobs/retry?id=12"
bootimus jobs
```

### Prüfsummen und Update-Benachrichtigungen

**Verifikation beim Download.** Wird ein ISO über **Get Images** (den eingebauten Katalog) geholt, sucht Bootimus daneben nach einer veröffentlichten Prüfsummendatei (`SHA256SUMS`, `sha256sum.txt` und ähnliche) und hasht den Download, während er hereinströmt. Bei einer Abweichung schlägt der Download fehl und die Datei wird entfernt, sodass ein abgeschnittenes oder manipuliertes Image nie ins Boot-Menü gelangt. Downloads von einer einfachen URL lassen sich ebenfalls verifizieren, indem du `/api/images/download` ein `sha256` oder eine `checksum_url` mitgibst:

```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/images/download \
  -H "Content-Type: application/json" \
  -d '{"url": "https://releases.ubuntu.com/24.04.4/ubuntu-24.04.4-live-server-amd64.iso",
       "checksum_url": "https://releases.ubuntu.com/24.04.4/SHA256SUMS"}'
```

Verifizierte Images tragen in der Image-Liste ein **✓ Verified**-Badge und zeigen die aufgezeichnete SHA-256 im Eigenschaften-Panel des Images. Images, die ohne veröffentlichte Prüfsumme heruntergeladen oder von Hand hochgeladen wurden, sind als **Unverified** markiert; füge im Eigenschaften-Panel eine SHA-256 oder die URL einer Prüfsummendatei ein und klicke **Verify**, um die Datei im Hintergrund zu hashen (`POST /api/images/verify?filename=…`, dieselbe URL per `GET` abfragen).

**Neuere Releases.** Einmal täglich (und bei **Settings → Housekeeping → Check now** oder `POST /api/catalogue/check`) vergleicht Bootimus die installierten Images mit dem Katalog. Ein aus dem Katalog heruntergeladenes Image wird über Distribution und Release-Linie zugeordnet, sodass `ubuntu-24.04.3-desktop-amd64.iso` markiert wird, sobald `24.04.4` erscheint; Images, die vor dieser Funktion hinzugekommen sind, werden anhand der Form des Dateinamens zugeordnet. Markierte Images tragen ein **Update available**-Badge und einen Button **Download newer version** im Eigenschaften-Panel, Tools zeigen dasselbe Badge mit **Download newer**, und das Dashboard zählt die ausstehenden Updates. Die Prüfung nutzt den Online-Katalog, wenn Remote-Profil-Updates erlaubt sind, und fällt auf den im Binary eingebauten Katalog zurück, wenn `--disable-remote-profiles` gesetzt ist. Entferne den Haken bei **Check the catalogue daily** unter Housekeeping, um sie abzuschalten.

### Mit Ordnern organisieren

ISOs in Unterverzeichnissen werden im Boot-Menü automatisch gruppiert:

```
/data/isos/
├── ubuntu-24.04.iso              # ungruppiert
├── linux/                        # Gruppe "linux"
│   ├── debian-12.iso
│   └── servers/                  # Untergruppe "servers" unter "linux"
│       └── truenas-scale.iso
└── windows/                      # Gruppe "windows"
    └── win11.iso
```

Gruppen werden beim Start und beim Scannen automatisch angelegt. Sie lassen sich auch manuell im Tab Gruppen im Admin-UI verwalten. Ein Ordner behält seine Gruppe, wenn du sie umbenennst oder verschiebst, und ein Image, das du in eine andere Gruppe verschiebst, bleibt auch nach dem nächsten Scan dort.

### Boot-Menü anordnen

Jede Image-Gruppe ist ein Untermenü. **Boot Menu → Menu contents** zeigt alle Einträge in Menüreihenfolge. Dort kannst du:

- Untermenüs anlegen, umbenennen, beschreiben, verschachteln, ausblenden und löschen
- Einträge mit den Pfeilschaltflächen oder durch Ziehen umsortieren
- Images, Untermenüs und Tools in ein Untermenü oder zurück ins Hauptmenü verschieben
- eigene Überschriften hinzufügen sowie **Boot from Local Disk**, **Drop to iPXE shell** und **Reboot** pro Menü hinzufügen oder entfernen

Jede Änderung wird sofort gespeichert und erscheint im Emulator neben der Liste. Alles geht auch allein mit der Tastatur; Nutzer mit Leserechten sehen die Anordnung.

- **Von selbst ändert sich nichts.** Solange du nichts anordnest, behält das Menü seine automatische Reihenfolge. **Restore automatic order** stellt sie später wieder her. In einem angeordneten Menü zählt das Feld **Order** einer Gruppe nicht mehr.
- **Zugriffsregeln gelten weiter.** Die Liste zeigt alles; ein Client bekommt nur die Images, die er booten darf. Ein Untermenü, in dem ein Client nichts sehen darf, bleibt für ihn verborgen. Image-Passwörter werden wie gewohnt abgefragt.
- **Nichts geht verloren.** Neue Images und Gruppen erscheinen von selbst im Menü. Löschst du ein Untermenü, wandern seine Images und Untermenüs ins Hauptmenü und seine Tools zurück ins Tools-Menü. Das Hauptmenü bietet immer **Boot from Local Disk** an, und aus jedem Untermenü führt ein Weg zurück.
- **Standardeintrag.** Liegt das Image für den nächsten Boot, das Profil-Image oder das SAN-Ziel eines Clients in einem Untermenü, wählt das Hauptmenü dieses Untermenü vor und das Untermenü den Eintrag. Der Countdown läuft dann einmal pro Menü.

**Per API**:
```bash
curl -u admin:password http://localhost:8081/api/boot-menu/layout

curl -u admin:password -X PUT http://localhost:8081/api/boot-menu/layout \
  -H "Content-Type: application/json" \
  -d '{"menus":[{"id":3,"entries":["image:debian-13.iso","tool:memtest86plus","heading:Leave","back"]}]}'
```

Menü `0` ist das Hauptmenü; die anderen Nummern sind Gruppen-IDs. Ein aufgeführtes Image oder `group:<id>` wird in dieses Menü verschoben. Alle Eintragsschlüssel stehen in der API-Referenz.

### Bestehende ISOs scannen

Wenn du ISOs manuell ins Daten-Verzeichnis (oder Unterverzeichnisse) kopierst:

1. ISO-Dateien ins Verzeichnis `/data/isos/` (oder Unterverzeichnisse) kopieren
2. Auf **"Scan for ISOs"** im Admin-Panel klicken
3. Bootimus erkennt und registriert neue ISOs und legt Gruppen aus Ordnern an

**Per API**:
```bash
curl -u admin:password -X POST http://localhost:8081/api/scan
```

## Unified Kernel Images (UKI)

Ein Unified Kernel Image (UKI) ist eine einzelne EFI-Anwendung, die einen Linux-Kernel, seine initrd und seine Kernel-Kommandozeile bündelt. Bootimus bootet UKIs direkt, ganz ohne Extraktion.

**UKI hinzufügen**: Lade die `.efi`-Datei hoch, lade sie von einer URL herunter oder kopiere sie nach `/data/isos/` und scanne, genau wie bei einer ISO. Bootimus registriert nur `.efi`-Dateien, die UKIs sind (EFI-Anwendungen mit einer `.linux`-Sektion); andere EFI-Programme werden abgelehnt, und Dateien im extrahierten Ordner einer ISO werden ignoriert.

**Boot-Parameter**: Die in der `.cmdline`-Sektion des UKI eingebettete Kommandozeile wird beim ersten Hinzufügen in die Boot-Parameter des Images übernommen, sodass du sie in den Image-Eigenschaften sehen und ändern kannst. Bootimus bootet das Image mit:

```
kernel http://<server>:8080/isos/<image>.efi <boot parameters>
```

Bei deaktiviertem Secure Boot ersetzen diese Parameter die eingebettete Kommandozeile, deshalb ist die eingebettete vorausgefüllt. Bei aktiviertem Secure Boot ignoriert der systemd-stub in den meisten UKIs sie und verwendet immer die eingebettete Kommandozeile.

**Nur UEFI**: UKIs sind EFI-Programme, daher können Legacy-BIOS-Clients sie nicht booten. Wählt man eines auf einem BIOS-Client, erscheint ein Hinweis, dass UEFI nötig ist.

## OpenBSD und NetBSD

OpenBSD und NetBSD booten nicht aus einem Kernel und einer initrd nach Linux-Art. Beide bringen ihren eigenen zweistufigen Netzwerk-Loader mit, und der spricht nur TFTP: er holt seine Konfigurationsdatei und den Installations-Kernel aus dem Wurzelverzeichnis des TFTP-Servers. Bootimus unterstützt beide, indem es diese Dateien aus dem Installations-ISO extrahiert und über seinen TFTP-Server ausliefert; der TFTP-Port muss also für Clients erreichbar sein (für PXE selbst ist er das ohnehin).

**Image hinzufügen**: lade `install77.iso` (oder `cd77.iso`) für OpenBSD bzw. `NetBSD-10.1-amd64.iso` für NetBSD hoch und führe dann wie bei jedem anderen ISO **Extract Kernel/Initrd** aus. Die Extraktion kopiert die Loader und den Installations-Kernel in einen Ordner `bsd/` neben dem ISO und entpackt den vollständigen ISO-Baum, damit der Installer seine Sets von `http://<server>:8080/boot/<image>/iso/` holen kann.

| Distribution | Aus dem ISO übernommene Loader | Kernel |
|--------------|--------------------------------|--------|
| OpenBSD | `pxeboot` (BIOS), `BOOTX64.EFI`, `BOOTIA32.EFI`, `BOOTAA64.EFI` (UEFI) aus `/<version>/<arch>/` | `bsd.rd` |
| NetBSD | `pxeboot_ia32.bin` (BIOS) aus `/<arch>/installation/misc/`, `bootx64.efi` (UEFI), sofern das ISO eines enthält | `netbsd-INSTALL.gz` |

**So läuft der Boot**: der Menüeintrag chainloadet ein kleines iPXE-Skript auf dem HTTP-Port, das festhält, dass dieser Client (per IP-Adresse) dieses Image gewählt hat, und dann den passenden Loader per TFTP aus `bsd/<image>/` chainloadet. In den folgenden 15 Minuten werden Anfragen von dieser IP nach den Dateien, die die Loader im TFTP-Wurzelverzeichnis suchen (`etc/boot.conf`, `etc/random.seed`, `bsd.rd`, `bsd` bei OpenBSD; `boot.cfg`, `EFI/NetBSD/boot.cfg`, `netbsd` und `netbsd-INSTALL.gz` bei NetBSD), aus diesem Image beantwortet. Die Konfigurationsdatei wird on the fly erzeugt und verweist den Loader auf den Kernel unter `bsd/<image>/`, explizite Pfade funktionieren also ebenfalls. Fehlt dem ISO der Loader für die Firmware des Clients, sieht der Client einen entsprechenden Hinweis und kehrt ins Menü zurück.

**Serielle Konsole und andere Loader-Einstellungen**: trage zusätzliche Loader-Konfigurationszeilen, durch Semikolons getrennt, in die **Boot Parameters** des Images ein. Bei OpenBSD werden sie an die erzeugte `boot.conf` angehängt, zum Beispiel `stty com0 115200;set tty com0`. Bei NetBSD werden sie an die erzeugte `boot.cfg` angehängt, zum Beispiel `consdev=com0`.

**Bekannte Einschränkungen**:

- Diese Unterstützung ist neu und noch nicht auf echter Hardware verifiziert. Bitte melde, was funktioniert und was nicht.
- NetBSDs `pxeboot_ia32.bin` führt nach dem Laden einen eigenen DHCP-Austausch durch und liest das DHCP-Feld `filename`, um zwischen NFS und TFTP zu entscheiden. Ohne `tftp:`-Präfix dort fällt es auf NFS zurück, was Bootimus zu diesem Zweck nicht bereitstellt. Meldet der Loader, dass er `boot.cfg` oder den Kernel nicht öffnen kann, tippe an seinem Prompt `boot tftp:bsd/<image>/netbsd-INSTALL.gz` oder gib NetBSD-Clients auf deinem DHCP-Server `filename "tftp:boot.cfg";` mit. OpenBSDs Loader verwenden immer TFTP und brauchen keinen solchen Schritt.
- Die Zuordnung pro Client ist an die IP-Adresse gebunden, zwei Clients hinter derselben NAT-Adresse, die innerhalb von 15 Minuten verschiedene BSD-Images booten, bekämen also dieselbe Konfiguration.
- Autoinstall ist für die BSD-Installer noch nicht angebunden. Die Installer können ihre Sets trotzdem per HTTP aus dem entpackten ISO-Baum holen.

## WinPE und Rettungsmedien

Bootimus bootet Windows-Installer über [wimboot](https://ipxe.org/wimboot), und derselbe Weg deckt jetzt WinPE-basierte Rettungsmedien ab, etwa Sergei Strelecs WinPE, Active@ Boot Disk und Hiren's BootCD PE.

**Unterstützte Layouts**: jedes ISO mit einer `BCD` (unter `boot/` oder `efi/microsoft/boot/`), `boot/boot.sdi` und mindestens einer `.wim`-Datei. Installationsmedien haben zusätzlich `sources/install.wim` oder `install.esd`; Medien ohne eine solche Datei werden als Profil **WinPE / Rescue Media** (`winpe`) statt als **Windows** eingestuft, sodass weder Auto-Install noch SMB-Behandlung auf sie angewandt wird. WIM-Dateien in den ersten vier Verzeichnisebenen werden gefunden, Strelecs `SSTR/*.wim` und ähnliche Layouts funktionieren also, ohne etwas umzubenennen.

**WIM wählen**: nach der Extraktion listet das Eigenschaften-Panel des Images jede gefundene WIM mit ihrer Größe auf. Wähle die, die wimboot laden soll, und, wenn eine WIM mehrere Images enthält, den Image-Index. Der Index wird nur dann an die wimboot-Zeile angehängt, wenn er größer als eins ist, und ein explizites `index=` in den Boot-Parametern hat Vorrang. Dasselbe lässt sich per API setzen:

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"wim_path":"SSTR/strelec10x64Eng.wim","wim_index":1}' \
  "http://localhost:8081/api/images/winpe?filename=WinPE_Strelec.iso"
```

**So bootet es**: Enthält die gewählte WIM ihre eigene `BCD` und `boot.sdi`, wie bei Windows-Installationsmedien unter `\Windows\Boot\DVD\PCAT`, wird nur diese WIM an den Client gesendet und wimboot entnimmt ihr beide Dateien. Das vermeidet den schwarzen Bildschirm, den manche Medien zeigen, wenn die DVD-BCD verwendet wird. Eine WIM ohne diese Dateien, etwa ein mit `MakeWinPEMedia` aus dem Windows ADK gebautes WinPE, wird zusammen mit `BCD` und `boot.sdi` vom ISO gesendet. Bootimus prüft die WIM mit `wimlib-imagex` beim Entpacken des Images und bei jedem Speichern der Eigenschaften oder der WIM-Auswahl; ein mit einer älteren Version entpacktes Image wird also korrigiert, sobald du seine Eigenschaften einmal speicherst. Boot-Parameter beschränken sich auf wimboots eigene Optionen (`rawbcd`, `rawwim`, `gui`, `linear`, `quiet`, `pause`, `index`, `initrdfile`), genau wie bei Windows-Installern.

**Einschränkungen**:

- Programme, die die Rettungsumgebung auf ihrem eigenen Boot-Medium erwartet (zum Beispiel Strelecs `SSTR`-Ordner mit portablen Tools), liegen nicht in der WIM und fehlen nach einem PXE-Boot deshalb, sofern die Umgebung sie nicht selbst übers Netzwerk holen kann. Der WinPE-Desktop selbst und die in die WIM eingebauten Tools funktionieren.
- Medien, die eigene BCD-Einträge brauchen (eigene `bootmgr`-Menüs, Auswahlmenüs für mehrere WIMs), booten direkt in die gewählte WIM, statt dieses Menü anzuzeigen. Ein [eigenes Boot-Skript](#eigenes-boot-skript) kann stattdessen die Boot-Dateien des Mediums laden.
- Nackte `.wim`-Dateien lassen sich noch nicht einzeln hochladen; lege sie auf ein ISO mit `BCD` und `boot.sdi` oder verwende ein vollständiges Rettungs-ISO.

## Eigenes Boot-Skript

Jedes Image kann eigene iPXE-Befehle mitbringen. Ist das Feld **Custom Boot Script** in den Image-Eigenschaften ausgefüllt, sendet Bootimus diese Befehle anstelle der erzeugten und ignoriert Boot-Methode, Boot-Parameter, Kernel- und Initrd-Auswahl sowie die WIM-Auswahl des Images. Ein leeres Feld stellt die erzeugten Befehle wieder her.

Alles um das Skript herum schreibt Bootimus weiterhin selbst: den Menüeintrag, die Abfrage des Image-Passworts, das Auswahlmenü für Antwortdateien und den Rücksprung ins Menü, wenn das Skript endet. Schreibe nur die Befehle, die das Image laden und starten, und beende Befehle, die fehlschlagen können, mit `|| goto failed`, damit der Client ins Menü zurückkehrt:

```
kernel {{BASE_URL}}/wimboot
initrd {{BASE_URL}}/boot/{{CACHE_DIR}}/iso/Boot/BCD BCD
initrd {{BASE_URL}}/boot/{{CACHE_DIR}}/iso/Boot/boot.sdi boot.sdi
initrd {{BASE_URL}}/boot/{{CACHE_DIR}}/iso/sources/boot.wim boot.wim
boot || goto failed
```

Platzhalter werden für jeden Client ersetzt:

| Platzhalter | Wert |
|-------------|------|
| `{{BASE_URL}}` | URL des Boot-Servers, zum Beispiel `http://192.168.1.10:8080`. Auf einem Replica ist das die URL des Primary für Images, die das Replica nicht gespiegelt hat |
| `{{CACHE_DIR}}` | Ordner des Images unter `/boot/`, URL-kodiert |
| `{{FILENAME}}` | ISO-Dateiname, wie er unter `/isos/` ausgeliefert wird, URL-kodiert |
| `{{SERVER_ADDR}}` | Serveradresse ohne Schema und Port |
| `{{MAC}}` | MAC-Adresse des bootenden Clients |
| `{{SQUASHFS}}` | URL des entpackten Squashfs, falls das Image eines hat |
| `{{AUTOINSTALL_URL}}` | URL der für den bootenden Client gerenderten Auto-Install-Datei |

Dasselbe Feld lässt sich über die API setzen; ein leerer String löscht es:

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"boot_script":"chain {{BASE_URL}}/isos/{{FILENAME}} || goto failed"}' \
  "http://localhost:8081/api/images?filename=custom.iso"
```

Gut zu wissen:

- Das Skript darf bis zu 16 KiB Text enthalten.
- Auto-Install-Parameter werden nicht automatisch ergänzt. Übergib `{{AUTOINSTALL_URL}}` selbst an den Installer, wo das Image es braucht.
- Eigene Labels teilen sich den Namensraum mit dem Menü. Gib ihnen ein eindeutiges Präfix; `start`, `failed`, `local` und Namen, die mit `iso`, `group` oder `tool-` beginnen, gehören Bootimus.
- Mit **Preview Menu** in einer Client-Zeile siehst du das Skript genau so, wie dieser Client es erhält.

## Kernel-Extraktion

Die meisten modernen ISOs unterstützen direktes HTTP-Booten über iPXEs `sanboot`-Befehl, der das ganze ISO herunterlädt und bootet. Das Extrahieren von Kernel und initrd bringt aber deutliche Vorteile:

###  Vorteile der Kernel-Extraktion

- **Schnellere Boot-Zeiten**: Nur Kernel/initrd herunterladen (~100 MB) statt komplettem ISO (1-10 GB)
- **Geringere Bandbreite**: Kritisch in Netzen mit mehreren Clients
- **Bessere Kompatibilität**: Manche ISOs unterstützen `sanboot` nicht sauber
- **Netzwerk-Installation**: Netboot-Dateien für Debian-/Ubuntu-Installer nutzen
- **UEFI Secure Boot**: Die Extraktion erkennt den signierten shim des ISOs, sodass Secure-Boot-Clients den Kernel verifizieren können — siehe den [Secure-Boot-Leitfaden](secure-boot.md)

Casper-basierte Live-ISOs (Ubuntu, Linux Mint und andere) sind eine Ausnahme vom ersten Punkt: Auch nach der Extraktion lädt der Client das gesamte ISO herunter, und zwar ins RAM. Siehe [Speicherbedarf von Casper-Live-ISOs](#speicherbedarf-von-casper-live-isos).

### Wie man extrahiert

**Per Web-Oberfläche**:
1. Zum Tab **Images** navigieren
2. Dein ISO-Image suchen
3. Auf **"Extract"** klicken
4. Bis zum Abschluss der Extraktion warten

**Per API**:
```bash
curl -u admin:password -X POST http://localhost:8081/api/images/extract \
  -H "Content-Type: application/json" \
  -d '{"filename": "ubuntu-24.04-live-server-amd64.iso"}'
```

### Manuelle Extraktion

Wenn der eingebaute Extraktor dein ISO nicht unterstützt, kannst du die Boot-Dateien manuell extrahieren, und Bootimus erkennt sie automatisch.

1. Lege ein Verzeichnis mit demselben Namen wie das ISO an (ohne `.iso`-Endung):
   ```bash
   mkdir -p data/isos/my-custom-distro/
   ```

2. Lege Kernel und initrd mit exakt diesen Namen in das Verzeichnis:
   ```
   data/isos/
   ├── my-custom-distro.iso
   └── my-custom-distro/
       ├── vmlinuz          # Kernel
       └── initrd           # initrd/initramfs
   ```

3. Klicke im Admin-Panel auf **"Scan for ISOs"** (oder starte bootimus neu). Das Image wird automatisch als extrahiert erkannt und auf die Kernel-Boot-Methode gesetzt.

Das funktioniert auch für ISOs in Unterverzeichnissen:
```
data/isos/linux/my-custom-distro.iso
data/isos/linux/my-custom-distro/vmlinuz
data/isos/linux/my-custom-distro/initrd
```

### Was extrahiert wird

Bootimus erkennt automatisch die Distribution und extrahiert:

- **Kernel**: `vmlinuz` (oder `linux`, `bzImage`)
- **Initrd**: `initrd`, `initrd.gz`, `initrd.lz`
- **Squashfs** (Ubuntu/Debian Live): `filesystem.squashfs`
- **Distributions-Metadaten**: OS-Typ, Boot-Parameter

**Speicherort der extrahierten Dateien**:
```
/data/isos/
├── ubuntu-24.04.iso                    # Original-ISO
└── ubuntu-24.04/                       # Extraktions-Verzeichnis
    ├── vmlinuz                         # Kernel
    ├── initrd                          # Initrd
    └── casper/
        └── filesystem.squashfs         # Squashfs-Dateisystem
```

### Automatische Boot-Methoden-Auswahl

Nach der Extraktion wählt Bootimus automatisch die optimale Boot-Methode:

| Distribution | Boot-Methode | Downloads |
|--------------|-------------|-----------|
| Ubuntu, Linux Mint und andere Casper-Live-ISOs | Kernel/initrd mit `iso-url=` | Gesamtes ISO, ins RAM (siehe [Speicherbedarf von Casper-Live-ISOs](#speicherbedarf-von-casper-live-isos)) |
| Debian Live | Kernel/initrd mit `fetch=` | Nur Squashfs |
| Ubuntu Server (Netboot) | Netboot | ~50 MB (Netboot-Dateien) |
| Debian Installer (Netboot) | Netboot | ~30 MB (Netboot-Dateien) |
| Arch Linux | HTTP-Boot | ~100 MB (Kernel/initrd) |
| Fedora/RHEL | HTTP-Boot | ~150 MB (Kernel/initrd + stage2) |

## Netboot-Unterstützung

Manche Installer-ISOs (Debian, Ubuntu Server) enthalten kein komplettes OS — sie sind so gebaut, dass sie während der Installation Pakete herunterladen. Für die unterstützt Bootimus den Download offizieller Netboot-Dateien.

Netboot-Dateien für Debian und Kali werden über HTTPS geladen und mit der von der Distribution veröffentlichten Datei `SHA256SUMS` verglichen. Lässt sie sich nicht abrufen oder weicht die Prüfsumme ab, wird nichts entpackt. Die eingebauten Boot-Tools werden genauso geprüft, wenn ihr Projekt eine Prüfsumme veröffentlicht; das Server-Log nennt die Tools, die nicht geprüft werden konnten.

###  Netboot-Bedarf erkennen

Wenn du ein Debian- oder Ubuntu-Server-Installer-ISO extrahierst, erkennt Bootimus, dass es Netboot braucht:

**Indikatoren**:
- ISO enthält `/install/`-Verzeichnis (nicht `/casper/`)
- Installer-Typ (nicht Live/Desktop)
- Kleine ISO-Größe (< 1 GB)

**Im Admin-Panel angezeigt**:
-  Badge "Netboot Required"
- 📥 Button "Download Netboot"

### Netboot-Dateien herunterladen

**Per Web-Oberfläche**:
1. Zum Tab **Images** navigieren
2. Installer-ISO mit Badge "Netboot Required" suchen
3. **"Download Netboot"** klicken
4. Auf Download und Extraktion warten

**Per API**:
```bash
curl -u admin:password -X POST http://localhost:8081/api/images/netboot/download \
  -H "Content-Type: application/json" \
  -d '{"filename": "debian-13.2.0-amd64-netinst.iso"}'
```

### Was sind Netboot-Dateien?

Netboot-Dateien sind offizielle, minimale Boot-Dateien der Distributionen:

**Debian-Netboot**:
- Quelle: `https://deb.debian.org/debian/dists/trixie/main/installer-amd64/current/images/netboot/netboot.tar.gz`
- Größe: ~30 MB
- Enthält: `vmlinuz`, `initrd.gz`, Installer-Dateien

**Ubuntu-Netboot**:
- Quelle: `http://archive.ubuntu.com/ubuntu/dists/noble/main/installer-amd64/current/legacy-images/netboot/netboot.tar.gz`
- Größe: ~50 MB
- Enthält: `vmlinuz`, `initrd.gz`, Installer-Dateien

### Wie Netboot funktioniert

1. **Client bootet**: Lädt Netboot-Kernel/initrd herunter (~50 MB)
2. **Installer startet**: Netboot-initrd startet den Netzwerk-Installer
3. **Paket-Download**: Installer lädt Pakete von Ubuntu-/Debian-Mirrors
4. **Installation**: OS wird direkt aus den Internet-Repositories installiert

**Vorteile**:
-  Immer die neuesten Pakete (keine veralteten ISO-Pakete)
-  Minimale Bandbreite zum PXE-Server (kein ISO-Download)
-  Geringerer Speicherbedarf
-  Offizielle, signierte Boot-Dateien

### Debian-Installer-Netboot

**Unterstützte ISOs**:
- `debian-*-netinst.iso` — Netzwerk-Installer
- Kleine Debian-Installer-ISOs mit `/install/`-Verzeichnis

**Erkennung**:
```
ISO-Struktur:
├── install/
│   ├── vmlinuz
│   └── initrd.gz
```

**Netboot-URL**: `https://deb.debian.org/debian/dists/trixie/main/installer-amd64/current/images/netboot/netboot.tar.gz`

**Boot-Parameter**: `priority=critical ip=dhcp`

### Ubuntu-Server-Netboot

**Unterstützte ISOs**:
- `ubuntu-*-live-server-*.iso` — Live-Server-Installer mit `/install/`-Verzeichnis
- Ältere Ubuntu-Server-Installer

**Erkennung**:
```
ISO-Struktur:
├── install/
│   ├── vmlinuz
│   └── initrd.gz
```

**Netboot-URL**: `http://archive.ubuntu.com/ubuntu/dists/noble/main/installer-amd64/current/legacy-images/netboot/netboot.tar.gz`

**Boot-Parameter**: `ip=dhcp`

###  Wichtig: Ubuntu Desktop vs. Server

Es gibt **zwei Arten** von Ubuntu-ISOs mit unterschiedlichen Boot-Methoden:

| Typ | ISO-Name-Pattern | Verzeichnis | Boot-Methode | Netboot? |
|------|------------------|-----------|-------------|----------|
| **Desktop/Live** | `ubuntu-*-desktop-*.iso` | `/casper/` | Casper mit `iso-url=` |  Nein |
| **Server-Installer** | `ubuntu-*-live-server-*.iso` (mit `/install/`) | `/install/` | Netboot |  Ja |

**Ubuntu Desktop** (`/casper/`):
- Enthält vollständiges Live-OS
- Nutzt Casper-Boot mit `iso-url=`; dabei wird das gesamte ISO ins RAM des Clients geladen (siehe [Speicherbedarf von Casper-Live-ISOs](#speicherbedarf-von-casper-live-isos))
- Keine Netboot-Unterstützung

**Ubuntu-Server-Installer** (`/install/`):
- Minimaler Netzwerk-Installer
- Benötigt Netboot-Dateien
- Lädt Pakete während der Installation
- Deutlich effizienter

## Speicherbedarf von Casper-Live-ISOs

Ubuntu Desktop und seine Varianten, der Live-Installer von Ubuntu Server, Linux Mint, Pop!_OS, elementary OS und Zorin OS starten alle über Casper, das Live-Boot-System von Ubuntu. Über das Netzwerk gebootet brauchen diese Images viel Arbeitsspeicher auf dem Client, weil das gesamte ISO ins RAM geladen wird.

### So booten Casper-Images standardmäßig

Nach der Extraktion nutzt ein Casper-Image die Boot-Methode **Kernel/Initrd**, und sein Distro-Profil liefert diese Kommandozeile:

```
boot=casper initrd=initrd ds=nocloud ip=dhcp root=/dev/ram0 iso-url=http://<server>:8080/isos/<image>.iso
```

1. iPXE lädt den extrahierten Kernel und die initrd von Bootimus.
2. Casper läuft aus der initrd, lädt das komplette ISO mit einem einzigen `wget` herunter und legt es im Root-Dateisystem des initramfs ab, das im RAM liegt.
3. Casper bindet die heruntergeladene Datei per Loop-Mount ein und startet daraus das Live-System. Das ISO bleibt während der gesamten Live-Sitzung oder Installation im RAM.

Die Extraktion verkleinert diesen Download nicht: Der Client lädt das gesamte ISO, und zwar einmal.

`root=/dev/ram0` steht wegen dieses Downloads dort. Enthält die Kommandozeile ein `root=`-Argument, legt der Kernel das Root-Dateisystem des initramfs als ramfs an, das keine Größenbegrenzung hat. Ohne ein solches Argument nimmt er tmpfs, und das endet bei der Hälfte des Arbeitsspeichers der Maschine. Ubuntus eigene Netboot-Anleitung übergibt dasselbe Argument. Sie setzt zusätzlich `ramdisk_size=`, das nur das alte RAM-Disk-Blockgerät betrifft und hier nicht nötig ist.

### Wie viel Arbeitsspeicher der Client braucht

Das ISO liegt während der gesamten Sitzung in voller Größe im RAM, neben der entpackten initrd und allem, was das Live-System oder der Installer selbst braucht. Eine exakte Formel gibt es nicht, weil dieser letzte Teil von der Distribution abhängt und davon, was du in der Sitzung tust. Als Ausgangspunkt sollte der Client die Größe des ISO plus den Arbeitsspeicher haben, den die Distribution für den Live-Betrieb verlangt.

Der Fall aus [Issue #283](https://github.com/garybowers/bootimus/issues/283), ein 3,3 GB großes Linux-Mint-ISO auf einer Maschine mit 8 GB RAM, lässt dem Live-System rund 4 GB und sollte hineinpassen.

Passt das ISO nicht, geht dem Client während des Downloads oder später in der Sitzung der Speicher aus, und er sagt dabei nicht unbedingt, warum. Gib dem Client oder der virtuellen Maschine mehr RAM, boote ein kleineres ISO oder nutze die unten beschriebene [NFS-Boot-Methode](#wenn-das-iso-nicht-ins-ram-passt-die-nfs-boot-methode).

### Symptom: "No space left on device"

Der Client lädt Kernel und initrd wie gewohnt. Danach zeigt `wget` den Fortschritt des ISO-Downloads an und bricht mittendrin ab mit:

```
No space left on device
```

Das Live-System startet nicht. In Issue #283 geschah das bei 94 % eines 3,3-GB-ISO auf einer Maschine mit 8 GB. Die Meldung bedeutet nicht, dass eine Festplatte voll ist, weder auf dem Client noch auf dem Bootimus-Server.

**Ursache**: Die Kernel-Kommandozeile enthält kein `root=`-Argument. Das Root-Dateisystem des initramfs ist deshalb ein tmpfs, das auf die Hälfte des Client-RAM begrenzt ist, und das ISO passt zusammen mit der entpackten initrd nicht in diese Hälfte. Dazu kommt es auf zwei Wegen:

- Das Image wurde mit einer Bootimus-Version von v0.1.27 bis v0.1.82 extrahiert. Deren Casper-Profilen fehlte `root=/dev/ram0`. Bootimus speichert die Zeile des Profils bei der Extraktion in den **Boot-Parametern** des Images und verwendet danach die gespeicherte Zeile; ein Update von Bootimus ändert ein bereits extrahiertes Image also nicht.
- Das Image hat eigene **Boot-Parameter** ohne `root=`-Argument.

**Lösung**: `root=/dev/ram0` in die Kommandozeile des Images aufnehmen. Beide Wege funktionieren:

- Das Image anklicken, um seine Eigenschaften zu öffnen, **Boot Parameters** auf die folgende Zeile setzen und auf **Save Properties** klicken. Das funktioniert mit jeder Version.

  ```
  boot=casper initrd=initrd ds=nocloud ip=dhcp root=/dev/ram0 iso-url={{BASE_URL}}/isos/{{FILENAME}}
  ```

- Bootimus oder nur die Distro-Profile (siehe [Profile aktualisieren](distro-profiles.md#profile-aktualisieren)) auf eine Version aktualisieren, deren Casper-Profile `root=/dev/ram0` enthalten. Danach die Eigenschaften des Images öffnen und neben **Boot Parameters** auf **Re-detect** klicken oder das Image erneut extrahieren. Beides ersetzt die gespeicherte Zeile durch die aktuelle Zeile des Profils und verwirft eigene Boot-Parameter. Per API:

  ```bash
  curl -H "Authorization: Bearer $TOKEN" -X POST "http://localhost:8081/api/images/redetect?filename=ubuntu-24.04.4-desktop-amd64.iso"
  ```

### Wenn das ISO nicht ins RAM passt: die NFS-Boot-Methode

Mit der Boot-Methode **NFS Mount** lädt der Client weiterhin den extrahierten Kernel und die initrd des Images per HTTP. Casper bindet danach aber den extrahierten ISO-Inhalt vom in Bootimus eingebauten NFS-Server ein, statt das ISO herunterzuladen. Dateien werden erst dann vom Server gelesen, wenn das Live-System sie braucht; das ISO wird also nie ins RAM des Clients kopiert. Bootimus bootet das Image mit:

```
initrd=initrd root=/dev/nfs boot=casper netboot=nfs nfsroot=<server>:/<image name>/iso,vers=3,tcp,port=2049,mountport=2049,nolock ip=dhcp
```

**Voraussetzungen**:
- Der eingebaute NFS-Server ist aktiviert. Standardmäßig ist er aus: Bootimus mit `--nfs-enabled` starten oder `nfs_enabled: true` in `bootimus.yaml` setzen.
- Die Clients erreichen den NFS-Port, also `2049/tcp`, sofern du ihn nicht mit `--nfs-port` (`nfs_port` in `bootimus.yaml`) änderst, zusätzlich zu den üblichen TFTP- und HTTP-Ports.
- Das Image ist extrahiert. Die Extraktion entpackt den vollständigen ISO-Inhalt nach `<image name>/iso/` neben dem ISO, und genau dieses Verzeichnis bindet der Client ein. Der Server braucht dafür Plattenplatz.

**Schritte**:
1. Bootimus mit aktiviertem NFS-Server neu starten.
2. Im Tab **Images** das Image extrahieren, falls das noch nicht geschehen ist.
3. Das Image anklicken, um seine Eigenschaften zu öffnen, **Boot Method** auf **NFS Mount** stellen (in der deutschen Oberfläche **Boot-Methode** und **NFS-Mount**) und auf **Save Properties** (**Eigenschaften speichern**) klicken.
4. Den Client booten. iPXE gibt `Using NFS root (streamed, low memory)...` aus, wenn das Image auf diesem Weg startet.

Die Boot-Methode lässt sich auch per API setzen:

```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/images/boot-method \
  -H "Content-Type: application/json" \
  -d '{"filename": "ubuntu-24.04.4-desktop-amd64.iso", "boot_method": "nfs"}'
```

**Einschränkungen**:
- Die NFS-Boot-Methode bootet immer mit `boot=casper` und eignet sich daher nur für Casper-Images. Mit Linux Mint ist sie nicht getestet; probiere sie an einer Maschine aus, bevor du dich darauf verlässt.
- Der Client liest vom Server, solange das Live-System läuft. Der Server muss also während der gesamten Sitzung erreichbar bleiben, nicht nur beim Booten.
- Die obige Kommandozeile ist fest vorgegeben. Die **Boot-Parameter** des Images und eine ihm zugewiesene Auto-Install-Datei werden bei dieser Boot-Methode nicht angewendet.
- Die Freigabe ist schreibgeschützt, aber ohne Authentifizierung: Sobald der NFS-Server aktiviert ist, kann jeder Host, der den Port erreicht, das ISO-Speicherverzeichnis lesen.
- Für Secure-Boot-Clients wird sie nicht unterstützt. Siehe den [Secure-Boot-Leitfaden](secure-boot.md).

### `fetch=` gilt für Debian Live, nicht für Casper

Casper kennt keinen `fetch=`-Parameter. Seine Netzwerkquellen sind `url=` und `iso-url=`, die sich identisch verhalten und wie oben beschrieben das gesamte ISO herunterladen, sowie NFS- oder CIFS-Mounts.

`fetch=` gehört zu Debians live-boot (`boot=live`). Die Profile für Debian, Kali Linux, Parrot OS und Tails nutzen es. Findet die Extraktion das Squashfs des Images, booten diese Images mit:

```
initrd=initrd boot=live priority=critical fetch={{SQUASHFS}}
```

`{{SQUASHFS}}` wird durch die URL der extrahierten `filesystem.squashfs` ersetzt (siehe [Platzhalter](distro-profiles.md#platzhalter)); der Client lädt also das Squashfs statt des gesamten ISO.

Bootimus-Versionen vor v0.1.62 gaben auch den Casper-Profilen eine `fetch=`-Zeile mit. Casper hat sie ignoriert, und sie wurde entfernt. Zeigt ein mit einer solchen Version extrahiertes Image in seinen **Boot-Parametern** noch `fetch=`, ersetze sie wie oben unter "No space left on device" beschrieben.

## Unterstützte Distributionen

### Vollständig getestet

| Distribution | Kernel-Extraktion | Netboot | Hinweise |
|--------------|-------------------|---------|-------|
| **Arch Linux** |  Ja |  N/A | `/arch/boot/x86_64/vmlinuz-linux` |
| **Fedora Workstation** |  Ja |  N/A | `/isolinux/vmlinuz` |
| **Rocky Linux** |  Ja |  N/A | `/isolinux/vmlinuz` |
| **Debian (Installer)** |  Ja |  Ja | `/install/vmlinuz` + Netboot |
| **Debian Live** |  Ja |  Nein | `/live/vmlinuz` |
| **Ubuntu Desktop** |  Ja |  Nein | `/casper/vmlinuz`; gesamtes ISO wird ins RAM geladen |
| **Ubuntu Server** |  Ja |  Ja | `/install/vmlinuz` + Netboot |
| **Pop!_OS** |  Ja |  Nein | `/casper/vmlinuz` |
| **TrueNAS SCALE** |  Ja |  Nein | 25.10.2.1: Installation und Festplattenstart in UEFI-QEMU; vollständiger ISO-Download |
| **Proxmox VE** |  Ja |  Nein | `/boot/linux26` + `/boot/initrd.img` |
| **openSUSE** |  Ja |  N/A | `/boot/x86_64/loader/linux` |
| **NixOS** |  N/A |  N/A | Sanboot |

### Erkennungs-Patterns

Bootimus erkennt Distributionen, indem er nach bestimmten Datei-Patterns scannt:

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

**Ubuntu Desktop (Casper)**:
```
/casper/vmlinuz oder /casper/vmlinuz.efi
/casper/initrd oder /casper/initrd.gz oder /casper/initrd.lz
/casper/filesystem.squashfs
```

**Ubuntu-Server-Installer**:
```
/install/vmlinuz oder /install.amd/vmlinuz
/install/initrd.gz oder /install.amd/initrd.gz
```

**Debian-Installer**:
```
/install/vmlinuz oder /install.amd/vmlinuz
/install/initrd.gz oder /install.amd/initrd.gz
```

**TrueNAS SCALE**:
```
/vmlinuz
/initrd.img
/live/filesystem.squashfs
/TrueNAS-SCALE.update
```

Bootimus erkennt SCALE an der Datei `TrueNAS-SCALE.update` und wählt ein eigenes Profil. Kernel/Initrd wie gewohnt extrahieren; das Profil lädt die vollständige ISO und bindet sie für den Installer unter `/cdrom` ein. Die ISO bleibt unverändert. Der Installer benötigt systemd 254 oder neuer.

Mit SCALE 25.10.2.1 in UEFI-QEMU und 8 GiB RAM geprüft: Installation auf eine neue virtuelle Festplatte und anschließender Start davon. Die vollständige ISO bleibt während der Installation im RAM. Andere Versionen, echte Hardware und Secure Boot sind ungetestet. Das Profil gilt nicht für das FreeBSD-basierte TrueNAS CORE.

Bereits extrahierte Images erneut extrahieren, um die alten Debian-Einstellungen zu ersetzen. Eigene Boot-Parameter danach prüfen.

**Proxmox VE**:
```
/boot/linux26
/boot/initrd.img
```

## Fehlersuche

### Extraktion fehlgeschlagen

**Symptome**: Fehlermeldung "Extraction failed" im Admin-Panel

**Häufige Ursachen**:
1. **Beschädigtes ISO**: ISO neu herunterladen
2. **Nicht unterstütztes ISO**: Prüfen, ob die Distribution unterstützt wird
3. **Plattenplatz**: Sicherstellen, dass genug Platz für die Extraktion da ist
4. **Rechte**: Dateirechte auf dem Daten-Verzeichnis prüfen

**Debugging**:
```bash
# Extraktions-Logs prüfen
docker logs bootimus | grep -i extract

# ISO-Integrität verifizieren
sha256sum ubuntu.iso

# Plattenplatz prüfen
df -h /data/isos/

# Manuelles Mounten testen
sudo mount -o loop ubuntu.iso /mnt
ls /mnt/casper/
sudo umount /mnt
```

### Netboot-Download fehlgeschlagen

**Symptome**: Fehlermeldung "Netboot download failed"

**Häufige Ursachen**:
1. **Netzwerk-Konnektivität**: Debian-/Ubuntu-Mirrors nicht erreichbar
2. **URL geändert**: Mirror-URL wurde aktualisiert
3. **Tarball-Extraktion fehlgeschlagen**: Beschädigter Download

**Lösungen**:
```bash
# Mirror-Konnektivität testen
curl -I https://deb.debian.org/debian/dists/trixie/main/installer-amd64/current/images/netboot/netboot.tar.gz

# Server-Logs prüfen
docker logs bootimus | grep -i netboot

# Netboot-URL manuell verifizieren
wget http://archive.ubuntu.com/ubuntu/dists/noble/main/installer-amd64/current/legacy-images/netboot/netboot.tar.gz
tar -tzf netboot.tar.gz | grep vmlinuz
```

### Boot-Menü zeigt falschen Image-Typ

**Symptome**: Image zeigt Badge "[kernel]", bootet aber nicht mit Kernel-Methode

**Ursache**: Datenbank und Dateisystem sind nicht synchron

**Lösung**:
```bash
# Kernel/initrd neu extrahieren
curl -u admin:password -X POST http://localhost:8081/api/images/extract \
  -H "Content-Type: application/json" \
  -d '{"filename": "ubuntu-24.04.iso"}'

# Oder ISOs neu scannen
curl -u admin:password -X POST http://localhost:8081/api/scan
```

### Live-ISO-Boot bricht mit "No space left on device" ab

**Symptome**: Ein Ubuntu-, Linux-Mint- oder anderes Casper-basiertes Live-ISO lädt Kernel und initrd, danach bricht `wget` mitten im ISO-Download mit "No space left on device" ab

**Ursache**: Die Kernel-Kommandozeile des Images enthält kein `root=`-Argument. Das Root-Dateisystem des initramfs, in das Casper das ISO lädt, ist deshalb ein tmpfs, das auf die Hälfte des Client-RAM begrenzt ist. Betroffen sind Images, die mit Bootimus v0.1.27 bis v0.1.82 extrahiert wurden, und eigene Boot-Parameter ohne `root=`. Die Meldung hat nichts mit dem Plattenplatz des Servers zu tun.

**Lösung**:
1. `root=/dev/ram0` in die **Boot-Parameter** des Images aufnehmen, oder Bootimus aktualisieren und in den Image-Eigenschaften auf **Re-detect** klicken, um die aktuelle Zeile des Profils zu laden
2. Hat der Client gar nicht genug RAM für das ISO, das Image auf die Boot-Methode **NFS Mount** umstellen

Details stehen unter [Speicherbedarf von Casper-Live-ISOs](#speicherbedarf-von-casper-live-isos).

### Netboot erforderlich, aber kein Download-Button

**Symptome**: Image zeigt "Netboot Required", aber kein Download-Button

**Ursache**: Netboot-URL nicht konfiguriert oder Erkennung fehlgeschlagen

**Lösung**:
```bash
# Image-Details prüfen
curl -u admin:password http://localhost:8081/api/images | jq '.data[] | select(.filename=="debian-13.2.0-amd64-netinst.iso")'

# Felder netboot_required und netboot_url verifizieren
# Wenn netboot_url leer ist, ist die ISO-Erkennung wohl fehlgeschlagen

# Neu-Extraktion versuchen
curl -u admin:password -X POST http://localhost:8081/api/images/extract \
  -H "Content-Type: application/json" \
  -d '{"filename": "debian-13.2.0-amd64-netinst.iso"}'
```

## Nächste Schritte

-  Siehe den [Admin-Konsolen-Leitfaden](admin.md) zur Image-Verwaltung
-  Lies den [Deployment-Leitfaden](deployment.md) für Storage-Konfiguration
-  Konfiguriere den [DHCP-Server](dhcp.md) für PXE-Boot
-  Richte die [Client-Verwaltung](clients.md) für Zugriffskontrolle ein
