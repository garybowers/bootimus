# Kubernetes

Bootimus kann Rechner über das Netzwerk in ein Betriebssystem für Kubernetes starten. Dafür gibt es zwei Wege, beide auf der Seite **Kubernetes**:

- **Sidero Omni**: Füge den PXE-Link ein, den Omni dir gibt, und wähle Rechner aus. Sie treten Omni von selbst bei, den Rest erledigt Omni.
- **Eigene Cluster**: Lade die Maschinenkonfigurationen hoch, die du für Talos Linux oder Flatcar Container Linux erstellt hast. Bootimus gibt jedem Rechner die passende.

Bootimus startet die Rechner nur. Es erstellt, aktualisiert und überwacht keine Cluster.

## Node-Images

Ein **Node-Image** besteht aus Kernel und Initramfs, mit denen die Rechner starten. Bootimus hält eine eigene Kopie vor, sodass Rechner auch starten können, wenn die Quelle offline ist.

Mit **Add Node Image** gibt es zwei Wege, eines hinzuzufügen:

| Tab | Wofür | Was du eingibst |
|-----|-------|-----------------|
| **PXE link** | Omni oder jedes Talos-Image aus einer Image Factory | Den Link. Bootimus liest Version, Prozessortyp und Factory daraus und startet den Download |
| **Other image** | Cluster mit eigenen Konfigurationen | Anbieter (Talos oder Flatcar), Version und Schematic-ID oder Release-Kanal. Klicke danach auf **Download** |

Downloads laufen im Hintergrund: Du kannst die Seite verlassen, die Titelleiste zeigt den Fortschritt. Die Spalte **State** zeigt, ob ein Image gerade heruntergeladen wird, bereit oder fehlgeschlagen ist, und warum es fehlgeschlagen ist.

Links funktionieren für 64-Bit-Rechner von Intel und AMD (amd64) und für ARM-Rechner (arm64), auch mit einer selbst betriebenen Factory. Images aus **Other image** sind für amd64.

## Rechner in Sidero Omni starten

> **Noch nicht mit einem echten Omni-Konto getestet.** In virtuellen Maschinen mit BIOS und mit UEFI ist ein echtes Image von Talos v1.15.0 gestartet und hat sich mit einem Ersatz für Omni verbunden. Wenn du Omni nutzt, [sag uns bitte, wie es lief](https://github.com/garybowers/bootimus/issues).

### Bevor du anfängst

- Die Rechner müssen Omni erreichen können, meist über das Internet. Das Image selbst kommt von Bootimus, aber die Anmeldung funktioniert nicht offline.
- Schalte Secure Boot auf den Rechnern aus. Secure-Boot-Images werden noch nicht unterstützt, und Bootimus lehnt ihre Links ab.
- Die Rechner müssen [über das Netzwerk von Bootimus starten](dhcp.md).

### Schritte

1. Wähle in Omni **Download Installation Media**, dann die Talos-Version, Bare Metal und den Prozessortyp deiner Rechner. Kopiere den Link **PXE boot (iPXE script)**. Er sieht so aus: `https://pxe.factory.talos.dev/pxe/<id>/v1.15.0/metal-amd64`.
2. Öffne in Bootimus **Kubernetes**, klicke auf **Add Node Image** und füge den Link ein. Muss die Factory das Image erst bauen, kann das Lesen des Links bis zu 2 Minuten dauern. Das Image ist etwa 115 MB groß.
3. Sobald der Status **Ready** ist, klicke auf **Boot Machines**. Hake Rechner an, die Bootimus kennt, oder gib die MAC-Adressen anderer ein. Ausgeschaltete Rechner kannst du mit Wake-on-LAN aufwecken.
4. Starte die Rechner über das Netzwerk oder starte sie neu. Sie melden sich bei Omni an und erscheinen dort.
5. Füge sie in Omni einem Cluster hinzu. Omni installiert Talos auf ihren Festplatten und startet sie neu.

Steht beim Status nicht **Joins by itself: join token included**, stammt der Link nicht aus Omni. Du kannst das Image trotzdem in einem eigenen Cluster verwenden.

Nur die Rechner, die du auswählst, starten in Omni. Bootimus lehnt einen Rechner ab, der hier zu einem Cluster gehört, deaktiviert ist oder auf dem eine unbeaufsichtigte Installation oder ein Disk-Imaging-Job wartet oder läuft, und zeigt den Grund daneben an. Ein Image, das du für den nächsten Start eines ausgewählten Rechners vorgemerkt hattest, entfällt.

### Was die Status bedeuten

**Omni Machines** listet die Rechner auf, die du ausgewählt hast:

| Status | Bedeutung |
|--------|-----------|
| **Waiting for network boot** | Der Rechner bekommt das Image, wenn er das nächste Mal über das Netzwerk startet |
| **Not started in time** | Er wurde nicht innerhalb von 24 Stunden gestartet und bekommt deshalb wieder das normale Boot-Menü. Klicke auf **Boot into Omni Again** |
| **Booted into Omni** | Bootimus hat das ganze Image gesendet. Suche den Rechner in Omni |
| **Installed** | Der Rechner ist seitdem erneut über das Netzwerk gestartet. Das Boot-Menü startet jetzt zuerst seine eigene Festplatte |

Bootimus spricht nicht mit Omni. Die Status zeigen also nur, was Bootimus selbst gesehen hat.

- **Boot into Omni Again** wiederholt den ersten Schritt beim nächsten Netzwerkstart. Was mit der Festplatte geschieht, entscheidet Omni.
- **Mark Installed** lässt den Rechner von der eigenen Festplatte starten, ohne auf einen weiteren Netzwerkstart zu warten. Bootimus gibt ihm das Image dann nicht mehr.
- **Remove** startet den Rechner nicht mehr in Omni. Beim nächsten Netzwerkstart bekommt er das normale Boot-Menü oder das Image, das du für ihn vormerkst. Bootimus startet auf ihm keine Installation und keinen Imaging-Job aus einem Bereitstellungsprofil. Ein bereits angemeldeter Rechner bleibt in Omni, bis du ihn dort entfernst.

### Mit einem Passwort für das Boot-Menü

Ausgewählte Rechner und Nodes deiner eigenen Cluster starten ihr Image auch, solange das [Boot-Menü gesperrt](../en/boot-passwords.md) ist. Sobald Talos installiert ist, bekommen sie beim Netzwerkstart das gesperrte Menü wie jeder andere Rechner. Damit sie ohne Bedienung von der eigenen Festplatte starten, schalte **Default to local disk on the locked menu** ein und setze einen Timeout, oder mach die Festplatte zum ersten Startgerät.

### Wenn ein Rechner zu früh neu startet

Startet ein Rechner neu, bevor Omni Talos installiert hat, ist auf seiner Festplatte nichts, von dem er starten könnte.

- **UEFI**: Bootimus kann nicht erkennen, dass die Festplatte leer ist. Klicke auf **Boot into Omni Again** und starte den Rechner dann neu.
- **BIOS**: Der Rechner geht von selbst zurück zu Omni, bis zu 24 Stunden nachdem du ihn ausgewählt hast.

### Auf eine neuere Version aktualisieren

Klicke neben dem Image auf **Update** und füge einen neuen Link ein. Rechner starten weiter die alte Kopie, bis die neue vollständig ist; danach werden die alten Dateien gelöscht. Der neue Link muss für denselben Prozessortyp sein und bei einem Image, das Omni beitritt, ebenfalls aus Omni stammen.

Das ändert, was Rechner über das Netzwerk starten. Bereits installierte Rechner aktualisierst du in Omni.

### Den Link geheim halten

**Wer den Link hat, kann deinem Omni-Konto Rechner hinzufügen.** Behandle ihn wie ein Passwort.

- Bootimus zeigt an, dass ein Join-Token vorhanden ist, aber nie das Token, den Link oder die Schematic-ID eines Images, das von selbst beitritt. Sie erscheinen auch nicht in Logs, im Audit-Log oder in Webhooks.
- Unter **Other image** gibst du die Schematic-ID selbst ein. Bis der Download gezeigt hat, dass das Image keine Beitrittsdaten enthält, sehen nur Administratoren diese ID. Enthält es welche, sieht sie danach niemand mehr. Verwende für Images aus Omni deshalb den Link.
- Das Join-Token liegt in der Bootimus-Datenbank, weil Rechner es zum Starten brauchen. Halte die Datenbank und ihre Backups unter Verschluss.
- Zugangsdaten im Link, wie sie manche privaten Factorys verwenden, dienen nur dem Download und werden nie gespeichert. Bei einem späteren neuen Versuch bittet Bootimus dich vielleicht, den Link noch einmal einzufügen.
- Nur die ausgewählten Rechner bekommen das Boot-Skript und das Image. Wie bei jedem PXE-Server könnte sie auch ein Gerät in deinem Netzwerk bekommen, das die MAC-Adresse eines solchen Rechners kopiert, und damit auch das Join-Token. Das ist bis zu 24 Stunden nach der Auswahl des Rechners möglich, auch wenn Talos schon installiert ist. Klicke danach auf **Mark Installed**, dann gibt Bootimus sie sofort nicht mehr heraus.

Wenn ein Link in falsche Hände gerät, ersetze das Join-Token in Omni und aktualisiere das Image mit einem neuen Link.

### Noch nicht unterstützt

- Secure-Boot-Images.
- Die API von Omni. Bootimus kann deine Omni-Images nicht auflisten und den Status eines Rechners in Omni nicht anzeigen.
- Rechner über Aufnahmeregeln auswählen sowie Befehle für die Kommandozeile.

## Eigene Cluster

Hier erstellst du die Maschinenkonfigurationen selbst, zum Beispiel mit `talosctl gen config`, und Bootimus gibt sie an die Rechner weiter.

1. Füge ein Node-Image hinzu und lade es herunter.
2. Klicke unter **Clusters** auf **Add Cluster**. Wähle das Node-Image und bei Bedarf eine Standard-Installationsfestplatte und zusätzliche Kernel-Parameter.
3. Klicke auf **Configure** und füge die Konfigurationen für Control Plane und Worker ein oder lade sie hoch: Talos-Maschinenkonfigurationen (YAML) oder Ignition (JSON) für Flatcar. **Load template** liefert ein Gerüst zum Ausfüllen.
4. Wähle unter **Cluster Nodes** den Cluster und klicke auf **Add Node**. Gib MAC-Adresse und Rolle ein. Installationsfestplatte und Config-Patch sind optional.
5. Starte den Rechner innerhalb von 24 Stunden über das Netzwerk. Er startet das Image und holt seine Konfiguration von Bootimus.

Beim nächsten Netzwerkstart gilt der Rechner als installiert, und das Boot-Menü startet dann zuerst seine eigene Festplatte. **Reinstall** startet ihn erneut mit seiner Konfiguration in das Image.

Diese Platzhalter werden für jeden Rechner ausgefüllt, in den Konfigurationen und im Config-Patch:

| Platzhalter | Wert |
|-------------|------|
| `{{MAC}}` | MAC-Adresse |
| `{{HOSTNAME}}` | Name des Clients, oder `node-` und die letzten sechs Stellen der MAC-Adresse |
| `{{INSTALL_DISK}}` | Installationsfestplatte des Nodes oder der Standard des Clusters |
| `{{CLUSTER_NAME}}` | Name des Clusters |
| `{{SERVER_ADDR}}` | Adresse von Bootimus |

Bei Talos setzt Bootimus außerdem Hostname und Installationsfestplatte in der Konfiguration. Der Config-Patch ist YAML, das über das Ergebnis gelegt wird.

Eine Konfiguration bekommt nur ein Rechner, den du hinzugefügt hast, mit einem zufälligen Schlüssel, der 24 Stunden gilt. Kennt Bootimus das Hardware-Inventar des Rechners, muss auch seine UUID stimmen. Konfigurationen enthalten die Geheimnisse deines Clusters und werden über unverschlüsseltes HTTP gesendet. Halte das Boot-Netzwerk deshalb privat.

Ein Rechner gehört hier zu einem Cluster oder startet in Omni, nie beides. Entferne ihn aus dem einen, bevor du ihn zum anderen hinzufügst.

## Webhooks

Beide Wege senden dieselben Webhook-Events, die du unter **Settings → Webhook** einschaltest: `node.approved`, wenn du einen Rechner auswählst, `node.install_started`, wenn er das Image oder seine Konfiguration geladen hat, und `node.install_completed` bei seinem nächsten Netzwerkstart.

## Mehrere Standorte

Node-Images, Cluster und Nodes werden nicht auf [Replicas](multi-site.md) kopiert. Starte diese Rechner vom Primary.

## API

| Methode | Endpunkt | Beschreibung |
|---------|----------|--------------|
| `GET` | `/api/node-images` | Node-Images auflisten. Bei Images, die von selbst beitreten, fehlt die Schematic-ID |
| `POST` | `/api/node-images/import` | Image über einen Link hinzufügen: `{url, name}`, oder aktualisieren: `{url, id}`. Startet den Download |
| `POST` | `/api/node-images` | Image über die Version hinzufügen: `{name, provider, version, image_ref}` |
| `POST` | `/api/node-images/download?id=<id>` | Image im Hintergrund herunterladen |
| `DELETE` | `/api/node-images/delete?id=<id>` | Image und seine Dateien löschen. Wird abgelehnt, solange ein Cluster es verwendet oder ein Rechner darauf wartet |
| `GET` | `/api/node-images/nodes?id=<id>` | Rechner, die in ein Image starten, das von selbst beitritt; ohne `id` alle |
| `POST` | `/api/node-images/nodes/assign` | Rechner auswählen: `{node_image_id, macs, reboot}`. Antwortet mit einem Ergebnis pro Rechner |
| `GET` / `POST` | `/api/clusters` | Cluster auflisten oder hinzufügen |
| `PUT` / `DELETE` | `/api/clusters/update?id=<id>`, `/api/clusters/delete?id=<id>` | Cluster ändern oder löschen |
| `GET` / `POST` | `/api/clusters/config?id=<id>` | Welche Konfigurationen ein Cluster hat, oder sie speichern: `{control_plane_config, worker_config}` |
| `GET` | `/api/clusters/nodes?id=<id>` | Nodes eines Clusters |
| `POST` | `/api/clusters/nodes/assign` | Node hinzufügen: `{mac, cluster_id, role, install_disk, config_patch, reboot}` |
| `POST` | `/api/clusters/nodes/reinstall`, `/mark-installed`, `/unassign` | Rechner erneut in sein Image starten, als installiert markieren oder entfernen: `{mac}`. Auch für Omni-Rechner |
