#  Guide de la console d'administration

Guide complet pour utiliser l'interface d'administration Bootimus et son API REST.

##  Table des matières

- [Accès au panneau d'administration](#accès-au-panneau-dadministration)
- [Tableau de bord](#tableau-de-bord)
- [Gestion des clients](#gestion-des-clients)
- [Gestion des images](#gestion-des-images)
- [Logs de boot](#logs-de-boot)
- [Nettoyage et rétention](#nettoyage-et-rétention)
- [Journal d'audit](#journal-daudit)
- [Accessibilité](#accessibilité)
- [API REST](#api-rest)
- [Exemples d'automatisation](#exemples-dautomatisation)
- [Bonnes pratiques de sécurité](#bonnes-pratiques-de-sécurité)

## Accès au panneau d'administration

### Interface web

```
http://your-server:8081/
```

**Prérequis** :
- L'interface d'administration tourne sur un port séparé (8081 par défaut)
- Fonctionne avec SQLite ou PostgreSQL
- Authentification par token JWT (avec backend LDAP/AD et authentification unique OIDC optionnels)

### Première connexion

Au premier démarrage, Bootimus génère un mot de passe administrateur aléatoire :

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

Va sur `http://your-server:8081`, tu tomberas sur une page de connexion dédiée. Entre les identifiants admin pour accéder au panneau.

**Identifiants de connexion** :
- **Username** : `admin`
- **Password** : à récupérer dans les logs de démarrage du serveur

Si LDAP est configuré, un menu déroulant apparaît sur la page de connexion pour choisir entre l'authentification locale et LDAP. Si OIDC est configuré, un bouton **Sign in with …** apparaît pour l'authentification unique. Les utilisateurs qui ne sont pas administrateurs ont un accès en lecture seule : ils peuvent parcourir le panneau mais ne peuvent rien modifier. Voir le [Guide d'authentification](authentication.md) pour les détails.

### Démarrage rapide

1. Démarre Bootimus :
   ```bash
   docker-compose up -d
   # OR
   ./bootimus serve
   ```

2. Copie le mot de passe admin depuis les logs serveur

3. Ouvre ton navigateur sur `http://localhost:8081/`

4. Connecte-toi avec le nom d'utilisateur `admin` et le mot de passe généré

## Tableau de bord

Le tableau de bord fournit des statistiques en temps réel :

-  **Clients totaux** — Tous les clients enregistrés
-  **Clients actifs** — Clients activés autorisés à booter
-  **Images totales** — Toutes les images ISO
-  **Images activées** — Images disponibles dans le menu de boot
-  **Boots totaux** — Nombre de tentatives de boot

Toutes les statistiques se mettent à jour en temps réel via WebSocket/SSE.

## Gestion des clients

### Ajouter un client

1. Clique sur le bouton **« Add Client »**
2. Entre l'adresse MAC (format : `00:11:22:33:44:55`)
3. Optionnellement, ajoute un nom et une description
4. Coche **« Enabled »** pour autoriser le boot
5. Clique sur **« Create Client »**

**Via l'API** :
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

### Modifier un client

1. Clique sur **« Edit »** sur n'importe quelle ligne client
2. Modifie le nom, la description ou le statut activé
3. Sélectionne les ISOs auxquels ce client peut accéder (multi-sélection)
4. Clique sur **« Update Client »**

**Via l'API** :
```bash
curl -H "Authorization: Bearer $TOKEN" -X PUT "http://localhost:8081/api/clients?mac=00:11:22:33:44:55" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "Updated Name",
    "enabled": false
  }'
```

### Supprimer un client

Clique sur **« Delete »** sur n'importe quelle ligne client et confirme la suppression.

**Via l'API** :
```bash
curl -H "Authorization: Bearer $TOKEN" -X DELETE "http://localhost:8081/api/clients?mac=00:11:22:33:44:55"
```

### Assigner des images à un client

**Via l'interface web** :
1. Clique sur **« Edit »** sur le client
2. Sélectionne les images dans la liste déroulante multi-sélection
3. Clique sur **« Update Client »**

**Via l'API** :
```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/assign-images \
  -H "Content-Type: application/json" \
  -d '{
    "mac_address": "00:11:22:33:44:55",
    "image_filenames": ["ubuntu-24.04.iso", "debian-12.iso"]
  }'
```

## Gestion des images

### Uploader un ISO

**Via l'interface web** :
1. Clique sur le bouton **« Upload ISO »**
2. Drag-and-drop le fichier ISO ou clique pour parcourir
3. Optionnellement, ajoute une description
4. Coche **« Public »** pour le rendre accessible à tous les clients
5. Clique sur **« Upload »**

**Limite d'upload** : 10 Go par fichier

**Via l'API** :
```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/images/upload \
  -F "file=@/path/to/ubuntu-24.04-live-server-amd64.iso" \
  -F "description=Ubuntu 24.04 LTS Server" \
  -F "public=true"
```

### Télécharger depuis une URL

Télécharge les ISOs directement sur le serveur :

**Via l'interface web** :
1. Clique sur le bouton **« Download from URL »**
2. Entre l'URL de téléchargement de l'ISO
3. Ajoute une description
4. Clique sur **« Download »**

**Via l'API** :
```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/images/download \
  -H "Content-Type: application/json" \
  -d '{
    "url": "https://releases.ubuntu.com/24.04/ubuntu-24.04-live-server-amd64.iso",
    "description": "Ubuntu 24.04 LTS Server"
  }'

# Monitor progress
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/downloads/progress?filename=ubuntu-24.04-live-server-amd64.iso
```

### Extraire kernel/initrd

Extrait les fichiers de boot pour accélérer le boot et réduire la bande passante :

**Via l'interface web** :
1. Trouve l'image dans l'onglet **Images**
2. Clique sur le bouton **« Extract »**
3. Attends que l'extraction se termine

**Via l'API** :
```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/images/extract \
  -H "Content-Type: application/json" \
  -d '{"filename": "ubuntu-24.04.iso"}'
```

**Avantages** :
-  Boot plus rapide (télécharge 100 Mo au lieu de 6 Go)
-  Bande passante réduite (critique pour plusieurs clients)
-  Meilleure compatibilité (certains ISOs ne gèrent pas sanboot)

Voir le [Guide de gestion des images](images.md) pour les détails sur l'extraction.

### Télécharger les fichiers netboot

Pour les ISOs d'installation Debian/Ubuntu qui nécessitent le netboot :

**Via l'interface web** :
1. Trouve l'image avec le badge **« Netboot Required »**
2. Clique sur le bouton **« Download Netboot »**
3. Attends le téléchargement et l'extraction

**Via l'API** :
```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/images/netboot/download \
  -H "Content-Type: application/json" \
  -d '{"filename": "debian-13.2.0-amd64-netinst.iso"}'
```

**Qu'est-ce que les fichiers netboot ?**
- Fichiers de boot minimaux officiels Debian/Ubuntu
- Téléchargement ~30-50 Mo (au lieu de l'ISO complet)
- L'installeur télécharge les paquets depuis internet pendant l'installation
- Toujours les paquets à jour

Voir [Support netboot](images.md#netboot-support) pour plus de détails.

### Scanner les ISOs

Scanne le répertoire data à la recherche d'ISOs ajoutés manuellement :

**Via l'interface web** :
1. Copie manuellement les fichiers ISO dans le répertoire `/data/isos/`
2. Clique sur le bouton **« Scan for ISOs »**
3. Bootimus détecte et enregistre les nouveaux ISOs

**Via l'API** :
```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/scan
```

### Activer/Désactiver une image

**Via l'interface web** :
- Clique sur **« Enable »** ou **« Disable »** sur n'importe quelle image
- Les images désactivées n'apparaîtront pas dans les menus de boot

**Via l'API** :
```bash
curl -H "Authorization: Bearer $TOKEN" -X PUT "http://localhost:8081/api/images?filename=ubuntu.iso" \
  -H "Content-Type: application/json" \
  -d '{"enabled": true}'
```

### Rendre publique/privée

**Via l'interface web** :
- Clique sur **« Make Public »** pour autoriser tous les clients à y accéder
- Clique sur **« Make Private »** pour restreindre aux clients assignés uniquement

**Via l'API** :
```bash
curl -H "Authorization: Bearer $TOKEN" -X PUT "http://localhost:8081/api/images?filename=ubuntu.iso" \
  -H "Content-Type: application/json" \
  -d '{"public": true}'
```

### Supprimer une image

**Via l'interface web** :
- Clique sur **« Delete »** sur n'importe quelle ligne image
- Confirme la suppression
- L'image est retirée de la base
- Le fichier ISO reste sur le disque (supprime-le manuellement si nécessaire)

**Via l'API** :
```bash
# Delete from database only
curl -H "Authorization: Bearer $TOKEN" -X DELETE "http://localhost:8081/api/images?filename=ubuntu.iso"

# Delete from database and filesystem
curl -H "Authorization: Bearer $TOKEN" -X DELETE "http://localhost:8081/api/images?filename=ubuntu.iso&delete_file=true"
```

## Logs de boot

Visualise les tentatives de boot récentes avec streaming live :

**Informations affichées** :
-  Timestamp
-  Adresse MAC du client
-  Nom de l'image
-  Adresse IP
- / Statut succès/échec
-  Messages d'erreur (le cas échéant)

**Auto-refresh** : les logs se mettent à jour en temps réel via SSE (Server-Sent Events)

**Quand un boot est enregistré** : le menu de boot prévient Bootimus au moment où un client lance une image, un outil, une cible SAN ou une tâche d'imagerie disque, quelle que soit la méthode de boot. Les installations de nœuds de cluster sont enregistrées quand leur script de boot est servi. Le même boot signalé à nouveau dans les 30 secondes ne compte qu'une fois. Une entrée signifie que le client a commencé à démarrer, pas que le système d'exploitation a démarré.

**Via l'API** :
```bash
# Get last 100 logs (default)
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/logs

# Get last 10 logs
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/logs?limit=10

# Get last 500 logs (max 1000)
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/logs?limit=500
```

## Nettoyage et rétention

Les logs de boot et les remontées d'inventaire matériel s'accumulent à chaque boot PXE, et le journal d'audit grossit à chaque modification admin. Le nettoyage s'exécute une fois par jour (et quelques minutes après le démarrage) et supprime les enregistrements plus anciens que les durées de rétention définies dans **Settings** → **Housekeeping**. Une durée de `0` conserve ces enregistrements pour toujours.

| Paramètre | Défaut | Ce qui est supprimé |
|-----------|--------|---------------------|
| Rétention des logs de boot | 90 jours | Les tentatives de boot plus anciennes que la durée |
| Rétention de l'historique d'inventaire | 90 jours | Les anciennes remontées d'inventaire ; l'inventaire le plus récent de chaque client est toujours conservé |
| Supprimer les clients découverts non vus depuis | 0 (désactivé) | Les clients auto-découverts dont le dernier boot est plus ancien que la durée. Les clients statiques et les nœuds de cluster ne sont jamais touchés |
| Rétention du journal d'audit | 365 jours | Les entrées d'audit des actions admin plus anciennes que la durée |
| Vérifier le catalogue chaque jour | activé | Pas une tâche de suppression : signale les images et outils installés dont une version plus récente existe dans le catalogue (voir le [guide de gestion des images](images.md#sommes-de-contrôle-et-notifications-de-mise-à-jour)) |

La carte affiche aussi le résultat de la dernière exécution par tâche et l'espace occupé par chaque entrée de premier niveau du répertoire data, ce qui permet de repérer facilement quel groupe d'ISOs ou quel cache prend la place.

**Via l'API** :
```bash
# Current settings, last report and data directory usage
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/housekeeping

# Keep boot logs for 30 days, inventory history for a year, never prune clients
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"boot_log_days":30,"inventory_history_days":365,"discovered_client_days":0,"audit_log_days":365}' \
  http://localhost:8081/api/housekeeping

# Run housekeeping now
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/housekeeping/run

# Compare installed images and tools with the catalogue now
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/catalogue/check
```

## Journal d'audit

Chaque modification effectuée via l'API admin est enregistrée : l'utilisateur, la méthode et le chemin HTTP, la query string, le statut renvoyé par le serveur et l'adresse IP de l'appelant. Les lectures (requêtes `GET`) et l'endpoint de login lui-même ne sont pas enregistrés. Les valeurs de query qui ressemblent à des mots de passe ou des tokens sont stockées sous la forme `[redacted]`.

L'onglet **Audit Log** n'est visible que par les administrateurs. Il peut être filtré par utilisateur, par chemin et par date de début, et parcourt les entrées plus anciennes avec **Load more**.

Les mêmes entrées peuvent être transmises comme événements webhook `admin.action` en cochant cet événement dans **Settings → Webhook**. La charge utile contient l'utilisateur, la méthode, le chemin, la query, le statut et un court résumé dans sa map `metadata`.

**Via l'API** :
```bash
# Latest 100 entries
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/audit

# Everything alice did to clients since a point in time
curl -H "Authorization: Bearer $TOKEN" \
  "http://localhost:8081/api/audit?username=alice&path=/api/clients&since=2026-10-01T00:00:00Z&limit=500"
```

La réponse contient `entries` (les plus récentes en premier) et `total`, ce qui permet d'utiliser `offset` pour paginer.

## Accessibilité

L'interface d'administration est développée et testée selon les règles pour l'accessibilité des contenus Web (WCAG) 2.2, niveau AA. Elle n'est pas certifiée et des lacunes subsistent : certaines parties de l'interface n'existent qu'en anglais, et elle n'a pas encore été testée par des personnes qui utilisent un lecteur d'écran au quotidien.

**Clavier**

| Touche | Effet |
|--------|-------|
| Tab, Maj+Tab | Passer d'un contrôle à l'autre. Le premier arrêt de chaque page est **Aller au contenu principal** |
| Entrée, Espace | Activer le bouton, ouvrir la ligne ou trier selon la colonne qui a le focus |
| Flèches gauche et droite, Origine, Fin | Passer d'un onglet à l'autre dans une page, par exemple Clients et Client Groups |
| Échap | Fermer la boîte de dialogue, le menu ou le menu du compte. Si tu as saisi quelque chose, Bootimus demande confirmation avant de l'abandonner |
| Ctrl+Maj+Entrée | Quitter la console distante. Tant que le terminal a le focus, il reçoit toutes les autres touches, y compris Tab et Échap |

**Affichage**

- Il existe un thème clair et un thème sombre, tous deux conformes aux règles de contraste. L'état est indiqué par la forme et le texte, pas seulement par la couleur.
- Les pages s'adaptent aux petits écrans et au zoom du navigateur jusqu'à 400 %. Quand la place manque, le bouton **Menu** ouvre la navigation.
- Les animations sont désactivées lorsque ton système demande de réduire les mouvements.
- **Suspendre les mises à jour automatiques**, dans le menu du compte, empêche les pages de s'actualiser toutes seules. Ton navigateur retient ce choix.
- Les lecteurs d'écran lisent les notifications. Les erreurs restent affichées jusqu'à ce que tu les fermes.

**Signaler un problème**

Si quelque chose est difficile ou impossible à utiliser, ouvre un ticket sur [github.com/garybowers/bootimus/issues](https://github.com/garybowers/bootimus/issues). Précise la page concernée, ce que tu voulais faire, ainsi que ton navigateur et ta technologie d'assistance.

## API REST

Toutes les fonctions admin sont disponibles via une API REST pour l'automatisation.

### Document OpenAPI

Le serveur décrit sa propre API sous la forme d'un document OpenAPI 3.0 sur `GET /api/openapi.json` (aucune authentification requise). Le même document est versionné dans [docs/openapi.json](../openapi.json) et peut être régénéré avec `bootimus openapi` ou `make openapi`. Chaque opération porte deux extensions : `x-bootimus-public` marque les endpoints qui n'ont pas besoin de token, et `x-bootimus-readonly` marque les endpoints que les utilisateurs en lecture seule peuvent appeler. L'onglet **API Reference** de l'interface admin est généré à partir de ce document, et reste donc automatiquement aligné sur le serveur.

```bash
# Save the document from a running server
curl -s http://localhost:8081/api/openapi.json > bootimus-openapi.json

# Or print it from the binary without a server
bootimus openapi > bootimus-openapi.json
```

Importe-le dans Postman, Insomnia, Swagger UI ou un générateur de client OpenAPI pour travailler avec l'API depuis tes propres outils.

### Authentification

Tous les endpoints sauf `/api/login` et `/api/auth-info` nécessitent un bearer token, envoyé en `Authorization: Bearer <token>`. Il s'agit soit d'un JWT valable 24 heures obtenu via `POST /api/login` (voir [Authentification](authentication.md#obtenir-un-token)), soit d'un [token d'API](authentication.md#tokens-dapi) de longue durée créé dans **Users** → **API Tokens**, qui est le meilleur choix pour les scripts. Connecte-toi avec :
- **Username** : `admin`
- **Password** : auto-généré au premier démarrage

```bash
TOKEN=$(curl -s -X POST http://localhost:8081/api/login \
  -H "Content-Type: application/json" \
  -d '{"username":"admin","password":"your-password"}' | jq -r '.data.token')

curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/stats
```

### Endpoints de l'API

#### Stats

```bash
GET /api/stats
```

**Réponse** :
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

| Méthode | Endpoint | Description |
|--------|----------|-------------|
| `GET` | `/api/clients` | Liste tous les clients |
| `GET` | `/api/clients?mac=<MAC>` | Récupère un client par MAC |
| `POST` | `/api/clients` | Crée un client |
| `PUT` | `/api/clients?mac=<MAC>` | Met à jour un client |
| `DELETE` | `/api/clients?mac=<MAC>` | Supprime un client |
| `POST` | `/api/assign-images` | Assigne des images à un client |
| `GET` | `/api/clients/menu-preview?mac=<MAC>` | Génère le script iPXE qu'un client recevrait (sans effet de bord ; omets `mac` pour le menu anonyme) |
| `GET` / `POST` | `/api/clients/menu-preview/request` | Répond à une requête suivante du menu émulé, comme la vérification d'un mot de passe, sans effet de bord. `POST` transmet les mots de passe dans son corps et demande un administrateur et HTTPS |

#### Images

| Méthode | Endpoint | Description |
|--------|----------|-------------|
| `GET` | `/api/images` | Liste toutes les images |
| `GET` | `/api/images?filename=<name>` | Récupère une image |
| `PUT` | `/api/images?filename=<name>` | Met à jour une image |
| `DELETE` | `/api/images?filename=<name>` | Supprime une image |
| `POST` | `/api/images/upload` | Upload un ISO |
| `POST` | `/api/images/download` | Télécharge un ISO depuis une URL, en le vérifiant avec `sha256` ou `checksum_url` si fournis |
| `POST` | `/api/images/verify?filename=<name>` | Calcule le hash d'une image et le compare à une somme de contrôle, en arrière-plan |
| `GET` | `/api/images/verify?filename=<name>` | Progression et résultat de la vérification |
| `POST` | `/api/catalogue/check` | Signale les images et outils dont le catalogue a une version plus récente |
| `POST` | `/api/images/extract` | Extrait kernel/initrd |
| `POST` | `/api/images/netboot/download` | Télécharge les fichiers netboot |
| `PUT` | `/api/images/winpe?filename=<name>` | Choisit le fichier WIM et l'index d'image qu'une image Windows ou WinPE démarre. Corps : `{wim_path, wim_index}` |
| `POST` | `/api/scan` | Scanne les nouveaux ISOs |

#### Images disque

| Méthode | Endpoint | Description |
|---------|----------|-------------|
| `GET` | `/api/disk-images` | État de préparation et liste des images disque capturées |
| `PUT` | `/api/disk-images?id=<id>` | Met à jour la description d'une image |
| `DELETE` | `/api/disk-images?id=<id>` | Supprime une image et ses fichiers |
| `POST` | `/api/disk-images/capture` | Met une capture en file : `{mac_address, name, description, disk, wake}` |
| `POST` | `/api/disk-images/deploy` | Met un déploiement en file : `{mac_address` ou `client_group_id, image_id, disk, wake}` |
| `GET` | `/api/disk-images/jobs?mac=<MAC>&limit=<n>` | Jobs récents de capture et de déploiement |
| `DELETE` | `/api/disk-images/jobs?id=<id>` | Annule un job en attente ou en cours |

Voir le [guide d'imagerie disque](disk-imaging.md) pour le déroulement.

#### Miroirs de paquets

| Méthode | Endpoint | Description |
|--------|----------|-------------|
| `GET` | `/api/mirrors` | Lister les miroirs avec leurs canaux, l'état de synchronisation et l'espace occupé |
| `POST` / `PUT` / `DELETE` | `/api/mirrors?name=<name>` | Ajouter, modifier ou supprimer un miroir |
| `GET` | `/api/mirrors/detail?name=<name>` | Un miroir avec ses canaux, instantanés et avertissements |
| `GET` | `/api/mirrors/presets` | Préréglages issus des profils de distribution |
| `POST` | `/api/mirrors/plan?name=<name>` | Ce qu'une synchronisation téléchargerait, pour un miroir ou des réglages non enregistrés |
| `POST` | `/api/mirrors/sync?name=<name>` | Lancer une synchronisation en arrière-plan |
| `POST` | `/api/mirrors/sync/cancel?name=<name>` | Arrêter une synchronisation en cours |
| `GET` | `/api/mirrors/compare?name=<name>&from=<a>&to=<b>` | Paquets qui diffèrent entre deux instantanés |
| `POST` | `/api/mirrors/promote?name=<name>`, `/rollback?name=<name>` | Déplacer un canal : `{channel, snapshot}`, ou revenir à l'instantané précédent : `{channel}` |
| `POST` / `DELETE` | `/api/mirrors/channels?name=<name>` | Ajouter ou modifier un canal : `{channel, follow}`, ou en supprimer un (`&channel=`) |
| `DELETE` | `/api/mirrors/snapshots?name=<name>&id=<id>` | Supprimer un instantané qu'aucun canal n'utilise |
| `POST` | `/api/mirrors/prune?name=<name>` | Supprimer les instantanés en trop et les fichiers inutilisés |
| `GET` | `/api/mirrors/client-config?name=<name>&channel=<channel>` | Réglages pour une machine |
| `GET` | `/api/mirrors/export?name=<name>` | Les réglages sous forme de préréglage |

Voir le [guide des miroirs de paquets](package-mirrors.md) pour le déroulement.

#### Kubernetes

Images de nœud, clusters et machines Omni : les endpoints sont listés dans le [guide Kubernetes](kubernetes.md#api).

#### Téléchargements

| Méthode | Endpoint | Description |
|--------|----------|-------------|
| `GET` | `/api/downloads` | Liste les téléchargements actifs |
| `GET` | `/api/downloads/progress?filename=<name>` | Progression du téléchargement |
| `GET` | `/api/jobs` | Liste les tâches en attente, en cours et récentes |
| `POST` | `/api/jobs/cancel?id=<id>`, `/api/jobs/retry?id=<id>` | Annule ou relance une tâche |
| `POST` | `/api/jobs/dismiss?id=<id>`, `/api/jobs/clear` | Retire de la liste les tâches terminées |

#### Logs

| Méthode | Endpoint | Description |
|--------|----------|-------------|
| `GET` | `/api/logs?limit=<N>` | Récupère les logs de boot |
| `GET` | `/api/logs/stream` | Flux SSE des logs en temps réel |

## Exemples d'automatisation

### Ajout en masse de clients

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

### Rendre toutes les images publiques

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

### Surveiller les tentatives de boot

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

### Exporter les statistiques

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

## Bonnes pratiques de sécurité

### Isolation réseau

Garde le port admin séparé du réseau de boot :

```bash
# Allow boot traffic (TFTP/HTTP) on one interface
# Allow admin traffic on different interface or localhost only
```

### Règles de pare-feu

```bash
# Allow admin access only from specific IP range
sudo ufw allow from 192.168.1.0/24 to any port 8081

# Or block admin port from external access entirely
sudo ufw deny 8081
```

### Tunnel SSH

Accède à l'interface admin de manière sécurisée via tunnel SSH :

```bash
# Create SSH tunnel
ssh -L 8081:localhost:8081 user@bootimus-server

# Access admin panel
open http://localhost:8081/
```

### Accès VPN

- Place le port admin de Bootimus uniquement sur le réseau VPN
- Exige une connexion VPN pour l'accès admin
- Garde les ports de boot (69, 8080) sur un segment réseau séparé

### Gestion des mots de passe

-  Stocke le mot de passe admin de manière sécurisée (gestionnaire de mots de passe)
-  Renouvelle le mot de passe régulièrement en supprimant `.admin_password` et en redémarrant
- 🛡 Envisage une couche d'authentification supplémentaire (nginx avec certificats clients)

## Dépannage

### L'interface admin ne charge pas

```bash
# Check service is running
docker ps | grep bootimus

# Check logs
docker logs bootimus

# Verify port is accessible
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/stats

# Check firewall
sudo ufw status | grep 8081
```

### Impossible d'uploader de gros ISOs

```bash
# Check available disk space
df -h /opt/bootimus/data

# Upload limit is 10GB by default
# For larger ISOs, use download from URL or manual copy + scan
```

### Les changements ne se reflètent pas

- Force le rafraîchissement du navigateur (Ctrl+F5 ou Cmd+Shift+R)
- Vérifie la console du navigateur pour les erreurs (F12)
- Vérifie les réponses de l'API avec curl
- Consulte les logs serveur pour les erreurs détaillées

### L'API retourne des erreurs

```bash
# Check request format (JSON content-type for POST/PUT)
curl -v -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/clients \
  -H "Content-Type: application/json" \
  -d '{"mac_address":"00:11:22:33:44:55","name":"Test"}'

# Verify resource exists for update/delete
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/images | jq

# Check server logs
docker logs bootimus | tail -50
```

## Étapes suivantes

-  Lis le [Guide de gestion des images](images.md) pour la gestion des ISOs
-  Voir le [Guide de déploiement](deployment.md) pour une configuration en production
-  Configure le [Serveur DHCP](dhcp.md) pour le boot PXE
-  Configure la [Gestion des clients](clients.md) pour le contrôle d'accès
