# Paketspiegel

Bootimus kann lokale Kopien von Linux-Paketquellen vorhalten und steuern, wann deren Updates deine Rechner erreichen. Das funktioniert mit Paketquellen für **pacman** (Arch Linux), **apt** (Debian, Ubuntu) und **rpm** (Fedora, RHEL, openSUSE). Für Arch, Debian, Ubuntu und Fedora sind fertige Einstellungen enthalten, und du kannst jede andere Paketquelle in einem dieser Formate hinzufügen.

Nichts wird von selbst synchronisiert. Ein Spiegel lädt nur etwas herunter, wenn du eine Synchronisierung startest oder ihm einen Zeitplan gibst.

## So funktioniert es

- Eine **Synchronisierung** kopiert die Pakete, die in der Quelle neu sind, und erzeugt einen **Snapshot**: den genauen Stand der Paketquelle in diesem Moment. Hat sich nichts geändert, entsteht kein Snapshot.
- Ein **Kanal** ist die Adresse, die Rechner verwenden. Jeder Kanal nutzt einen Snapshot, und seine Rechner sehen nur die Pakete darin.
- Wenn du einen Snapshot **freigibst** (Promote), wechselt ein Kanal zu ihm. So werden Updates ausgeliefert.

Neue Spiegel haben zwei Kanäle:

| Kanal | Verhalten |
|-------|-----------|
| `testing` | Wechselt nach jeder Synchronisierung zum neuen Snapshot |
| `stable` | Ebenso, außer du willst Updates erst freigeben: Dann wechselt er nur, wenn du einen Snapshot freigibst |

Du kannst dieses Schema anpassen: Kanäle hinzufügen und löschen und für jeden festlegen, ob er neuen Snapshots folgt.

Pakete, die in mehreren Snapshots vorkommen, werden nur einmal gespeichert. Zusätzliche Snapshots belegen also nur den Platz für das, was sich geändert hat.

## Schnellstart

1. Öffne **Package Mirrors** und klicke auf **Add Mirror**.
2. Wähle eine Distribution. Jede Einstellung lässt sich ändern. Unter **New updates** legst du fest, ob sie deine Rechner automatisch erreichen (Standard) oder erst nach deiner Freigabe.
3. Klicke auf **Check Size**, um die Download-Größe zu sehen, und dann auf **Save**.
4. Klicke auf **Sync Now**. Du kannst eine Synchronisierung jederzeit anhalten; die nächste macht dort weiter.
5. Wenn du Updates selbst freigeben willst, klicke neben `stable` auf **Promote**. Bis dahin ist `stable` leer, und Rechner, die den Kanal verwenden, erhalten den Fehler „Nicht gefunden“ (404). Die Seite zeigt dir, welche Kanäle noch leer sind.
6. Klicke bei einem Kanal auf **Machine Setup** und kopiere die Einstellungen auf deine Rechner.

Dasselbe auf der Kommandozeile:

```bash
bootimus mirror presets
bootimus mirror add arch --preset arch
bootimus mirror plan arch
bootimus mirror sync arch
bootimus mirror client-config arch stable
```

Die Befehle verwenden dieselbe Konfiguration wie der Server (`--data-dir`, `--config` oder Umgebungsvariablen) und können laufen, während er läuft.

## Updates zurückhalten

Standardmäßig gibt jede Synchronisierung ihre Updates für alle Kanäle frei. Um sie erst zu testen, wähle beim Hinzufügen eines Spiegels **Only release them to stable after I approve them** (`--manual` auf der Kommandozeile) oder entferne später neben `stable` das Häkchen bei **Releases updates automatically**. Dann bekommt `testing` jedes Update, und `stable` wartet auf dich:

```bash
bootimus mirror sync arch                      # testing bekommt die neuen Pakete, stable nicht
bootimus mirror compare arch stable testing    # was sich ändern würde
bootimus mirror promote arch stable testing    # Getestetes freigeben
bootimus mirror rollback arch stable           # zurück zum vorherigen Snapshot
```

Ein Zurücksetzen ändert, was der Kanal anbietet. Rechner, die die neueren Pakete schon installiert haben, behalten sie, bis sie ein Downgrade ausführen, zum Beispiel mit `pacman -Syuu` oder `dnf distro-sync`; bei apt müssen die älteren Versionen angegeben oder gepinnt werden.

Die Webseite markiert einen Kanal mit **Behind**, wenn es einen neueren Snapshot gibt, und **Compare with Latest** listet die Pakete auf, die sich ändern würden.

## Einzelne Pakete halten

Macht ein Paket Probleme, kannst du es auf einer älteren Version halten, während alles andere weiterläuft. Klicke unter **Held and approved packages** auf **Hold Packages**, suche das Paket und wähle Version, Kanäle und eine Notiz. Das Paket bleibt über spätere Synchronisierungen und Freigaben hinweg gehalten, bis du auf **Stop Holding** klickst.

```bash
bootimus mirror versions arch linux-firmware-atheros
bootimus mirror hold arch linux-firmware-atheros=20261124-1 --note "WLAN bricht ab"
bootimus mirror holds arch
bootimus mirror unhold arch linux-firmware-atheros
```

- Ohne Versionsangabe bleibt das Paket bei der Version, die der Kanal gerade hat.
- Ältere Versionen kommen aus früheren Snapshots oder aus dem Archiv der Distribution. Die Vorlagen für Arch und Fedora enthalten dessen Adresse; bei anderen Spiegeln trägst du sie unter **Archive of older packages** (`--archive`) ein. Signaturen werden wie bei einer Synchronisierung geprüft.
- Rechner, die die neuere Version schon installiert haben, kehren mit `pacman -Syuu` oder `dnf distro-sync` zurück.

### Prüfung der Abhängigkeiten

Bevor sich etwas ändert, prüft Bootimus, ob ein anderes Paket im Kanal die neuere Version braucht, bei Arch auch anhand der Bibliotheken in den Paketen. Falls ja, listet es die Probleme auf und ändert nichts. **Add What They Need** (`--with-needed`) nimmt die zusammengehörigen Pakete dazu, **Go Ahead Anyway** (`--force`) nimmt die Probleme in Kauf. `--dry-run` prüft nur.

Dieselbe Prüfung läuft bei jedem Wechsel des Kanals. Passt ein neuer Snapshot nicht mehr zu einem gehaltenen Paket, bleibt der Kanal, wo er ist, und die Seite nennt den Grund.

### Debian und Ubuntu

apt akzeptiert nur Paketlisten, die von der Distribution signiert sind, daher kann Bootimus sie nicht ändern. Stattdessen wird das Halten zu einer Einstellungsdatei in **Machine Setup**: Kopiere sie nach jeder Änderung erneut auf deine Rechner. Unbeaufsichtigte Installationen enthalten sie. Die Abhängigkeitsprüfung gilt nicht für apt-Spiegel, also halte zusammengehörige Pakete gemeinsam.

## Einzelne Pakete freigeben

Wenn `stable` auf deine Freigabe wartet, musst du nicht alles auf einmal freigeben. Klicke auf **Compare with Latest**, hake die getesteten Pakete an und klicke auf **Approve Selected**. Nur diese kommen nach `stable`; alles andere bleibt, wie es ist.

```bash
bootimus mirror compare arch stable testing
bootimus mirror approve arch firefox --note "Von der QA getestet"
bootimus mirror approve arch curl --with-needed
```

Die Liste zeigt, wer was wann und warum freigegeben hat. Eine Freigabe endet von selbst, sobald der Kanal über einen Snapshot hinausgeht, der sie enthält. Das funktioniert mit pacman- und rpm-Spiegeln; bei apt gibst du einen Snapshot frei.

## Enthaltene Vorlagen

| Vorlage | Inhalt | Ungefähre Größe |
|---------|--------|-----------------|
| `arch` | core, extra, multilib | 115 GB |
| `debian-13`, `debian-12` | main, contrib, non-free, non-free-firmware für amd64 | 122 GB, 97 GB |
| `debian-13-security`, `debian-12-security` | Sicherheitsupdates | 18 GB, 19 GB |
| `ubuntu-26.04`, `ubuntu-24.04` | Release, Updates und Sicherheitsupdates für amd64 | 320 GB, 555 GB |
| `fedora-44`, `fedora-43` | Everything und Updates für x86_64 | 188 GB, 193 GB |

Die Größen gelten für einen Snapshot und wachsen mit der Zeit. **Check Size** zeigt den aktuellen Wert. Um Platz zu sparen, entferne nicht benötigte Komponenten, Suites oder Paketquellen.

Debian veröffentlicht Sicherheitsupdates in einer eigenen Paketquelle. Füge die zugehörige Security-Vorlage daher als zweiten Spiegel hinzu.

## Andere Distributionen und Paketquellen

Wähle im Formular **Another distribution or repository…** oder gib die Einstellungen auf der Kommandozeile an:

```bash
bootimus mirror add docker --format apt \
  --upstream https://download.docker.com/linux/debian \
  --repo trixie --component stable --arch amd64 \
  --verify --key-file docker.asc

bootimus mirror add rocky-9 --format rpm \
  --upstream https://dl.rockylinux.org/pub/rocky \
  --repo '9/BaseOS/{arch}/os' --repo '9/AppStream/{arch}/os' --arch x86_64
```

| Einstellung | pacman | apt | rpm |
|-------------|--------|-----|-----|
| Paketquellen | Namen, z. B. `core` | Suites, z. B. `trixie` | Pfade unter der URL; `{arch}` wird ersetzt |
| Komponenten | - | z. B. `main` | - |
| Paketquelle direkt unter der URL | - | `./` | `/` |
| Layout | Ort einer Paketquelle, standardmäßig `{repo}/os/{arch}` | - | - |

Weitere Quell-URLs sind Ausweichquellen und werden der Reihe nach verwendet, wenn eine frühere ausfällt.

### Vorlagen teilen

**Export Preset** (oder `bootimus mirror export <name>`) schreibt die Einstellungen eines Spiegels in eine JSON-Datei. Lade sie auf einem anderen Server im Formular oder verwende `bootimus mirror add <name> --file preset.json`.

Vorlagen lassen sich auch in einem Distro-Profil in der Liste `package_mirrors` veröffentlichen. Sie erscheinen dann im Formular neben den mitgelieferten, und Vorlagen aus den offiziellen Profilen kommen über **Check for Updates**. Siehe [Distro-Profile](distro-profiles.md#vorlagen-für-paketspiegel).

## Signaturen

Rechner prüfen Signaturen mit ihren eigenen Schlüsseln, genau wie bei den offiziellen Spiegeln. Bootimus signiert nichts neu. Es kann sie zusätzlich beim Synchronisieren prüfen, sodass eine manipulierte Quelle auffällt, bevor etwas bereitgestellt wird:

| Format | Was beim Synchronisieren geprüft wird |
|--------|---------------------------------------|
| pacman | Die Signatur jedes Pakets. Bei Arch stammen die Schlüssel der Paketbetreuer aus `archlinux-keyring` und müssen von mindestens drei Hauptschlüsseln der Distribution beglaubigt sein |
| apt | Die Signatur des Index, der die Prüfsumme jedes Pakets enthält |
| rpm | Die Signatur des Index, sofern die Quelle eine anbietet |

Bei den Vorlagen für Arch, Debian und Ubuntu ist das eingeschaltet. **Fedora signiert seinen Index nicht**; dort stützt sich die Synchronisierung auf HTTPS und Prüfsummen, und die Rechner prüfen die Signatur jedes Pakets. Jeder Download wird immer mit der Prüfsumme im Index verglichen.

Schlägt eine Prüfung fehl, schlägt die Synchronisierung fehl, und jeder Kanal bleibt auf seinem aktuellen Snapshot.

Hat ein Spiegel gehaltene oder einzeln freigegebene Pakete, schreibt Bootimus die Paketliste dieses Kanals selbst. Arch und Fedora signieren ihre Listen nicht, für deren Rechner ändert sich also nichts. Signiert eine Distribution sie doch, fehlt diese Signatur in der geänderten Liste, und Bootimus weist dich darauf hin. Die Pakete behalten ihre ursprünglichen Signaturen.

## Einstellungen

| Einstellung | CLI-Flag | Standard | Bedeutung |
|-------------|----------|----------|-----------|
| Storage location | `--location` | `default` | Wo die Dateien liegen, siehe [Speicherorte](#speicherorte). Später mit **Move** oder `bootimus mirror move` änderbar |
| New updates | `--manual` | Automatisch | Ob `stable` Updates automatisch bekommt oder auf deine Freigabe wartet; nur beim Hinzufügen. Später für jeden Kanal änderbar |
| Automatic sync | `--schedule` | Aus | Cron-Zeitplan, z. B. `0 3 * * 1`; leer heißt nur manuell |
| Snapshots to keep | `--keep` | 4 | Ältere Snapshots werden nach einer Synchronisierung gelöscht, außer ein Kanal verwendet sie; `0` behält alle |
| Disk space to leave free | `--min-free` | 20 GB | Eine Synchronisierung, die diesen Platz brauchen würde, startet nicht |
| Parallel downloads | `--parallel` | 6 | Gleichzeitige Downloads |
| Download limit | `--bandwidth` | Keines | In Megabit pro Sekunde |
| Archive of older packages | `--archive` | Aus der Vorlage | Wo gehaltene Pakete ältere Versionen finden; `{name}`, `{initial}` und `{arch}` werden ersetzt, `none` schaltet es ab |
| Accept an expired index | `--allow-expired` | Aus | Für apt-Suites, die nicht mehr aktualisiert werden |
| Serve this mirror | `--enabled` | An | Wenn aus, wird der Spiegel nicht bereitgestellt und sein Zeitplan nicht ausgeführt |

Ändern kannst du sie mit **Edit** oder `bootimus mirror set <name>`.

## Speicherorte

Spiegel liegen in `mirrors/` im Datenverzeichnis, sofern du keinen anderen Ort wählst. Sie können groß werden, deshalb kann jeder auf einer eigenen Platte oder in einem eigenen Ordner liegen.

Klicke auf der Seite Package Mirrors unter **Storage** auf **Add Storage Location** und wähle den Speicherort dann beim Hinzufügen eines Spiegels aus. Zu jedem Speicherort wird der freie Platz angezeigt. Auf der Kommandozeile:

```bash
bootimus mirror location add big-disk /mnt/big/mirrors
bootimus mirror location list
bootimus mirror add debian --preset debian-13 --location big-disk
```

- Bootimus legt den Ordner an, wenn der übergeordnete existiert. Er darf sich nicht mit dem Daten-, ISO- oder Bootloader-Verzeichnis oder einem anderen Speicherort überschneiden.
- Binde die Platte bei Docker zuerst in den Container ein, zum Beispiel mit `-v /mnt/big:/big`, und verwende den Pfad innerhalb des Containers.
- `--mirrors-dir` legt den Standard-Speicherort selbst auf [eine andere Platte](deployment.md#getrennte-verzeichnisse-für-isos-und-bootloader).
- Backups enthalten die Einstellungen, aber nicht die heruntergeladenen Pakete.

### Einen Spiegel verschieben

Klicke bei einem Spiegel auf **Move** oder führe `bootimus mirror move debian big-disk` aus. Rechner können währenddessen weiter installieren. Beim Kopieren auf eine andere Platte wird die Prüfsumme jedes Pakets geprüft, und die alte Kopie wird erst gelöscht, wenn die neue vollständig ist. Nach einem abgebrochenen Verschieben bleibt der Spiegel, wo er war.

### Wenn eine Platte fehlt

Bootimus legt kleine Markierungsdateien in einem Speicherort ab. Fehlen sie, etwa weil die Platte nicht eingehängt ist, brechen Synchronisierungen mit einem Fehler ab, statt die darunterliegende Platte zu füllen, und Rechner erhalten einen Fehler, bis die Platte wieder da ist.

Ist die Platte jetzt woanders eingehängt, ändere den Speicherort mit **Edit** oder `bootimus mirror location set big-disk /neuer/pfad`. Ist sie verloren, richte den Speicherort mit `--take-over` auf einen leeren Ordner und synchronisiere erneut. Dabei entstehen neue Snapshots, und Kanäle, die ihnen nicht folgen, müssen neu freigegeben werden.

### Ein NAS verwenden

Hänge die NFS- oder SMB-Freigabe wie jede andere Platte auf dem Server ein und füge dann einen Ordner darauf als Speicherort hinzu:

```bash
mount -t nfs4 192.168.1.20:/export /mnt/nas
bootimus mirror location add nas /mnt/nas/mirrors
```

Bei Docker lässt du die Freigabe von Docker einhängen. Starte den Container mit `-v nas:/nas` und verwende `/nas/mirrors` als Ordner:

```bash
docker volume create -d local -o type=nfs4 -o o=addr=192.168.1.20,rw -o device=:/export nas
bootimus mirror location add nas /nas/mirrors
```

- Lege nur Spiegel auf die Freigabe. Das Datenverzeichnis gehört auf eine lokale Platte, denn die SQLite-Datenbank darin funktioniert auf Netzwerkfreigaben nicht zuverlässig.
- Bootimus muss auf die Freigabe schreiben dürfen. Hänge SMB-Freigaben mit der `uid` des Kontos ein, unter dem Bootimus läuft.
- Antwortet das NAS nicht mehr, liefern seine Spiegel nach wenigen Sekunden einen Fehler, und Spiegel an anderen Speicherorten laufen weiter. Ist es wieder da, geht alles ohne Neustart weiter. Eine Synchronisierung oder ein Verschieben, das schon lief, wartet auf das NAS.

## Adressen

Spiegel werden über HTTP auf dem Boot-Port ohne Anmeldung bereitgestellt:

```
http://<server>:8080/mirror/<name>/<channel>/
http://<server>:8080/mirror/<name>/snapshot-<id>/
```

Die zweite Form liefert immer denselben Snapshot. Das ist nützlich für Builds, die reproduzierbar sein müssen.

## Unbeaufsichtigte Installationen

[Auto-Install-Dateien](auto-install.md) können von einem Spiegel installieren. Neue Rechner starten dann mit den Paketen, die du freigegeben hast.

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

Um Rechnergruppen verschiedene Kanäle zu geben, setze in jeder Client-Gruppe eine [Variable](auto-install.md#variablen) wie `channel` und schreibe `{{VAR.channel}}` anstelle von `stable`.

## Einschränkungen

- Bei apt-Spiegeln lassen sich einzelne Pakete nicht freigeben, und die Abhängigkeitsprüfung gilt dort nicht.
- Eine automatische Freigabe nach einigen Tagen wird nicht unterstützt.
- [Replikate](multi-site.md) kopieren keine Spiegel.
- `Contents`-Indizes von apt (für `apt-file`) werden nicht gespiegelt.
