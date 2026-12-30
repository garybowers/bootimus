#  Leitfaden zur Admin-Konsole

Kompletter Leitfaden zur Nutzung der Bootimus-Admin-Oberfläche und der REST-API.

##  Inhaltsverzeichnis

- [Zugriff auf das Admin-Panel](#zugriff-auf-das-admin-panel)
- [Dashboard](#dashboard)
- [Client-Verwaltung](#client-verwaltung)
- [Image-Verwaltung](#image-verwaltung)
- [Boot-Logs](#boot-logs)
- [Housekeeping und Aufbewahrung](#housekeeping-und-aufbewahrung)
- [Audit-Log](#audit-log)
- [Barrierefreiheit](#barrierefreiheit)
- [REST-API](#rest-api)
- [Automatisierungs-Beispiele](#automatisierungs-beispiele)
- [Security Best Practices](#security-best-practices)

## Zugriff auf das Admin-Panel

### Web-Oberfläche

```
http://your-server:8081/
```

**Voraussetzungen**:
- Admin-Oberfläche läuft auf separatem Port (Default 8081)
- Funktioniert mit SQLite oder PostgreSQL
- Token-basierte JWT-Authentifizierung (mit optionalem LDAP/AD-Backend und OIDC-Single-Sign-On)

### Erster Login

Beim ersten Start erzeugt Bootimus ein zufälliges Admin-Passwort:

```
╔════════════════════════════════════════════════════════════════╗
║                    ADMIN PASSWORD GENERATED                    ║
╠════════════════════════════════════════════════════════════════╣
║  Username: admin                                               ║
║  Password: AbCdEfGh1234567890-_XyZ123456                       ║
╠════════════════════════════════════════════════════════════════╣
║  This password will NOT be shown again!                        ║
║  Save it now or reset it using --reset-admin-password flag     ║
╚════════════════════════════════════════════════════════════════╝
```

Navigiere zu `http://your-server:8081` — du siehst eine dedizierte Login-Seite. Gib die Admin-Zugangsdaten ein, um ins Panel zu kommen.

**Login-Daten**:
- **Username**: `admin`
- **Passwort**: Aus den Server-Startup-Logs

Wenn LDAP konfiguriert ist, erscheint auf der Login-Seite ein Dropdown zur Auswahl zwischen lokaler und LDAP-Authentifizierung. Wenn OIDC konfiguriert ist, erscheint ein Button **Sign in with …** für Single Sign-On. Nutzer, die keine Administratoren sind, erhalten schreibgeschützten Zugriff: Sie können das Panel durchsehen, aber nichts ändern. Details im [Authentifizierungs-Leitfaden](authentication.md).

### Schnellstart

1. Bootimus starten:
   ```bash
   docker-compose up -d
   # ODER
   ./bootimus serve
   ```

2. Admin-Passwort aus den Server-Logs kopieren

3. Browser öffnen auf `http://localhost:8081/`

4. Mit Username `admin` und generiertem Passwort einloggen

## Dashboard

Das Dashboard bietet Echtzeit-Statistiken:

-  **Gesamtzahl Clients** - Alle registrierten Clients
-  **Aktive Clients** - Aktivierte Clients, die booten dürfen
-  **Gesamtzahl Images** - Alle ISO-Images
-  **Aktivierte Images** - Images, die im Boot-Menü verfügbar sind
-  **Gesamtzahl Boots** - Anzahl der Boot-Versuche

Alle Statistiken aktualisieren sich in Echtzeit über WebSocket/SSE.

## Client-Verwaltung

### Client hinzufügen

1. Klicke auf den Button **"Add Client"**
2. MAC-Adresse eingeben (Format: `00:11:22:33:44:55`)
3. Optional Name und Beschreibung hinzufügen
4. **"Enabled"** anhaken, um Boot zuzulassen
5. Auf **"Create Client"** klicken

**Per API**:
```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/clients \
  -H "Content-Type: application/json" \
  -d '{
    "mac_address": "00:11:22:33:44:55",
    "name": "Lab Machine 1",
    "description": "Test workstation",
    "enabled": true
  }'
```

### Client bearbeiten

1. Klicke **"Edit"** in einer beliebigen Client-Zeile
2. Name, Beschreibung oder Enabled-Status anpassen
3. ISOs auswählen, auf die dieser Client zugreifen darf (Multi-Select)
4. Auf **"Update Client"** klicken

**Per API**:
```bash
curl -H "Authorization: Bearer $TOKEN" -X PUT "http://localhost:8081/api/clients?mac=00:11:22:33:44:55" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "Updated Name",
    "enabled": false
  }'
```

### Client löschen

Klicke **"Delete"** in einer beliebigen Client-Zeile und bestätige das Löschen.

**Per API**:
```bash
curl -H "Authorization: Bearer $TOKEN" -X DELETE "http://localhost:8081/api/clients?mac=00:11:22:33:44:55"
```

### Images einem Client zuweisen

**Per Web-Oberfläche**:
1. Klicke **"Edit"** am Client
2. Wähle Images aus dem Multi-Select-Dropdown
3. Klicke **"Update Client"**

**Per API**:
```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/assign-images \
  -H "Content-Type: application/json" \
  -d '{
    "mac_address": "00:11:22:33:44:55",
    "image_filenames": ["ubuntu-24.04.iso", "debian-12.iso"]
  }'
```

## Image-Verwaltung

### ISO hochladen

**Per Web-Oberfläche**:
1. Klicke auf den Button **"Upload ISO"**
2. ISO-Datei per Drag & Drop oder Klick auswählen
3. Optional Beschreibung hinzufügen
4. **"Public"** anhaken, um sie für alle Clients verfügbar zu machen
5. Klicke **"Upload"**

**Upload-Limit**: 10 GB pro Datei

**Per API**:
```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/images/upload \
  -F "file=@/path/to/ubuntu-24.04-live-server-amd64.iso" \
  -F "description=Ubuntu 24.04 LTS Server" \
  -F "public=true"
```

### Von URL herunterladen

ISOs direkt auf den Server herunterladen:

**Per Web-Oberfläche**:
1. Klicke auf den Button **"Download from URL"**
2. ISO-Download-URL eingeben
3. Beschreibung hinzufügen
4. Klicke **"Download"**

**Per API**:
```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/images/download \
  -H "Content-Type: application/json" \
  -d '{
    "url": "https://releases.ubuntu.com/24.04/ubuntu-24.04-live-server-amd64.iso",
    "description": "Ubuntu 24.04 LTS Server"
  }'

# Fortschritt überwachen
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/downloads/progress?filename=ubuntu-24.04-live-server-amd64.iso
```

### Kernel/Initrd extrahieren

Boot-Dateien für schnelleres Booten und geringere Bandbreite extrahieren:

**Per Web-Oberfläche**:
1. Image im Tab **Images** finden
2. Auf **"Extract"** klicken
3. Auf Abschluss der Extraktion warten

**Per API**:
```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/images/extract \
  -H "Content-Type: application/json" \
  -d '{"filename": "ubuntu-24.04.iso"}'
```

**Vorteile**:
-  Schnelleres Booten (100 MB statt 6 GB Download)
-  Geringere Bandbreite (kritisch bei mehreren Clients)
-  Bessere Kompatibilität (manche ISOs unterstützen sanboot nicht)

Siehe [Image-Verwaltungs-Leitfaden](images.md) für detaillierte Extraktions-Infos.

### Netboot-Dateien herunterladen

Für Debian-/Ubuntu-Installer-ISOs, die Netboot benötigen:

**Per Web-Oberfläche**:
1. Image mit Badge **"Netboot Required"** finden
2. Auf **"Download Netboot"** klicken
3. Auf Download und Extraktion warten

**Per API**:
```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/images/netboot/download \
  -H "Content-Type: application/json" \
  -d '{"filename": "debian-13.2.0-amd64-netinst.iso"}'
```

**Was sind Netboot-Dateien?**
- Offizielle minimale Boot-Dateien von Debian/Ubuntu
- ~30-50 MB Download (statt komplettem ISO)
- Installer lädt während der Installation Pakete aus dem Internet
- Immer aktuelle Pakete

Siehe [Netboot-Unterstützung](images.md#netboot-support) für Details.

### Nach ISOs scannen

Daten-Verzeichnis nach manuell hinzugefügten ISOs scannen:

**Per Web-Oberfläche**:
1. ISO-Dateien manuell ins Verzeichnis `/data/isos/` kopieren
2. Auf **"Scan for ISOs"** klicken
3. Bootimus erkennt und registriert die neuen ISOs

**Per API**:
```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/scan
```

### Image aktivieren/deaktivieren

**Per Web-Oberfläche**:
- **"Enable"** oder **"Disable"** in einer beliebigen Image-Zeile klicken
- Deaktivierte Images erscheinen nicht in Boot-Menüs

**Per API**:
```bash
curl -H "Authorization: Bearer $TOKEN" -X PUT "http://localhost:8081/api/images?filename=ubuntu.iso" \
  -H "Content-Type: application/json" \
  -d '{"enabled": true}'
```

### Öffentlich/Privat machen

**Per Web-Oberfläche**:
- **"Make Public"** klicken, damit alle Clients zugreifen dürfen
- **"Make Private"** klicken, um den Zugriff auf zugewiesene Clients zu beschränken

**Per API**:
```bash
curl -H "Authorization: Bearer $TOKEN" -X PUT "http://localhost:8081/api/images?filename=ubuntu.iso" \
  -H "Content-Type: application/json" \
  -d '{"public": true}'
```

### Image löschen

**Per Web-Oberfläche**:
- **"Delete"** in einer beliebigen Image-Zeile klicken
- Löschvorgang bestätigen
- Image wird aus der Datenbank entfernt
- ISO-Datei bleibt auf der Platte (bei Bedarf manuell löschen)

**Per API**:
```bash
# Nur aus der Datenbank löschen
curl -H "Authorization: Bearer $TOKEN" -X DELETE "http://localhost:8081/api/images?filename=ubuntu.iso"

# Aus Datenbank und Dateisystem löschen
curl -H "Authorization: Bearer $TOKEN" -X DELETE "http://localhost:8081/api/images?filename=ubuntu.iso&delete_file=true"
```

## Boot-Logs

Aktuelle Boot-Versuche mit Live-Streaming einsehen:

**Angezeigte Infos**:
-  Zeitstempel
-  Client-MAC-Adresse
-  Image-Name
-  IP-Adresse
- / Erfolgs-/Fehler-Status
-  Fehlermeldungen (falls vorhanden)

**Auto-Refresh**: Logs aktualisieren sich in Echtzeit per SSE (Server-Sent Events)

**Wann ein Boot erfasst wird**: Das Boot-Menü meldet Bootimus den Moment, in dem ein Client ein Image, ein Tool, ein SAN-Ziel oder einen Disk-Imaging-Job startet, unabhängig von der Boot-Methode. Installationen von Cluster-Nodes werden erfasst, sobald ihr Boot-Skript ausgeliefert wird. Derselbe Boot, der innerhalb von 30 Sekunden erneut gemeldet wird, zählt einmal. Ein Eintrag bedeutet, dass der Client den Bootvorgang begonnen hat, nicht dass das Betriebssystem gestartet ist.

**Per API**:
```bash
# Letzte 100 Logs holen (Default)
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/logs

# Letzte 10 Logs holen
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/logs?limit=10

# Letzte 500 Logs holen (max. 1000)
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/logs?limit=500
```

## Housekeeping und Aufbewahrung

Boot-Logs und Hardware-Inventar-Meldungen sammeln sich bei jedem PXE-Boot an, und das Audit-Log wächst mit jeder Admin-Änderung. Das Housekeeping läuft einmal täglich (und ein paar Minuten nach dem Start) und löscht Einträge, die älter sind als die unter **Settings** → **Housekeeping** eingestellten Aufbewahrungsfristen. Eine Frist von `0` behält die Einträge für immer.

| Einstellung | Default | Was entfernt wird |
|-------------|---------|-------------------|
| Boot log retention | 90 Tage | Boot-Versuche, die älter als die Frist sind |
| Inventory history retention | 90 Tage | Ältere Inventar-Meldungen; das jeweils neueste Inventar jedes Clients bleibt immer erhalten |
| Remove discovered clients not seen for | 0 (aus) | Automatisch erkannte Clients, deren letzter Boot älter als die Frist ist. Statische Clients und Cluster-Nodes werden nie angefasst |
| Audit log retention | 365 Tage | Audit-Einträge zu Admin-Aktionen, die älter als die Frist sind |
| Check the catalogue daily | an | Keine Löschaufgabe: markiert installierte Images und Tools, für die der Katalog ein neueres Release kennt (siehe [Leitfaden zur Image-Verwaltung](images.md#prüfsummen-und-update-benachrichtigungen)) |

Die Karte zeigt außerdem das Ergebnis des letzten Laufs pro Aufgabe und wie viel Platz jeder Eintrag der obersten Ebene im Daten-Verzeichnis belegt, sodass leicht zu sehen ist, welche ISO-Gruppe oder welcher Cache den Platz braucht.

**Per API**:
```bash
# Aktuelle Einstellungen, letzter Bericht und Belegung des Daten-Verzeichnisses
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/housekeeping

# Boot-Logs 30 Tage und Inventar-Historie ein Jahr behalten, Clients nie löschen
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"boot_log_days":30,"inventory_history_days":365,"discovered_client_days":0,"audit_log_days":365}' \
  http://localhost:8081/api/housekeeping

# Housekeeping jetzt ausführen
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/housekeeping/run

# Installierte Images und Tools jetzt mit dem Katalog vergleichen
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/catalogue/check
```

## Audit-Log

Jede Änderung über die Admin-API wird aufgezeichnet: der Nutzer, HTTP-Methode und Pfad, der Query-String, der Status, mit dem der Server geantwortet hat, und die IP-Adresse des Aufrufers. Lesezugriffe (`GET`-Requests) und der Login-Endpunkt selbst werden nicht aufgezeichnet. Query-Werte, die nach Passwörtern oder Token aussehen, werden als `[redacted]` gespeichert.

Der Tab **Audit Log** ist nur für Administratoren sichtbar. Er lässt sich nach Nutzer, Pfad und Startzeitpunkt filtern und blättert mit **Load more** durch ältere Einträge.

Dieselben Einträge können als `admin.action`-Webhook-Events weitergeleitet werden, indem du dieses Event unter **Settings → Webhook** anhakst. Die Payload enthält Nutzer, Methode, Pfad, Query, Status und eine kurze Zusammenfassung in ihrer `metadata`-Map.

**Per API**:
```bash
# Letzte 100 Einträge
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/audit

# Alles, was alice seit einem Zeitpunkt an Clients geändert hat
curl -H "Authorization: Bearer $TOKEN" \
  "http://localhost:8081/api/audit?username=alice&path=/api/clients&since=2026-10-01T00:00:00Z&limit=500"
```

Die Antwort enthält `entries` (neueste zuerst) und `total`, sodass sich mit `offset` blättern lässt.

## Barrierefreiheit

Die Admin-Oberfläche wird nach den Web Content Accessibility Guidelines (WCAG) 2.2, Stufe AA, entwickelt und getestet. Sie ist nicht zertifiziert, und es gibt noch Lücken: Teile der Oberfläche sind nur auf Englisch verfügbar, und Menschen, die täglich mit einem Screenreader arbeiten, haben sie noch nicht getestet.

**Tastatur**

| Taste | Wirkung |
|-------|---------|
| Tab, Umschalt+Tab | Zwischen Bedienelementen wechseln. Die erste Station jeder Seite ist **Zum Hauptinhalt springen** |
| Eingabe, Leertaste | Schaltfläche betätigen, Zeile öffnen oder nach der fokussierten Spalte sortieren |
| Pfeil links und rechts, Pos1, Ende | Zwischen den Reitern einer Seite wechseln, etwa Clients und Client Groups |
| Escape | Dialog, Menü oder Kontomenü schließen. Hast du bereits etwas eingegeben, fragt Bootimus vor dem Verwerfen nach |
| Strg+Umschalt+Eingabe | Die Remote-Konsole verlassen. Solange das Terminal den Fokus hat, erhält es alle anderen Tasten, auch Tab und Escape |

**Anzeige**

- Es gibt ein helles und ein dunkles Design; beide halten die Kontrastregeln ein. Status wird nicht nur durch Farbe, sondern auch durch Form und Text angezeigt.
- Die Seiten passen sich kleinen Bildschirmen und einem Browser-Zoom bis 400 % an. Bei wenig Platz öffnet die Schaltfläche **Menü** die Navigation.
- Animationen sind abgeschaltet, wenn dein System reduzierte Bewegung verlangt.
- **Automatische Aktualisierung anhalten** im Kontomenü verhindert, dass sich die Seiten von selbst aktualisieren. Dein Browser merkt sich die Auswahl.
- Benachrichtigungen werden von Screenreadern vorgelesen. Fehlermeldungen bleiben stehen, bis du sie schließt.

**Problem melden**

Wenn sich etwas schlecht oder gar nicht bedienen lässt, öffne ein Issue unter [github.com/garybowers/bootimus/issues](https://github.com/garybowers/bootimus/issues). Nenne die Seite, was du tun wolltest sowie deinen Browser und deine Hilfstechnik.

## REST-API

Alle Admin-Funktionen sind zur Automatisierung über die REST-API verfügbar.

### OpenAPI-Dokument

Der Server beschreibt seine eigene API als OpenAPI-3.0-Dokument unter `GET /api/openapi.json` (keine Authentifizierung nötig). Dasselbe Dokument liegt als [docs/openapi.json](../openapi.json) im Repository und lässt sich mit `bootimus openapi` oder `make openapi` neu erzeugen. Jede Operation trägt zwei Erweiterungen: `x-bootimus-public` markiert Endpunkte, die keinen Token brauchen, und `x-bootimus-readonly` markiert Endpunkte, die schreibgeschützte Nutzer aufrufen dürfen. Der Tab **API Reference** im Admin-UI wird aus diesem Dokument gerendert und bleibt so automatisch mit dem Server synchron.

```bash
# Dokument von einem laufenden Server speichern
curl -s http://localhost:8081/api/openapi.json > bootimus-openapi.json

# Oder ohne Server direkt aus dem Binary ausgeben
bootimus openapi > bootimus-openapi.json
```

Importiere es in Postman, Insomnia, Swagger UI oder einen OpenAPI-Client-Generator, um mit deinem eigenen Tooling auf die API zuzugreifen.

### Authentifizierung

Alle Endpunkte außer `/api/login` und `/api/auth-info` brauchen einen Bearer-Token, gesendet als `Authorization: Bearer <token>`. Das ist entweder ein 24 Stunden gültiger JWT von `POST /api/login` (siehe [Authentifizierung](authentication.md#token-holen)) oder ein langlebiger [API-Token](authentication.md#api-token), angelegt unter **Users** → **API Tokens**, was für Skripte die bessere Wahl ist. Melde dich an mit:
- **Username**: `admin`
- **Passwort**: Beim ersten Lauf automatisch generiert

```bash
TOKEN=$(curl -s -X POST http://localhost:8081/api/login \
  -H "Content-Type: application/json" \
  -d '{"username":"admin","password":"your-password"}' | jq -r '.data.token')

curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/stats
```

### API-Endpunkte

#### Stats

```bash
GET /api/stats
```

**Antwort**:
```json
{
  "success": true,
  "data": {
    "total_clients": 10,
    "active_clients": 8,
    "total_images": 5,
    "enabled_images": 4,
    "total_boots": 127
  }
}
```

#### Clients

| Methode | Endpunkt | Beschreibung |
|--------|----------|-------------|
| `GET` | `/api/clients` | Alle Clients auflisten |
| `GET` | `/api/clients?mac=<MAC>` | Client per MAC abrufen |
| `POST` | `/api/clients` | Client anlegen |
| `PUT` | `/api/clients?mac=<MAC>` | Client aktualisieren |
| `DELETE` | `/api/clients?mac=<MAC>` | Client löschen |
| `POST` | `/api/assign-images` | Images einem Client zuweisen |
| `GET` | `/api/clients/menu-preview?mac=<MAC>` | Das iPXE-Skript rendern, das ein Client erhalten würde (ohne Nebenwirkungen; `mac` weglassen für das anonyme Menü) |
| `GET` / `POST` | `/api/clients/menu-preview/request` | Eine Folgeanfrage des emulierten Menüs beantworten, etwa eine Passwortprüfung, ohne Nebenwirkungen. `POST` überträgt Passwörter im Body und braucht einen Administrator und HTTPS |

#### Images

| Methode | Endpunkt | Beschreibung |
|--------|----------|-------------|
| `GET` | `/api/images` | Alle Images auflisten |
| `GET` | `/api/images?filename=<name>` | Image abrufen |
| `PUT` | `/api/images?filename=<name>` | Image aktualisieren |
| `DELETE` | `/api/images?filename=<name>` | Image löschen |
| `POST` | `/api/images/upload` | ISO hochladen |
| `POST` | `/api/images/download` | ISO von URL herunterladen, bei Angabe von `sha256` oder `checksum_url` mit Verifikation |
| `POST` | `/api/images/verify?filename=<name>` | Ein Image im Hintergrund gegen eine Prüfsumme hashen |
| `GET` | `/api/images/verify?filename=<name>` | Fortschritt und Ergebnis der Verifikation |
| `POST` | `/api/catalogue/check` | Images und Tools mit neueren Katalog-Releases markieren |
| `POST` | `/api/images/extract` | Kernel/initrd extrahieren |
| `POST` | `/api/images/netboot/download` | Netboot-Dateien herunterladen |
| `PUT` | `/api/images/winpe?filename=<name>` | WIM-Datei und Image-Index wählen, mit denen ein Windows- oder WinPE-Image bootet. Body: `{wim_path, wim_index}` |
| `POST` | `/api/scan` | Nach neuen ISOs scannen |

#### Disk Images

| Methode | Endpunkt | Beschreibung |
|---------|----------|--------------|
| `GET` | `/api/disk-images` | Bereitschaftsstatus und Liste der erfassten Disk-Images |
| `PUT` | `/api/disk-images?id=<id>` | Beschreibung eines Images ändern |
| `DELETE` | `/api/disk-images?id=<id>` | Image samt Dateien löschen |
| `POST` | `/api/disk-images/capture` | Erfassung einreihen: `{mac_address, name, description, disk, wake}` |
| `POST` | `/api/disk-images/deploy` | Deploy einreihen: `{mac_address` oder `client_group_id, image_id, disk, wake}` |
| `GET` | `/api/disk-images/jobs?mac=<MAC>&limit=<n>` | Letzte Erfassungs- und Deploy-Jobs |
| `DELETE` | `/api/disk-images/jobs?id=<id>` | Wartenden oder laufenden Job abbrechen |

Den Ablauf beschreibt der [Disk-Imaging-Leitfaden](disk-imaging.md).

#### Paketspiegel

| Methode | Endpunkt | Beschreibung |
|--------|----------|-------------|
| `GET` | `/api/mirrors` | Spiegel mit Kanälen, Synchronisierungsstatus und Speicherbedarf auflisten |
| `POST` / `PUT` / `DELETE` | `/api/mirrors?name=<name>` | Spiegel hinzufügen, ändern oder entfernen |
| `GET` | `/api/mirrors/detail?name=<name>` | Ein Spiegel mit Kanälen, Snapshots und Warnungen |
| `GET` | `/api/mirrors/presets` | Vorlagen aus den Distro-Profilen |
| `POST` | `/api/mirrors/plan?name=<name>` | Was eine Synchronisierung herunterladen würde, für einen Spiegel oder nicht gespeicherte Einstellungen |
| `POST` | `/api/mirrors/sync?name=<name>` | Synchronisierung im Hintergrund starten |
| `POST` | `/api/mirrors/sync/cancel?name=<name>` | Laufende Synchronisierung anhalten |
| `GET` | `/api/mirrors/compare?name=<name>&from=<a>&to=<b>` | Pakete, die sich zwischen zwei Snapshots unterscheiden |
| `POST` | `/api/mirrors/promote?name=<name>`, `/rollback?name=<name>` | Kanal umstellen: `{channel, snapshot}`, oder zurück auf den vorherigen Snapshot: `{channel}` |
| `POST` / `DELETE` | `/api/mirrors/channels?name=<name>` | Kanal hinzufügen oder ändern: `{channel, follow}`, oder löschen (`&channel=`) |
| `DELETE` | `/api/mirrors/snapshots?name=<name>&id=<id>` | Snapshot löschen, den kein Kanal verwendet |
| `POST` | `/api/mirrors/prune?name=<name>` | Überzählige Snapshots und unbenutzte Dateien löschen |
| `GET` | `/api/mirrors/client-config?name=<name>&channel=<channel>` | Einstellungen für einen Rechner |
| `GET` | `/api/mirrors/export?name=<name>` | Die Einstellungen als Vorlage |

Den Ablauf beschreibt der [Leitfaden für Paketspiegel](package-mirrors.md).

#### Kubernetes

Node-Images, Cluster und Omni-Rechner: Die Endpunkte stehen im [Kubernetes-Leitfaden](kubernetes.md#api).

#### Downloads

| Methode | Endpunkt | Beschreibung |
|--------|----------|-------------|
| `GET` | `/api/downloads` | Laufende Downloads auflisten |
| `GET` | `/api/downloads/progress?filename=<name>` | Download-Fortschritt abrufen |
| `GET` | `/api/jobs` | Wartende, laufende und letzte Aufgaben auflisten |
| `POST` | `/api/jobs/cancel?id=<id>`, `/api/jobs/retry?id=<id>` | Aufgabe abbrechen oder wiederholen |
| `POST` | `/api/jobs/dismiss?id=<id>`, `/api/jobs/clear` | Beendete Aufgaben aus der Liste entfernen |

#### Logs

| Methode | Endpunkt | Beschreibung |
|--------|----------|-------------|
| `GET` | `/api/logs?limit=<N>` | Boot-Logs holen |
| `GET` | `/api/logs/stream` | SSE-Stream der Echtzeit-Logs |

## Automatisierungs-Beispiele

### Clients in Bulk hinzufügen

```bash
#!/bin/bash
# bulk-add-clients.sh

ADMIN_PASSWORD="${ADMIN_PASSWORD:-your-password}"
TOKEN=$(curl -s -X POST http://localhost:8081/api/login \
  -H "Content-Type: application/json" \
  -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PASSWORD\"}" | jq -r '.data.token')

CLIENTS=(
  "00:11:22:33:44:01:Server1"
  "00:11:22:33:44:02:Server2"
  "00:11:22:33:44:03:Workstation1"
)

for entry in "${CLIENTS[@]}"; do
  IFS=':' read -r mac1 mac2 mac3 mac4 mac5 mac6 name <<< "$entry"
  mac="${mac1}:${mac2}:${mac3}:${mac4}:${mac5}:${mac6}"

  curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/clients \
    -H "Content-Type: application/json" \
    -d "{\"mac_address\":\"$mac\",\"name\":\"$name\",\"enabled\":true}"

  echo "Added $name ($mac)"
done
```

### Alle Images öffentlich machen

```bash
#!/bin/bash
# make-all-public.sh

ADMIN_PASSWORD="${ADMIN_PASSWORD:-your-password}"
TOKEN=$(curl -s -X POST http://localhost:8081/api/login \
  -H "Content-Type: application/json" \
  -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PASSWORD\"}" | jq -r '.data.token')

images=$(curl -s -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/images | jq -r '.data[].filename')

for filename in $images; do
  curl -H "Authorization: Bearer $TOKEN" -X PUT "http://localhost:8081/api/images?filename=$filename" \
    -H "Content-Type: application/json" \
    -d '{"public":true}'
  echo "Made $filename public"
done
```

### Boot-Versuche überwachen

```bash
#!/bin/bash
# monitor-boots.sh

ADMIN_PASSWORD="${ADMIN_PASSWORD:-your-password}"
TOKEN=$(curl -s -X POST http://localhost:8081/api/login \
  -H "Content-Type: application/json" \
  -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PASSWORD\"}" | jq -r '.data.token')

while true; do
  clear
  echo "=== Recent Boot Attempts ==="
  curl -s -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/logs?limit=20 | \
    jq -r '.data[] | "\(.created_at) | \(.mac_address) | \(.image_name) | \(if .success then "" else "✗" end)"'
  sleep 5
done
```

### Statistiken exportieren

```bash
#!/bin/bash
# export-stats.sh

ADMIN_PASSWORD="${ADMIN_PASSWORD:-your-password}"
TOKEN=$(curl -s -X POST http://localhost:8081/api/login \
  -H "Content-Type: application/json" \
  -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PASSWORD\"}" | jq -r '.data.token')

echo "Bootimus Usage Report - $(date)"
echo "================================"

stats=$(curl -s -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/stats | jq '.data')

echo "Total Clients: $(echo $stats | jq -r '.total_clients')"
echo "Active Clients: $(echo $stats | jq -r '.active_clients')"
echo "Total Images: $(echo $stats | jq -r '.total_images')"
echo "Total Boots: $(echo $stats | jq -r '.total_boots')"

echo -e "\nTop Clients by Boot Count:"
curl -s -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/clients | \
  jq -r '.data | sort_by(.boot_count) | reverse | .[:5] | .[] | "\(.boot_count) boots - \(.name // .mac_address)"'
```

## Security Best Practices

### Netzwerk-Isolation

Halte den Admin-Port vom Boot-Netzwerk getrennt:

```bash
# Boot-Traffic (TFTP/HTTP) auf einem Interface erlauben
# Admin-Traffic auf einem anderen Interface oder nur localhost erlauben
```

### Firewall-Regeln

```bash
# Admin-Zugriff nur aus bestimmtem IP-Bereich erlauben
sudo ufw allow from 192.168.1.0/24 to any port 8081

# Oder Admin-Port komplett von außen blockieren
sudo ufw deny 8081
```

### SSH-Tunnel

Zugriff auf die Admin-Oberfläche sicher per SSH-Tunnel:

```bash
# SSH-Tunnel aufbauen
ssh -L 8081:localhost:8081 user@bootimus-server

# Admin-Panel öffnen
open http://localhost:8081/
```

### VPN-Zugriff

- Bootimus-Admin-Port nur ins VPN-Netz legen
- VPN-Verbindung für Admin-Zugriff voraussetzen
- Boot-Ports (69, 8080) in separates Netz-Segment legen

### Passwort-Management

-  Admin-Passwort sicher ablegen (Passwortmanager)
-  Passwort regelmäßig rotieren, indem `.admin_password` gelöscht und neu gestartet wird
- 🛡 Zusätzliche Authentifizierungsschicht erwägen (nginx mit Client-Zertifikaten)

## Fehlersuche

### Admin-Oberfläche lädt nicht

```bash
# Prüfen, ob der Service läuft
docker ps | grep bootimus

# Logs prüfen
docker logs bootimus

# Port-Erreichbarkeit prüfen
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/stats

# Firewall prüfen
sudo ufw status | grep 8081
```

### Große ISOs lassen sich nicht hochladen

```bash
# Verfügbaren Speicherplatz prüfen
df -h /opt/bootimus/data

# Upload-Limit ist standardmäßig 10 GB
# Bei größeren ISOs Download per URL oder manuelles Kopieren + Scan nutzen
```

### Änderungen werden nicht übernommen

- Browser hart neu laden (Ctrl+F5 oder Cmd+Shift+R)
- Browser-Konsole auf Fehler prüfen (F12)
- API-Antworten mit curl verifizieren
- Server-Logs auf Detail-Fehler prüfen

### API gibt Fehler zurück

```bash
# Request-Format prüfen (JSON-Content-Type bei POST/PUT)
curl -v -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/clients \
  -H "Content-Type: application/json" \
  -d '{"mac_address":"00:11:22:33:44:55","name":"Test"}'

# Existenz der Ressource für Update/Delete prüfen
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/images | jq

# Server-Logs prüfen
docker logs bootimus | tail -50
```

## Nächste Schritte

-  Lies den [Image-Verwaltungs-Leitfaden](images.md) zum Umgang mit ISOs
-  Siehe den [Deployment-Leitfaden](deployment.md) für das Produktiv-Setup
-  Konfiguriere den [DHCP-Server](dhcp.md) für PXE-Boot
-  Richte [Client-Verwaltung](clients.md) für Zugriffskontrolle ein
