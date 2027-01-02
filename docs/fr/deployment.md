#  Guide de déploiement

Guide complet pour déployer Bootimus dans différents environnements avec configurations réseau et stockage.

##  Table des matières

- [Démarrage rapide](#démarrage-rapide)
- [Déploiement Docker](#déploiement-docker)
- [Déploiement en binaire](#déploiement-en-binaire)
- [Configuration réseau](#configuration-réseau)
- [Configuration du stockage](#configuration-du-stockage)
- [Sauvegarde et restauration](#sauvegarde-et-restauration)
- [Sécuriser l'interface d'administration](#sécuriser-linterface-dadministration)
- [Options de base de données](#options-de-base-de-données)
- [Mises à jour distantes et confidentialité](#mises-à-jour-distantes-et-confidentialité)
- [Déploiement en production](#déploiement-en-production)
- [Multi-site](#multi-site)

## Démarrage rapide

### Docker (recommandé)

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

### Binaire standalone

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

## Déploiement Docker

### Docker Compose avec PostgreSQL

```bash
# Clone repository
git clone https://github.com/garybowers/bootimus
cd bootimus

# Start with PostgreSQL
docker-compose up -d

# View logs
docker-compose logs -f bootimus
```

La stack Docker Compose inclut :
- **Serveur Bootimus** : serveur principal de boot PXE/HTTP
- **PostgreSQL** : base de données pour la gestion clients/images
- **Health checks** : monitoring automatique des services
- **Stockage persistant** : volumes de données pour les ISOs et la base

### Structure des répertoires

Bootimus crée automatiquement les sous-répertoires :
- `/data/isos/` - fichiers d'images ISO et fichiers de boot extraits (en sous-répertoires par ISO)
- `/data/bootloaders/` - fichiers de bootloader personnalisés (optionnel)
- `/data/bootimus.db` - base SQLite (si mode SQLite)

## Configuration réseau

### Réseau bridge interne par défaut

Par défaut, les conteneurs utilisent un réseau bridge interne avec port forwarding :

```yaml
networks:
  bootimus_net:
    driver: bridge
    ipam:
      config:
        - subnet: 172.20.0.0/16
          gateway: 172.20.0.1
```

- **Serveur Bootimus** : `172.20.0.3`
- **PostgreSQL** : `172.20.0.2`
- **Accès depuis l'hôte** : via port forwarding (par ex. `localhost:8081`)

### Réseau bridgé avec IP statique sur le LAN

Pour les environnements PXE en production, tu peux vouloir le conteneur directement sur ton LAN avec une IP statique.

#### Étape 1 : trouver ton interface réseau

```bash
ip addr show  # Linux
# Look for your primary interface (e.g., eth0, ens33, enp0s3)
```

#### Étape 2 : éditer docker-compose.yml

Décommente les sections réseau `host_bridge` :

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

#### Étape 3 : configurer les détails du réseau

Mets à jour ces valeurs pour ton réseau :
- `parent` : l'interface réseau de ton hôte (par ex. `eth0`, `ens33`)
- `subnet` : ton sous-réseau LAN (par ex. `192.168.1.0/24`)
- `gateway` : l'IP de ton routeur (par ex. `192.168.1.1`)
- `ip_range` : l'IP statique pour Bootimus (par ex. `192.168.1.100/32`)
- `BOOTIMUS_SERVER_ADDR` : identique à l'IP statique

#### Étape 4 : démarrer le conteneur

```bash
docker-compose down
docker-compose up -d
```

#### Étape 5 : vérifier la connectivité

```bash
# From another machine on the LAN
curl http://192.168.1.100:8081

# Ping the container
ping 192.168.1.100
```

###  Notes importantes sur le réseau macvlan

- **Réseau macvlan** : le conteneur apparaît comme un périphérique séparé sur ton LAN
- **L'hôte ne peut pas joindre le conteneur** : la machine hôte ne peut pas communiquer directement avec les conteneurs macvlan. Utilise une VM/conteneur séparé pour l'accès admin, ou crée une interface macvlan sur l'hôte.
- **Conflits DHCP** : assure-toi que l'IP statique est hors de ta plage DHCP ou réservée dans ton serveur DHCP
- **Règles de pare-feu** : le conteneur contourne le pare-feu de l'hôte — configure le pare-feu du conteneur séparément si besoin

### Accéder aux conteneurs macvlan depuis l'hôte

Si tu as besoin d'accéder au conteneur macvlan depuis la machine hôte :

```bash
# Create a macvlan interface on the host
sudo ip link add macvlan0 link eth0 type macvlan mode bridge
sudo ip addr add 192.168.1.101/32 dev macvlan0
sudo ip link set macvlan0 up
sudo ip route add 192.168.1.100/32 dev macvlan0

# Now you can access the container from the host
curl http://192.168.1.100:8081
```

## Déploiement en binaire

### Configuration système requise

- **OS** : Linux (amd64, arm64, armv7)
- **Privilèges** : root requis pour le port 69 (TFTP), ou utilise des ports non privilégiés
- **Disque** : 10 Go+ pour le stockage des ISOs
- **Mémoire** : 512 Mo minimum, 2 Go+ recommandés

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

### Service systemd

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

## Configuration du stockage

### Structure du répertoire data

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

### Répertoires séparés pour les ISO et les bootloaders

Par défaut, les images ISO et les jeux de bootloaders personnalisés se trouvent dans `isos/` et `bootloaders/` à l'intérieur du répertoire data. L'un comme l'autre peut être placé ailleurs, par exemple pour garder les ISO sur un volume plus grand :

| Réglage | Option | Variable d'environnement | Valeur par défaut |
|---------|------|----------------------|---------|
| `iso_dir` | `--iso-dir` | `BOOTIMUS_ISO_DIR` | `<data_dir>/isos` |
| `bootloaders_dir` | `--bootloaders-dir` | `BOOTIMUS_BOOTLOADERS_DIR` | `<data_dir>/bootloaders` |
| `mirrors_dir` | `--mirrors-dir` | `BOOTIMUS_MIRRORS_DIR` | `<data_dir>/mirrors` |

```bash
bootimus serve --data-dir /opt/bootimus/data --iso-dir /mnt/images
```

- Bootimus crée les répertoires s'ils n'existent pas. Il ne déplace pas les fichiers existants : pour déplacer une installation, arrête Bootimus, déplace le contenu du répertoire puis redémarre-le avec le nouveau réglage.
- Les services NFS, NBD et SMB ainsi que les URL `/isos/` et `/boot/` servent tous depuis le répertoire ISO configuré. Les URL elles-mêmes ne changent pas.
- Le répertoire ISO ne doit pas être le répertoire data ni le contenir, et les deux répertoires ne doivent pas être identiques ni imbriqués l'un dans l'autre. Bootimus refuse de démarrer avec une telle disposition.
- Les sauvegardes excluent le répertoire ISO, où qu'il se trouve. Les jeux de bootloaders sont toujours enregistrés dans l'archive sous `bootloaders/` et restaurés dans le répertoire de bootloaders configuré.
- Avec Docker, monte le volume supplémentaire et définis la variable d'environnement, par exemple `-v /mnt/images:/images -e BOOTIMUS_ISO_DIR=/images`.
- `mirrors_dir` contient les [miroirs de paquets](package-mirrors.md), qui peuvent occuper des centaines de gigaoctets. Les mêmes règles de disposition s'appliquent, et les sauvegardes l'excluent.

### Espace disque requis

- **ISOs** : 1-10 Go par ISO
- **Fichiers extraits** : 100 Mo-3 Go par ISO
- **Base de données** : < 100 Mo
- **Recommandé** : 50 Go+ pour plusieurs ISOs

### Bonnes pratiques de stockage

1. **Utilise du SSD** : temps de boot plus rapides pour les clients
2. **Backups réguliers** : sauvegarde la base et les ISOs
3. **Surveille l'espace disque** : mets en place des alertes pour le manque d'espace
4. **Nettoie les vieux ISOs** : supprime les ISOs inutilisés pour libérer de l'espace

## Sauvegarde et restauration

### Faire une sauvegarde

**Settings → Backup → Download Backup** (ou `GET /api/backup/export`) produit un `.tar.gz` contenant un instantané cohérent de la base de données (`bootimus.db` pour SQLite, un `pg_dump` sous le nom `bootimus.sql` pour PostgreSQL) plus tout le reste du répertoire data sauf les dossiers `isos/` et `tools/`, qui sont des téléchargements reproductibles.

```bash
curl -H "Authorization: Bearer $TOKEN" -o bootimus-backup.tar.gz \
  http://localhost:8081/api/backup/export
```

Si l'export échoue en cours de route, par exemple parce qu'un fichier ne peut pas être lu, Bootimus interrompt le transfert au lieu de terminer l'archive. `curl` se termine alors avec une erreur, et le fichier partiel échoue à `gzip -t` et est refusé par la restauration ; vérifiez donc le code de sortie dans vos scripts de sauvegarde. Un fichier qui grossit pendant sa lecture est enregistré avec la longueur qu'il avait lorsque l'export l'a atteint.

### Restaurer une sauvegarde

Téléverse une sauvegarde depuis **Settings → Backup → Upload and Restore**, ou avec l'API :

```bash
curl -H "Authorization: Bearer $TOKEN" -F backup=@bootimus-backup.tar.gz \
  http://localhost:8081/api/backup/import
```

L'archive est validée (tar gzip, pas de chemin absolu ni `..`, pas de lien symbolique, une base de données à la racine, limite de 2 Gio) et décompressée dans `<data_dir>/.restore-pending/`. Rien ne change tant que Bootimus tourne : la base de données en cours d'utilisation ne peut pas être remplacée sous un serveur actif. La restauration est appliquée au prochain démarrage de Bootimus, avant l'ouverture de la base :

1. **SQLite** : le `bootimus.db` courant est renommé en `bootimus.db.pre-restore` (en remplaçant toute copie plus ancienne), les fichiers WAL et journal sont supprimés, et la base restaurée prend sa place.
2. **PostgreSQL** : le dump est rejoué avec `psql` sur la base configurée. `psql` doit être dans le `PATH` ; l'image Docker embarque `postgresql-client`, les installations standalone en ont besoin aux côtés de `pg_dump`. Le type de sauvegarde doit correspondre à la base configurée : une sauvegarde SQLite ne peut pas être restaurée dans un déploiement PostgreSQL. Le dump est vérifié à l'envoi et avant la restauration, et refusé s'il contient autre chose que les tables, données et réglages écrits par `pg_dump`, par exemple une commande `psql` ou une fonction.
3. Les autres fichiers (jeux de bootloaders, fichiers d'auto-installation, fichiers personnalisés, packs de pilotes) sont copiés par-dessus le répertoire data. Les fichiers existants portant le même nom sont remplacés ; ceux qui ne sont pas dans la sauvegarde sont laissés tels quels.

Si une étape échoue, Bootimus journalise l'erreur et s'arrête sans démarrer, et la restauration préparée reste en place pour que tu puisses corriger la cause (par exemple un `psql` manquant) et redémarrer. Supprime `<data_dir>/.restore-pending/` à la main, ou utilise **Cancel** dans la page Settings avant de redémarrer, pour abandonner une restauration.

La page Settings affiche un avis **Restore staged** jusqu'au redémarrage. `GET /api/backup/import` renvoie la même information, et `DELETE /api/backup/import` l'annule.

### Garder la configuration dans un gestionnaire de versions

Une sauvegarde est une copie complète du serveur, mais binaire. Pour garder tes réglages sous forme de texte, par exemple dans Git, exporte-les dans un seul fichier YAML :

```bash
bootimus config export /srv/bootimus-config/bootimus-export.yaml
```

La commande enregistre le fichier à l'emplacement indiqué et remplace celui qui existe. Le serveur peut continuer à tourner. Dans l'interface d'administration, **Settings → Fichier de configuration → Exporter la configuration** télécharge le même fichier sous le nom `bootimus-export.yaml`, tout comme `GET /api/config/export`. Le fichier a un ordre fixe et aucun horodatage : deux exportations ne diffèrent que là où la configuration diffère. Bootimus n'exécute pas Git lui-même : fais le commit comme tu veux.

**Dans le fichier** : le menu de démarrage et ses sous-menus, les images, les cibles SAN, les profils de déploiement, les groupes de clients, les clients statiques, les règles d'inscription, les planifications, les outils, tes propres profils de distribution, les miroirs de paquets et le nettoyage.

**Jamais dans le fichier** : les utilisateurs, les secrets à deux facteurs, les jetons d'API, les mots de passe BMC, CHAP et de démarrage, les mots de passe des comptes et les clés de produit des profils de déploiement, et le webhook. La liste `secrets_omitted`, à la fin, indique ce qui a été omis. Les clusters Kubernetes, les images de nœud, les ISO, les fichiers envoyés et les clients découverts n'y sont pas non plus.

> [!WARNING]
> Le texte que tu as écrit est exporté tel quel. Si tu as mis un mot de passe dans un paramètre de démarrage, un script de démarrage, une variable, une commande finale ou une URL, il est dans le fichier. Les fichiers d'installation automatique contiennent souvent des mots de passe : ils sont omis, sauf si tu ajoutes `--include-auto-install` ou coches la case.

Pour relire un fichier, utilise **Settings → Fichier de configuration → Vérifier l'importation**, ou :

```bash
bootimus config import bootimus-export.yaml --dry-run
bootimus config import bootimus-export.yaml
```

- Tu vois chaque modification avant qu'elle soit appliquée. Si quelque chose est faux dans le fichier, rien n'est modifié.
- Les mots de passe enregistrés sur le serveur sont conservés. Ensuite, Bootimus liste ceux qu'il te reste à saisir, ainsi que les ISO et autres fichiers manquants. D'ici là, les images et menus avec mot de passe de démarrage restent verrouillés et les profils n'installent aucune machine.
- Les éléments absents du fichier sont conservés, sauf si tu ajoutes `--prune` ou coches la case pour les supprimer. Une section absente du fichier n'est pas touchée du tout. Les miroirs de paquets, les outils intégrés ou téléchargés, les machines d'un cluster Kubernetes et les images dont l'ISO est sur le serveur ne sont jamais supprimés.
- Dans un script, ajoute `--yes` pour appliquer les modifications sans question.
- Après une importation en ligne de commande, redémarre le serveur s'il tourne, pour que les planifications et les miroirs utilisent les nouveaux réglages. Une importation dans l'interface d'administration ne demande pas de redémarrage.

#### Les ISO sur un nouveau serveur

Les ISO sont trop volumineuses pour le fichier, qui ne fait que les décrire : nom, réglages de démarrage, somme SHA-256 et adresse de téléchargement. Bootimus retient l'adresse de chaque ISO qu'il télécharge. Pour une ISO envoyée ou copiée, saisis-la dans **Adresse de téléchargement**, dans les propriétés de l'image. Les noms d'utilisateur, les mots de passe et tout ce qui suit un `?` sont retirés de l'adresse avant son enregistrement.

Après une importation, la fenêtre et la page **Images** listent les ISO manquantes. Pour chacune, tu peux :

- cliquer sur **Télécharger**, après avoir changé l'adresse si elle ne fonctionne plus
- ou copier le fichier à l'emplacement indiqué, cliquer sur **Regarder à nouveau**, puis sur **Vérifier et extraire**

**Tout préparer** le fait pour toutes les images qui ont une adresse ou un fichier copié. En ligne de commande, ajoute `--download-isos` : le serveur en marche commence dans les 15 secondes, ou à son prochain démarrage.

Bootimus compare chaque fichier à la somme de contrôle, extrait ses fichiers de démarrage et conserve les réglages de démarrage importés. Les fichiers netboot de Debian et Kali sont téléchargés à nouveau si l'ancien serveur les avait. Tant qu'une image n'est pas prête, elle n'apparaît pas dans le menu de démarrage et une analyse ne la supprime pas.

> [!NOTE]
> Les distributions retirent les anciennes versions et les liens de téléchargement de Windows expirent : certaines adresses cessent donc de fonctionner. Si le fichier n'est pas le même, Bootimus ne l'utilise pas, sauf si tu cliques sur **L'utiliser quand même**. Les ISO envoyées ou copiées avant la version 0.2.2 n'ont pas de somme de contrôle dans le fichier, sauf si tu les as vérifiées. Celles téléchargées avant cette version n'ont pas d'adresse : saisis-la toi-même.

## Sécuriser l'interface d'administration

L'interface admin parle HTTP en clair par défaut, donc les tokens de connexion, les mots de passe BMC et les sauvegardes traversent le réseau sans chiffrement. Active TLS pour tout ce qui dépasse un labo sur ton bureau.

### Certificat auto-signé

```bash
./bootimus serve --admin-tls
```

Au premier démarrage, Bootimus génère un certificat ECDSA P-256 valable dix ans, le stocke sous `<data_dir>/tls/admin.crt` et `admin.key` (mode 0600) et le réutilise à chaque démarrage suivant. Les subject alternative names couvrent l'adresse du serveur, le nom d'hôte, `localhost` et les adresses de loopback. L'empreinte SHA-256 est journalisée au démarrage et affichée sous **Server Info** pour que tu puisses la comparer à ce que ton navigateur indique.

Les navigateurs avertiront au sujet du certificat tant que tu ne lui fais pas confiance :

- **Firefox** : ouvre l'URL admin, choisis *Advanced* → *Accept the Risk and Continue*.
- **Chrome / Edge** : ouvre l'URL admin, clique sur *Advanced* → *Proceed*, ou importe `admin.crt` dans le magasin de confiance du système pour faire taire l'avertissement définitivement.
- **curl** : passe `--cacert data/tls/admin.crt`, ou `-k` pour ignorer la vérification.

Supprime les deux fichiers et redémarre pour générer un nouveau certificat, par exemple après avoir changé l'adresse du serveur.

### Ton propre certificat

```bash
./bootimus serve --admin-tls --admin-tls-cert /etc/bootimus/admin.pem --admin-tls-key /etc/bootimus/admin-key.pem
```

Les deux fichiers doivent être au format PEM. Le fichier de certificat peut contenir la chaîne complète. Bootimus exige TLS 1.2 ou plus récent. Après renouvellement des fichiers, envoie `SIGHUP` au processus et le nouveau certificat est pris en compte sans redémarrage :

```bash
kill -HUP $(pidof bootimus)
```

Si le rechargement échoue, le certificat précédent reste en service et l'erreur est journalisée.

Équivalent en fichier de configuration :

```yaml
admin_tls:
  enabled: true
  cert_file: /etc/bootimus/admin.pem
  key_file: /etc/bootimus/admin-key.pem
  redirect_port: 8082   # optional: plain HTTP here redirects to HTTPS
```

Variables d'environnement : `BOOTIMUS_ADMIN_TLS_ENABLED`, `BOOTIMUS_ADMIN_TLS_CERT_FILE`, `BOOTIMUS_ADMIN_TLS_KEY_FILE`, `BOOTIMUS_ADMIN_TLS_SELF_SIGNED`, `BOOTIMUS_ADMIN_TLS_REDIRECT_PORT`.

### Notes

- Seul le port admin change. Le port de boot reste en HTTP parce que les clients iPXE y récupèrent les kernels et les menus, et c'est pour cette raison que l'interface admin continue de construire les liens vers les ISOs et fichiers en `http://`.
- La connexion OIDC pose son cookie d'état avec l'attribut `Secure` dès que la requête est arrivée en TLS ; règle donc `oidc.redirect_url` sur l'adresse `https://` de l'interface admin.
- Un reverse proxy tel que Caddy, nginx ou Traefik devant le port admin reste une bonne alternative quand tu en exploites déjà un ; dans ce cas laisse `admin_tls.enabled` désactivé et termine TLS au niveau du proxy.

## Options de base de données

### Mode SQLite (par défaut)

SQLite est **activé par défaut** — aucune configuration requise !

```bash
# Run with SQLite (default)
./bootimus serve

# Database automatically created at: <data_dir>/bootimus.db
```

**Avantages** :
-  Zéro configuration
-  Base de données dans un seul fichier
-  Parfait pour les déploiements mono-serveur
-  Backups faciles (juste copier le fichier)

**Limitations** :
-  Concurrence inférieure à PostgreSQL
-  Mono-serveur uniquement (pas de clustering)

### Mode PostgreSQL

Pour les déploiements entreprise avec forte concurrence :

#### Méthode fichier de configuration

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

#### Méthode variables d'environnement

```bash
export BOOTIMUS_DB_HOST=postgres.example.com
export BOOTIMUS_DB_PORT=5432
export BOOTIMUS_DB_USER=bootimus
export BOOTIMUS_DB_PASSWORD=secretpassword
export BOOTIMUS_DB_NAME=bootimus
export BOOTIMUS_DB_SSLMODE=require

./bootimus serve
```

**Avantages** :
-  Forte concurrence
-  Déploiements multi-serveurs
-  Réplication avancée
-  Meilleures performances à grande échelle

**Prérequis** :
- Serveur PostgreSQL 12+
- Connectivité réseau vers la base
- Infrastructure supplémentaire

## Mises à jour distantes et confidentialité

Bootimus est auto-hébergé et ne fait **pas** de « phone home » en arrière-plan. Il est livré avec un catalogue complet de profils de distro et d'outils embarqué dans le binaire, il est donc pleinement fonctionnel sans aucun accès internet sortant.

Le **seul** moment où Bootimus contacte un service externe, c'est quand un opérateur déclenche **explicitement** une mise à jour des profils/outils — via les boutons « Check for Updates » de l'interface d'administration, la commande CLI `bootimus profiles update`, ou les endpoints `POST /api/profiles/update` et `POST /api/tools/update`. Chacun d'eux effectue un `GET` non authentifié d'un fichier JSON statique sur GitHub (`raw.githubusercontent.com/garybowers/bootimus/main/...`) et n'envoie aucune information système ni aucun identifiant.

Pour garantir qu'aucun contact distant n'ait jamais lieu (par ex. les déploiements air-gapped), lance-le avec les mises à jour distantes désactivées :

```bash
bootimus serve --disable-remote-profiles
# or in bootimus.yaml:  disable_remote_profiles: true
# or via env:           BOOTIMUS_DISABLE_REMOTE_PROFILES=true
```

Voir le [Guide des profils de distro](distro-profiles.md#mises-à-jour-distantes-et-confidentialité) pour tous les détails.

## Déploiement en production

### Docker avec SQLite (le plus simple)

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

### Docker Compose avec PostgreSQL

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

### Options de configuration

Bootimus utilise des valeurs par défaut raisonnables et nécessite très peu de configuration.

#### Ordre de priorité de la configuration

1. Flags en ligne de commande (priorité maximale)
2. Variables d'environnement (préfixées par `BOOTIMUS_`)
3. Fichier de configuration (`bootimus.yaml`)

#### Exemple de fichier de configuration

```yaml
# bootimus.yaml
tftp_port: 69
http_port: 8080
admin_port: 8081
data_dir: ./data          # Base data directory
iso_dir: ""                # ISO images and extracted boot files (default: <data_dir>/isos)
bootloaders_dir: ""        # Custom bootloader sets (default: <data_dir>/bootloaders)
mirrors_dir: ""            # Miroirs de paquets (par défaut : <data_dir>/mirrors)
server_addr: ""           # Auto-detected if not specified
bind_interface: ""        # Lie toutes les écoutes à une seule carte réseau, p. ex. eth0 (Linux uniquement ; toutes les interfaces si non spécifié)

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

#### Variables d'environnement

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

### Masquer le lien de sponsoring

`bootimus serve` affiche au démarrage un lien vers la page de sponsoring du projet. Pour le masquer :

```bash
bootimus serve --disable-sponsors
# or in bootimus.yaml:  disable_sponsors: true
# or via env:           BOOTIMUS_DISABLE_SPONSORS=true
```

## Dépannage

### Permission denied sur le port 69

```bash
# Run as root
sudo ./bootimus serve

# Or use Docker with NET_BIND_SERVICE capability
docker run --cap-add NET_BIND_SERVICE ...

# Or use non-privileged port
./bootimus serve --tftp-port 6969
```

### Connexion à la base échouée

```bash
# Check SQLite database
ls -la data/bootimus.db

# For PostgreSQL, test connection
psql -h localhost -U bootimus -d bootimus

# Check PostgreSQL logs
docker logs bootimus-db
```

### Le conteneur n'est pas joignable sur le LAN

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

### Espace disque épuisé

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

## Multi-site

Les agences peuvent faire tourner une réplique en lecture seule qui reflète cette instance et boote les clients locaux depuis des copies locales. Voir le [guide multi-site](multi-site.md).

## Étapes suivantes

-  Lis le [Guide de gestion des images](images.md) pour la gestion des ISOs
-  Voir le [Guide de la console d'administration](admin.md) pour la gestion
-  Configure le [Serveur DHCP](dhcp.md) pour le boot PXE
