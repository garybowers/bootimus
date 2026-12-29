# Miroirs de paquets

Bootimus peut conserver des copies locales de dépôts de paquets Linux et décider quand leurs mises à jour atteignent tes machines. Il prend en charge les dépôts **pacman** (Arch Linux), **apt** (Debian, Ubuntu) et **rpm** (Fedora, RHEL, openSUSE). Des réglages prêts à l'emploi sont fournis pour Arch, Debian, Ubuntu et Fedora, et tu peux ajouter tout autre dépôt dans l'un de ces formats.

Rien ne se synchronise tout seul. Un miroir ne télécharge que lorsque tu lances une synchronisation, sauf si tu lui donnes une planification.

## Fonctionnement

- Une **synchronisation** copie les nouveaux paquets de la source et crée un **instantané** : l'état exact du dépôt à ce moment. Si rien n'a changé, aucun instantané n'est créé.
- Un **canal** est ce que les machines utilisent. Chaque canal utilise un instantané, et ses machines ne voient que les paquets qu'il contient.
- **Publier** un instantané (Promote) fait passer un canal à celui-ci. C'est ainsi que les mises à jour sont livrées.

Un nouveau miroir a deux canaux :

| Canal | Comportement |
|-------|--------------|
| `testing` | Passe à chaque nouvel instantané après une synchronisation |
| `stable` | Reste vide jusqu'à ce que tu publies un instantané, et ne change qu'à la publication suivante |

Tu peux adapter ce schéma : ajouter et supprimer des canaux, et choisir pour chacun s'il suit les nouveaux instantanés.

Les paquets communs à plusieurs instantanés ne sont stockés qu'une fois ; un instantané supplémentaire n'occupe donc que la place de ce qui a changé.

## Démarrage rapide

1. Ouvre **Package Mirrors** et clique sur **Add Mirror**.
2. Choisis une distribution. Tous les réglages sont modifiables.
3. Clique sur **Check Size** pour voir la taille du téléchargement, puis sur **Save**.
4. Clique sur **Sync Now**. Tu peux arrêter une synchronisation à tout moment ; la suivante reprend là où elle s'est arrêtée.
5. Clique sur **Promote** à côté de `stable`. Cette étape s'oublie facilement : d'ici là, `stable` est vide et les machines qui l'utilisent reçoivent une erreur « introuvable » (404). La page t'indique quels canaux sont encore vides.
6. Clique sur **Machine Setup** pour un canal et copie les réglages sur tes machines.

La même chose en ligne de commande :

```bash
bootimus mirror presets
bootimus mirror add arch --preset arch
bootimus mirror plan arch
bootimus mirror sync arch
bootimus mirror promote arch stable
bootimus mirror client-config arch stable
```

Les commandes utilisent la même configuration que le serveur (`--data-dir`, `--config` ou variables d'environnement) et peuvent s'exécuter pendant qu'il tourne.

## Retenir les mises à jour

```bash
bootimus mirror sync arch                      # testing reçoit les nouveaux paquets, pas stable
bootimus mirror compare arch stable testing    # ce qui changerait
bootimus mirror promote arch stable testing    # publier ce qui a été testé
bootimus mirror rollback arch stable           # revenir à l'instantané précédent
```

Un retour en arrière change ce que propose le canal. Les machines qui ont déjà installé les paquets plus récents les gardent jusqu'à ce qu'on leur demande de rétrograder, par exemple avec `pacman -Syuu` ou `dnf distro-sync` ; avec apt, il faut nommer ou épingler les anciennes versions.

La page web marque un canal **Behind** quand un instantané plus récent existe, et **Compare with Latest** liste les paquets qui changeraient.

## Préréglages fournis

| Préréglage | Contenu | Taille approximative |
|------------|---------|----------------------|
| `arch` | core, extra, multilib | 115 Go |
| `debian-13`, `debian-12` | main, contrib, non-free, non-free-firmware pour amd64 | 122 Go, 97 Go |
| `debian-13-security`, `debian-12-security` | Mises à jour de sécurité | 18 Go, 19 Go |
| `ubuntu-26.04`, `ubuntu-24.04` | Version, mises à jour et sécurité pour amd64 | 320 Go, 555 Go |
| `fedora-44`, `fedora-43` | Everything et mises à jour pour x86_64 | 188 Go, 193 Go |

Ces tailles concernent un seul instantané et augmentent avec le temps. **Check Size** donne la valeur actuelle. Pour gagner de la place, retire les composants, suites ou dépôts inutiles.

Debian publie les mises à jour de sécurité dans un dépôt séparé : ajoute son préréglage de sécurité comme second miroir.

## Autres distributions et dépôts

Choisis **Another distribution or repository…** dans le formulaire, ou passe les réglages en ligne de commande :

```bash
bootimus mirror add docker --format apt \
  --upstream https://download.docker.com/linux/debian \
  --repo trixie --component stable --arch amd64 \
  --verify --key-file docker.asc

bootimus mirror add rocky-9 --format rpm \
  --upstream https://dl.rockylinux.org/pub/rocky \
  --repo '9/BaseOS/{arch}/os' --repo '9/AppStream/{arch}/os' --arch x86_64
```

| Réglage | pacman | apt | rpm |
|---------|--------|-----|-----|
| Dépôts | Noms de dépôts, comme `core` | Suites, comme `trixie` | Chemins sous l'URL ; `{arch}` est remplacé |
| Composants | - | Comme `main` | - |
| Dépôt à l'URL même | - | `./` | `/` |
| Organisation | Emplacement d'un dépôt, `{repo}/os/{arch}` par défaut | - | - |

Les URL sources suivantes servent de secours, dans l'ordre, quand une précédente échoue.

### Partager des préréglages

**Export Preset** (ou `bootimus mirror export <name>`) écrit les réglages d'un miroir dans un fichier JSON. Charge-le dans le formulaire d'un autre serveur, ou utilise `bootimus mirror add <name> --file preset.json`.

Les préréglages peuvent aussi être publiés dans un profil de distribution, dans sa liste `package_mirrors`. Ils sont alors proposés dans le formulaire à côté de ceux fournis, et ceux des profils officiels arrivent par **Check for Updates**. Voir [Profils de distribution](distro-profiles.md#préréglages-de-miroirs-de-paquets).

## Signatures

Les machines vérifient les signatures avec leurs propres clés, exactement comme avec les miroirs officiels. Bootimus ne resigne rien. Il peut aussi les vérifier pendant la synchronisation, afin de repérer une source altérée avant toute mise à disposition :

| Format | Ce qui est vérifié pendant la synchronisation |
|--------|-----------------------------------------------|
| pacman | La signature de chaque paquet. Pour Arch, les clés des empaqueteurs viennent de `archlinux-keyring` et doivent être certifiées par au moins trois clés maîtresses de la distribution |
| apt | La signature de l'index, qui couvre la somme de contrôle de chaque paquet |
| rpm | La signature de l'index, si la source en fournit une |

C'est activé dans les préréglages Arch, Debian et Ubuntu. **Fedora ne signe pas l'index de ses dépôts** : la synchronisation s'appuie alors sur HTTPS et les sommes de contrôle, et les machines vérifient la signature de chaque paquet. Chaque téléchargement est toujours comparé à la somme de contrôle de l'index.

Si une vérification échoue, la synchronisation échoue et chaque canal reste sur son instantané actuel.

## Réglages

| Réglage | Option CLI | Défaut | Signification |
|---------|------------|--------|---------------|
| Storage location | `--location` | `default` | Où les fichiers sont conservés ; voir [Stockage](#stockage). Se change ensuite avec **Move** ou `bootimus mirror move` |
| Automatic sync | `--schedule` | Désactivé | Planification cron, comme `0 3 * * 1` ; vide signifie manuel uniquement |
| Snapshots to keep | `--keep` | 4 | Les instantanés plus anciens sont supprimés après une synchronisation, sauf ceux qu'un canal utilise ; `0` les garde tous |
| Disk space to leave free | `--min-free` | 20 Go | Une synchronisation qui entamerait cet espace ne démarre pas |
| Parallel downloads | `--parallel` | 6 | Téléchargements simultanés |
| Download limit | `--bandwidth` | Aucune | En mégabits par seconde |
| Accept an expired index | `--allow-expired` | Désactivé | Pour les suites apt qui ne sont plus mises à jour |
| Serve this mirror | `--enabled` | Activé | Désactivé, le miroir n'est pas servi et sa planification ne s'exécute pas |

Modifie-les avec **Edit** ou `bootimus mirror set <name>`.

## Stockage

Les miroirs sont stockés dans `mirrors/` dans le répertoire de données, sauf si tu choisis un autre endroit. Ils peuvent être volumineux : chacun peut donc avoir son propre disque ou dossier.

Sous **Storage**, sur la page Package Mirrors, clique sur **Add Storage Location**, puis choisis cet emplacement en ajoutant un miroir. L'espace libre de chaque emplacement est affiché. En ligne de commande :

```bash
bootimus mirror location add big-disk /mnt/big/mirrors
bootimus mirror location list
bootimus mirror add debian --preset debian-13 --location big-disk
```

- Bootimus crée le dossier si son parent existe. Il ne doit pas chevaucher les répertoires de données, d'ISO ou de bootloaders, ni un autre emplacement.
- Avec Docker, monte d'abord le disque dans le conteneur, par exemple avec `-v /mnt/big:/big`, et utilise le chemin à l'intérieur du conteneur.
- `--mirrors-dir` place l'emplacement par défaut lui-même sur [un autre disque](deployment.md#répertoires-séparés-pour-les-iso-et-les-bootloaders).
- Les sauvegardes incluent les réglages, mais pas les paquets téléchargés.

### Déplacer un miroir

Clique sur **Move** pour un miroir, ou lance `bootimus mirror move debian big-disk`. Les machines peuvent continuer à installer pendant le déplacement. Lors d'une copie vers un autre disque, la somme de contrôle de chaque paquet est vérifiée, et l'ancienne copie n'est supprimée qu'une fois la nouvelle complète. Un déplacement arrêté laisse le miroir où il était.

### Quand un disque manque

Bootimus dépose de petits fichiers marqueurs dans chaque emplacement. S'ils sont absents, par exemple parce que le disque n'est pas monté, les synchronisations s'arrêtent avec une erreur au lieu de remplir le disque en dessous, et les machines reçoivent une erreur jusqu'au retour du disque.

Si le disque est maintenant monté ailleurs, modifie l'emplacement avec **Edit** ou `bootimus mirror location set big-disk /nouveau/chemin`. S'il est perdu, fais pointer l'emplacement vers un dossier vide avec `--take-over`, puis synchronise de nouveau. De nouveaux instantanés sont créés, et les canaux qui ne les suivent pas doivent être promus à nouveau.

### Utiliser un NAS

Monte le partage NFS ou SMB sur le serveur comme n'importe quel disque, puis ajoute un de ses dossiers comme emplacement :

```bash
mount -t nfs4 192.168.1.20:/export /mnt/nas
bootimus mirror location add nas /mnt/nas/mirrors
```

Avec Docker, laisse Docker monter le partage. Démarre le conteneur avec `-v nas:/nas` et utilise `/nas/mirrors` comme dossier :

```bash
docker volume create -d local -o type=nfs4 -o o=addr=192.168.1.20,rw -o device=:/export nas
bootimus mirror location add nas /nas/mirrors
```

- Ne mets que des miroirs sur le partage. Garde le répertoire de données sur un disque local, car la base SQLite qu'il contient ne fonctionne pas de façon fiable sur un partage réseau.
- Bootimus doit pouvoir écrire sur le partage. Pour SMB, monte-le avec l'`uid` du compte sous lequel Bootimus tourne.
- Si le NAS ne répond plus, ses miroirs renvoient une erreur après quelques secondes et ceux stockés ailleurs continuent. À son retour, tout reprend sans redémarrage. Une synchronisation ou un déplacement déjà en cours attend le NAS.

## Adresses

Les miroirs sont servis en HTTP sur le port de démarrage, sans connexion :

```
http://<server>:8080/mirror/<name>/<channel>/
http://<server>:8080/mirror/<name>/snapshot-<id>/
```

La seconde forme sert toujours le même instantané, ce qui est utile pour un build reproductible.

## Installations automatisées

Les [fichiers d'auto-installation](auto-install.md) peuvent installer depuis un miroir : les nouvelles machines démarrent alors avec les paquets que tu as publiés.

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

Pour donner des canaux différents à des groupes de machines, définis une [variable](auto-install.md#variables) comme `channel` sur chaque groupe de clients et écris `{{VAR.channel}}` à la place de `stable`.

## Limites

- Les canaux changent d'instantané en bloc. Retenir un seul paquet, ou publier automatiquement après quelques jours, n'est pas pris en charge.
- Les [réplicas](multi-site.md) ne copient pas les miroirs.
- Les index `Contents` d'apt (utilisés par `apt-file`) ne sont pas copiés.
