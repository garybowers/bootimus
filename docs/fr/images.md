#  Guide de gestion des images

Guide complet pour gérer les images ISO, extraire les fichiers de boot, et gérer les cas spéciaux comme le netboot Debian/Ubuntu.

##  Table des matières

- [Ajouter des images](#ajouter-des-images)
- [Sommes de contrôle et notifications de mise à jour](#sommes-de-contrôle-et-notifications-de-mise-à-jour)
- [Images noyau unifiées (UKI)](#images-noyau-unifiées-uki)
- [OpenBSD et NetBSD](#openbsd-et-netbsd)
- [WinPE et médias de secours](#winpe-et-médias-de-secours)
- [Script de boot personnalisé](#script-de-boot-personnalisé)
- [Extraction du kernel](#extraction-du-kernel)
- [Support netboot](#support-netboot)
- [Mémoire requise pour les ISOs live casper](#mémoire-requise-pour-les-isos-live-casper)
- [Distributions supportées](#distributions-supportées)
- [Dépannage](#dépannage)

## Ajouter des images

### Upload via l'interface web

1. Va sur le panneau admin : `http://your-server:8081`
2. Clique sur le bouton **« Upload ISO »**
3. Drag-and-drop le fichier ISO ou clique pour parcourir
4. Optionnellement, ajoute une description
5. Coche **« Public »** pour le rendre accessible à tous les clients
6. Clique sur **« Upload »**

**Limites d'upload** : 10 Go par fichier

### Upload via l'API

```bash
curl -u admin:password -X POST http://localhost:8081/api/images/upload \
  -F "file=@/path/to/ubuntu-24.04-live-server-amd64.iso" \
  -F "description=Ubuntu 24.04 LTS Server" \
  -F "public=true"
```

### Télécharger depuis une URL

Télécharge les ISOs directement sur le serveur sans upload local :

**Via l'interface web** :
1. Clique sur le bouton **« Download from URL »**
2. Entre l'URL de téléchargement de l'ISO
3. Ajoute une description
4. Clique sur **« Download »**

**Via l'API** :
```bash
curl -u admin:password -X POST http://localhost:8081/api/images/download \
  -H "Content-Type: application/json" \
  -d '{
    "url": "https://releases.ubuntu.com/24.04/ubuntu-24.04-live-server-amd64.iso",
    "description": "Ubuntu 24.04 LTS Server"
  }'
```

**Suivre la progression** :
```bash
curl -u admin:password http://localhost:8081/api/downloads/progress?filename=ubuntu-24.04-live-server-amd64.iso
```

### Tâches en arrière-plan

Les téléchargements et extractions s'exécutent sur le serveur : ils continuent donc si tu quittes la page ou fermes le navigateur. La cloche de la barre de titre indique combien de tâches sont en cours ou en attente. Elle ouvre une liste avec leur avancement et te prévient quand une tâche se termine ou échoue, même en ton absence. Les tâches des miroirs de paquets et des images disque sont dans la même liste.

- **En même temps** : jusqu'à deux téléchargements d'images, deux téléchargements netboot ou d'outils, et deux extractions. Les autres attendent leur tour.
- **Fichiers incomplets** : un téléchargement ne reçoit son vrai nom qu'une fois complet et sa somme de contrôle vérifiée. D'ici là, c'est un fichier caché `.bootimus-….partial` que les scans ignorent et que le menu de boot ne propose jamais.
- **Annuler et réessayer** : annuler supprime le fichier incomplet. Réessayer recommence depuis le début.
- **Redémarrages** : si Bootimus s'arrête, ses tâches apparaissent comme **Interrompue** et peuvent être relancées. Elles ne reprennent pas toutes seules.
- **Historique** : les tâches terminées restent 30 jours dans la liste, 100 au maximum. Vider la liste ne supprime aucune image.

Les uploads sont différents : le fichier vient de ton navigateur, garde donc la page ouverte jusqu'à la fin de l'envoi.

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/jobs
curl -H "Authorization: Bearer $TOKEN" -X POST "http://localhost:8081/api/jobs/cancel?id=12"
curl -H "Authorization: Bearer $TOKEN" -X POST "http://localhost:8081/api/jobs/retry?id=12"
bootimus jobs
```

### Sommes de contrôle et notifications de mise à jour

**Vérification au téléchargement.** Quand un ISO est récupéré via **Get Images** (le catalogue intégré), Bootimus cherche un fichier de sommes de contrôle publié à côté (`SHA256SUMS`, `sha256sum.txt` et similaires) et hache le téléchargement au fil de l'eau. Une différence fait échouer le téléchargement et supprime le fichier, de sorte qu'une image tronquée ou altérée n'atteint jamais le menu de boot. Les téléchargements depuis une simple URL peuvent aussi être vérifiés en passant un `sha256` ou une `checksum_url` à `/api/images/download` :

```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/images/download \
  -H "Content-Type: application/json" \
  -d '{"url": "https://releases.ubuntu.com/24.04.4/ubuntu-24.04.4-live-server-amd64.iso",
       "checksum_url": "https://releases.ubuntu.com/24.04.4/SHA256SUMS"}'
```

Les images vérifiées affichent un badge **✓ Verified** dans la liste des images et le SHA-256 enregistré dans le panneau des propriétés de l'image. Les images téléchargées sans somme de contrôle publiée, ou uploadées à la main, sont marquées **Unverified** ; colle un SHA-256 ou l'URL d'un fichier de sommes de contrôle dans le panneau des propriétés et clique sur **Verify** pour hacher le fichier en arrière-plan (`POST /api/images/verify?filename=…`, interroge la même URL en `GET`).

**Nouvelles versions.** Une fois par jour (et via **Settings → Housekeeping → Check now**, ou `POST /api/catalogue/check`) Bootimus compare les images installées avec le catalogue. Une image téléchargée depuis le catalogue est reconnue par sa distribution et sa ligne de version, donc `ubuntu-24.04.3-desktop-amd64.iso` est signalée quand `24.04.4` apparaît ; les images ajoutées avant cette fonctionnalité sont reconnues d'après la forme de leur nom de fichier. Les images signalées portent un badge **Update available** et un bouton **Download newer version** dans le panneau des propriétés, les outils affichent le même badge avec **Download newer**, et le tableau de bord compte les mises à jour en attente. La vérification utilise le catalogue en ligne quand les mises à jour de profils distantes sont autorisées et se rabat sur le catalogue embarqué dans le binaire quand `--disable-remote-profiles` est défini. Décoche **Check the catalogue daily** sous Housekeeping pour la désactiver.

### Organiser avec des dossiers

Les ISOs placés dans des sous-répertoires sont automatiquement regroupés dans le menu de boot :

```
/data/isos/
├── ubuntu-24.04.iso              # ungrouped
├── linux/                        # "linux" group
│   ├── debian-12.iso
│   └── servers/                  # "servers" subgroup under "linux"
│       └── truenas-scale.iso
└── windows/                      # "windows" group
    └── win11.iso
```

Les groupes sont créés automatiquement au démarrage et lors du scan. Ils peuvent aussi être gérés manuellement via l'onglet Groups dans l'UI admin. Un dossier garde son groupe quand tu renommes ou déplaces ce groupe, et une image que tu déplaces dans un autre groupe y reste après le scan suivant.

### Organiser le menu de boot

Chaque groupe d'images est un sous-menu. **Boot Menu → Menu contents** liste toutes les entrées dans l'ordre du menu et te permet de :

- créer, renommer, décrire, imbriquer, masquer et supprimer des sous-menus
- réordonner les entrées avec les boutons fléchés ou en les faisant glisser
- déplacer des images, des sous-menus et des outils dans un sous-menu, ou les remettre dans le menu principal
- ajouter tes propres titres, et ajouter ou retirer **Boot from Local Disk**, **Drop to iPXE shell** et **Reboot** dans chaque menu

Chaque modification est enregistrée immédiatement et apparaît dans l'émulateur à côté de la liste. Tout fonctionne au clavier seul, et les utilisateurs en lecture seule voient l'organisation.

- **Rien ne change tout seul.** Tant que tu n'organises rien, le menu garde son ordre automatique. **Restore automatic order** le rétablit plus tard. Dans un menu organisé, le champ **Order** d'un groupe ne compte plus.
- **Les règles d'accès s'appliquent toujours.** La liste montre tout ; un client ne reçoit que les images qu'il peut démarrer. Un sous-menu où un client ne peut rien voir lui est masqué, et les mots de passe d'image sont demandés comme d'habitude.
- **Rien ne se perd.** Les nouvelles images et les nouveaux groupes apparaissent d'eux-mêmes dans le menu. Supprimer un sous-menu déplace ses images et sous-menus dans le menu principal et remet ses outils dans le menu Tools. Le menu principal propose toujours **Boot from Local Disk**, et chaque sous-menu garde un retour.
- **Entrée par défaut.** Si l'image du prochain boot, l'image du profil ou la cible SAN d'un client se trouve dans un sous-menu, le menu principal présélectionne ce sous-menu et le sous-menu présélectionne l'entrée. Le compte à rebours s'écoule alors une fois par menu.

**Via l'API** :
```bash
curl -u admin:password http://localhost:8081/api/boot-menu/layout

curl -u admin:password -X PUT http://localhost:8081/api/boot-menu/layout \
  -H "Content-Type: application/json" \
  -d '{"menus":[{"id":3,"entries":["image:debian-13.iso","tool:memtest86plus","heading:Leave","back"]}]}'
```

Le menu `0` est le menu principal ; les autres numéros sont des ID de groupe. Une image ou un `group:<id>` listé est déplacé dans ce menu. La liste complète des clés d'entrée se trouve dans la référence API.

### Scanner les ISOs existants

Si tu copies manuellement des ISOs dans le répertoire data (y compris dans des sous-répertoires) :

1. Copie les fichiers ISO dans le répertoire `/data/isos/` (ou ses sous-répertoires)
2. Clique sur le bouton **« Scan for ISOs »** dans le panneau admin
3. Bootimus détecte et enregistre les nouveaux ISOs et crée des groupes à partir des dossiers

**Via l'API** :
```bash
curl -u admin:password -X POST http://localhost:8081/api/scan
```

## Images noyau unifiées (UKI)

Une image noyau unifiée (UKI) est un exécutable EFI unique qui regroupe un noyau Linux, son initrd et sa ligne de commande noyau. Bootimus démarre les UKI directement, sans extraction.

**Ajouter une UKI** : téléverse le fichier `.efi`, télécharge-le depuis une URL ou copie-le dans `/data/isos/` puis lance un scan, exactement comme pour une ISO. Bootimus n'enregistre que les fichiers `.efi` qui sont des UKI (exécutables EFI avec une section `.linux`) ; les autres programmes EFI sont refusés et les fichiers situés dans le dossier extrait d'une ISO sont ignorés.

**Paramètres de boot** : la ligne de commande intégrée dans la section `.cmdline` de l'UKI est copiée dans les paramètres de boot de l'image lors de son premier ajout, pour que tu puisses la voir et la modifier dans les propriétés de l'image. Bootimus démarre l'image avec :

```
kernel http://<server>:8080/isos/<image>.efi <boot parameters>
```

Avec Secure Boot désactivé, ces paramètres remplacent la ligne de commande intégrée, c'est pourquoi celle-ci est pré-remplie. Avec Secure Boot activé, le systemd-stub de la plupart des UKI les ignore et utilise toujours la ligne de commande intégrée.

**UEFI uniquement** : les UKI sont des programmes EFI, les clients en BIOS legacy ne peuvent donc pas les démarrer. En choisir une sur un client BIOS affiche un message indiquant qu'UEFI est nécessaire.

## OpenBSD et NetBSD

OpenBSD et NetBSD ne bootent pas depuis un kernel et un initrd à la manière de Linux. Chacun embarque son propre chargeur réseau de second niveau, et ce chargeur ne parle que TFTP : il récupère son fichier de configuration et le kernel d'installation à la racine du serveur TFTP. Bootimus supporte les deux en extrayant ces fichiers de l'ISO d'installation et en les servant via son serveur TFTP ; le port TFTP doit donc être joignable depuis les clients (il l'est déjà pour le PXE lui-même).

**Ajouter une image** : uploade `install77.iso` (ou `cd77.iso`) pour OpenBSD, ou `NetBSD-10.1-amd64.iso` pour NetBSD, puis lance **Extract Kernel/Initrd** comme pour n'importe quel autre ISO. L'extraction copie les chargeurs et le kernel d'installation dans un dossier `bsd/` à côté de l'ISO et extrait l'arborescence complète de l'ISO pour que l'installeur puisse récupérer ses sets depuis `http://<server>:8080/boot/<image>/iso/`.

| Distribution | Chargeurs pris dans l'ISO | Kernel |
|--------------|---------------------------|--------|
| OpenBSD | `pxeboot` (BIOS), `BOOTX64.EFI`, `BOOTIA32.EFI`, `BOOTAA64.EFI` (UEFI) depuis `/<version>/<arch>/` | `bsd.rd` |
| NetBSD | `pxeboot_ia32.bin` (BIOS) depuis `/<arch>/installation/misc/`, `bootx64.efi` (UEFI) quand l'ISO en contient un | `netbsd-INSTALL.gz` |

**Fonctionnement du boot** : l'entrée de menu chaîne vers un petit script iPXE sur le port HTTP, qui note que ce client (par adresse IP) a choisi cette image, puis chaîne le chargeur correspondant en TFTP depuis `bsd/<image>/`. Pendant les 15 minutes suivantes, les requêtes de cette IP pour les fichiers que les chargeurs cherchent à la racine TFTP (`etc/boot.conf`, `etc/random.seed`, `bsd.rd`, `bsd` pour OpenBSD ; `boot.cfg`, `EFI/NetBSD/boot.cfg`, `netbsd` et `netbsd-INSTALL.gz` pour NetBSD) sont servies depuis cette image. Le fichier de configuration est généré à la volée et pointe le chargeur vers le kernel sous `bsd/<image>/`, donc les chemins explicites fonctionnent aussi. Si l'ISO n'a pas le chargeur pour le firmware du client, celui-ci voit un message l'indiquant et revient au menu.

**Console série et autres réglages du chargeur** : place des lignes de configuration supplémentaires du chargeur dans les **Boot Parameters** de l'image, séparées par des points-virgules. Pour OpenBSD, elles sont ajoutées au `boot.conf` généré, par exemple `stty com0 115200;set tty com0`. Pour NetBSD, elles sont ajoutées au `boot.cfg` généré, par exemple `consdev=com0`.

**Limitations connues** :

- Ce support est récent et n'a pas encore été vérifié sur du matériel réel. Merci de signaler ce qui fonctionne et ce qui ne fonctionne pas.
- Le `pxeboot_ia32.bin` de NetBSD effectue son propre échange DHCP une fois chargé et lit le champ DHCP `filename` pour choisir entre NFS et TFTP. Sans préfixe `tftp:` à cet endroit, il utilise NFS par défaut, ce que Bootimus ne fournit pas pour cet usage. Si le chargeur indique qu'il ne peut pas ouvrir `boot.cfg` ou le kernel, tape `boot tftp:bsd/<image>/netbsd-INSTALL.gz` à son invite, ou donne aux clients NetBSD `filename "tftp:boot.cfg";` sur ton serveur DHCP. Les chargeurs d'OpenBSD utilisent toujours TFTP et n'ont pas besoin de cette étape.
- L'association par client est indexée par adresse IP ; deux clients derrière la même adresse NAT qui bootent des images BSD différentes à moins de 15 minutes d'écart recevraient donc la même configuration.
- L'autoinstall des installeurs BSD n'est pas encore câblé. Les installeurs peuvent quand même récupérer leurs sets depuis l'arborescence ISO extraite en HTTP.

## WinPE et médias de secours

Bootimus démarre les installeurs Windows via [wimboot](https://ipxe.org/wimboot), et le même chemin couvre désormais les médias de secours basés sur WinPE tels que le WinPE de Sergei Strelec, Active@ Boot Disk et Hiren's BootCD PE.

**Dispositions supportées** : tout ISO qui contient un `BCD` (sous `boot/` ou `efi/microsoft/boot/`), `boot/boot.sdi` et au moins un fichier `.wim`. Les médias d'installation ont aussi `sources/install.wim` ou `install.esd` ; un média qui n'en a pas est classé dans le profil **WinPE / Rescue Media** (`winpe`) au lieu de **Windows**, donc aucun traitement d'auto-installation ou SMB ne lui est appliqué. Les fichiers WIM situés dans les quatre premiers niveaux de répertoires sont trouvés, donc les `SSTR/*.wim` de Strelec et les dispositions similaires fonctionnent sans rien renommer.

**Choisir le WIM** : après extraction, le panneau des propriétés de l'image liste chaque WIM trouvé avec sa taille. Choisis celui que wimboot doit charger et, quand un WIM contient plusieurs images, l'index d'image. L'index n'est ajouté à la ligne wimboot que s'il est supérieur à un, et un `index=` explicite dans les paramètres de boot est prioritaire. La même chose peut se régler via l'API :

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"wim_path":"SSTR/strelec10x64Eng.wim","wim_index":1}' \
  "http://localhost:8081/api/images/winpe?filename=WinPE_Strelec.iso"
```

**Fonctionnement du boot** : quand le WIM sélectionné contient ses propres `BCD` et `boot.sdi`, comme les médias d'installation Windows sous `\Windows\Boot\DVD\PCAT`, seul ce WIM est envoyé au client et wimboot y prend les deux fichiers. Cela évite l'écran noir que certains médias produisent quand le BCD du DVD est utilisé. Un WIM qui ne les contient pas, par exemple un WinPE créé avec `MakeWinPEMedia` du Windows ADK, est envoyé avec le `BCD` et le `boot.sdi` de l'ISO. Bootimus vérifie le WIM avec `wimlib-imagex` à l'extraction de l'image et à chaque enregistrement de ses propriétés ou de la sélection du WIM ; une image extraite avec une version antérieure est donc corrigée en enregistrant ses propriétés une fois. Les paramètres de boot sont limités aux options propres à wimboot (`rawbcd`, `rawwim`, `gui`, `linear`, `quiet`, `pause`, `index`, `initrdfile`), exactement comme pour les installeurs Windows.

**Limitations** :

- Les programmes que l'environnement de secours s'attend à trouver sur son propre média de boot (par exemple le dossier `SSTR` d'outils portables de Strelec) ne sont pas dans le WIM, ils manquent donc après un boot PXE à moins que l'environnement ne puisse les récupérer lui-même par le réseau. Le bureau WinPE de base et les outils intégrés au WIM fonctionnent.
- Les médias qui ont besoin de leurs propres entrées BCD (menus `bootmgr` personnalisés, menus de sélection multi-WIM) démarrent directement dans le WIM choisi au lieu d'afficher ce menu. Un [script de boot personnalisé](#script-de-boot-personnalisé) peut charger à la place les fichiers de boot du média.
- Les fichiers `.wim` seuls ne peuvent pas encore être uploadés tels quels ; place-les sur un ISO avec un `BCD` et `boot.sdi`, ou utilise un ISO de secours complet.

## Script de boot personnalisé

Chaque image peut porter ses propres commandes iPXE. Quand le champ **Custom Boot Script** des propriétés de l'image est rempli, Bootimus envoie ces commandes à la place de celles qu'il générerait et ignore la méthode de boot, les paramètres de boot, le choix du kernel et de l'initrd ainsi que la sélection du WIM de l'image. Vider le champ rétablit les commandes générées.

Bootimus écrit toujours tout ce qui entoure le script : l'entrée de menu, la demande du mot de passe de l'image, le menu de choix du fichier de réponses et le retour au menu quand le script se termine. Écris seulement les commandes qui chargent et démarrent l'image, et termine celles qui peuvent échouer par `|| goto failed` pour que le client revienne au menu :

```
kernel {{BASE_URL}}/wimboot
initrd {{BASE_URL}}/boot/{{CACHE_DIR}}/iso/Boot/BCD BCD
initrd {{BASE_URL}}/boot/{{CACHE_DIR}}/iso/Boot/boot.sdi boot.sdi
initrd {{BASE_URL}}/boot/{{CACHE_DIR}}/iso/sources/boot.wim boot.wim
boot || goto failed
```

Les espaces réservés sont remplacés pour chaque client :

| Espace réservé | Valeur |
|----------------|--------|
| `{{BASE_URL}}` | URL du serveur de boot, par exemple `http://192.168.1.10:8080`. Sur un réplica, c'est l'URL du primaire pour les images que le réplica n'a pas copiées |
| `{{CACHE_DIR}}` | Dossier de l'image sous `/boot/`, encodé pour URL |
| `{{FILENAME}}` | Nom du fichier ISO tel qu'il est servi sous `/isos/`, encodé pour URL |
| `{{SERVER_ADDR}}` | Adresse du serveur sans schéma ni port |
| `{{MAC}}` | Adresse MAC du client qui démarre |
| `{{SQUASHFS}}` | URL du squashfs extrait, si l'image en a un |
| `{{AUTOINSTALL_URL}}` | URL du fichier d'auto-installation rendu pour le client qui démarre |

Le même champ se définit via l'API ; une chaîne vide l'efface :

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"boot_script":"chain {{BASE_URL}}/isos/{{FILENAME}} || goto failed"}' \
  "http://localhost:8081/api/images?filename=custom.iso"
```

À savoir :

- Le script peut contenir jusqu'à 16 Kio de texte.
- Les paramètres d'auto-installation ne sont pas ajoutés automatiquement. Passe toi-même `{{AUTOINSTALL_URL}}` à l'installeur là où l'image en a besoin.
- Les labels que tu définis partagent l'espace de noms du menu. Donne-leur un préfixe distinctif ; `start`, `failed`, `local` et les noms commençant par `iso`, `group` ou `tool-` appartiennent à Bootimus.
- Utilise **Preview Menu** sur une ligne client pour voir le script exactement tel que ce client le reçoit.

## Extraction du kernel

La plupart des ISOs modernes supportent le boot HTTP direct via la commande `sanboot` d'iPXE, qui télécharge et boote l'ISO entier. Cependant, extraire le kernel et l'initrd apporte des bénéfices significatifs :

###  Avantages de l'extraction du kernel

- **Temps de boot plus rapides** : ne télécharge que kernel/initrd (~100 Mo) au lieu de l'ISO entier (1-10 Go)
- **Bande passante réduite** : critique pour les réseaux avec plusieurs clients
- **Meilleure compatibilité** : certains ISOs ne supportent pas correctement `sanboot`
- **Installation réseau** : utilise les fichiers netboot pour les installeurs Debian/Ubuntu
- **UEFI Secure Boot** : l'extraction détecte le shim signé de l'ISO, ce qui permet aux clients Secure Boot de vérifier le kernel — voir le [guide Secure Boot](secure-boot.md)

Les ISOs live basés sur casper (Ubuntu, Linux Mint et d'autres) font exception au premier point : après l'extraction, le client télécharge toujours l'ISO entier, en RAM. Voir [Mémoire requise pour les ISOs live casper](#mémoire-requise-pour-les-isos-live-casper).

### Comment extraire

**Via l'interface web** :
1. Va dans l'onglet **Images**
2. Trouve ton image ISO
3. Clique sur le bouton **« Extract »**
4. Attends que l'extraction se termine

**Via l'API** :
```bash
curl -u admin:password -X POST http://localhost:8081/api/images/extract \
  -H "Content-Type: application/json" \
  -d '{"filename": "ubuntu-24.04-live-server-amd64.iso"}'
```

### Extraction manuelle

Si l'extracteur intégré ne supporte pas ton ISO, tu peux extraire les fichiers de boot manuellement et bootimus les détectera automatiquement.

1. Crée un répertoire avec le même nom que l'ISO (sans l'extension `.iso`) :
   ```bash
   mkdir -p data/isos/my-custom-distro/
   ```

2. Place le kernel et l'initrd dans ce répertoire avec ces noms exacts :
   ```
   data/isos/
   ├── my-custom-distro.iso
   └── my-custom-distro/
       ├── vmlinuz          # kernel
       └── initrd           # initrd/initramfs
   ```

3. Clique sur **« Scan for ISOs »** dans le panneau admin (ou redémarre bootimus). L'image sera automatiquement détectée comme extraite et passée en méthode de boot kernel.

Ça marche aussi pour les ISOs dans les sous-répertoires :
```
data/isos/linux/my-custom-distro.iso
data/isos/linux/my-custom-distro/vmlinuz
data/isos/linux/my-custom-distro/initrd
```

### Ce qui est extrait

Bootimus détecte automatiquement la distribution et extrait :

- **Kernel** : `vmlinuz` (ou `linux`, `bzImage`)
- **Initrd** : `initrd`, `initrd.gz`, `initrd.lz`
- **Squashfs** (Ubuntu/Debian live) : `filesystem.squashfs`
- **Métadonnées de distribution** : type d'OS, paramètres de boot

**Emplacement des fichiers extraits** :
```
/data/isos/
├── ubuntu-24.04.iso                    # Original ISO
└── ubuntu-24.04/                       # Extracted directory
    ├── vmlinuz                         # Kernel
    ├── initrd                          # Initrd
    └── casper/
        └── filesystem.squashfs         # Squashfs filesystem
```

### Sélection automatique de la méthode de boot

Après l'extraction, Bootimus sélectionne automatiquement la méthode de boot optimale :

| Distribution | Méthode de boot | Téléchargements |
|--------------|-------------|-----------|
| Ubuntu, Linux Mint et autres ISOs live casper | Kernel/initrd avec `iso-url=` | ISO entier, en RAM (voir [Mémoire requise pour les ISOs live casper](#mémoire-requise-pour-les-isos-live-casper)) |
| Debian Live | Kernel/initrd avec `fetch=` | Squashfs uniquement |
| Ubuntu Server (netboot) | Netboot | ~50 Mo (fichiers netboot) |
| Debian Installer (netboot) | Netboot | ~30 Mo (fichiers netboot) |
| Arch Linux | HTTP boot | ~100 Mo (kernel/initrd) |
| Fedora/RHEL | HTTP boot | ~150 Mo (kernel/initrd + stage2) |

## Support netboot

Certains ISOs d'installation (Debian, Ubuntu Server) ne contiennent pas un OS complet — ils sont conçus pour télécharger des paquets pendant l'installation. Pour ceux-là, Bootimus supporte le téléchargement des fichiers netboot officiels.

Les fichiers netboot de Debian et de Kali sont téléchargés en HTTPS et comparés au fichier `SHA256SUMS` publié par la distribution. S'il est inaccessible ou si la somme diffère, rien n'est décompressé. Les outils de démarrage intégrés sont vérifiés de la même façon quand leur projet publie une somme de contrôle ; le log du serveur indique ceux qui n'ont pas pu l'être.

###  Détection du besoin de netboot

Quand tu extrais un ISO d'installeur Debian ou Ubuntu Server, Bootimus détecte qu'il nécessite le netboot :

**Indicateurs** :
- L'ISO contient un répertoire `/install/` (pas `/casper/`)
- Type installeur (pas live/desktop)
- Petite taille d'ISO (< 1 Go)

**Le panneau admin affiche** :
-  badge « Netboot Required »
- 📥 bouton « Download Netboot »

### Télécharger les fichiers netboot

**Via l'interface web** :
1. Va dans l'onglet **Images**
2. Trouve l'ISO d'installeur avec le badge « Netboot Required »
3. Clique sur le bouton **« Download Netboot »**
4. Attends le téléchargement et l'extraction

**Via l'API** :
```bash
curl -u admin:password -X POST http://localhost:8081/api/images/netboot/download \
  -H "Content-Type: application/json" \
  -d '{"filename": "debian-13.2.0-amd64-netinst.iso"}'
```

### Qu'est-ce que les fichiers netboot ?

Les fichiers netboot sont des fichiers de boot minimaux officiels fournis par les distributions :

**Netboot Debian** :
- Source : `https://deb.debian.org/debian/dists/trixie/main/installer-amd64/current/images/netboot/netboot.tar.gz`
- Taille : ~30 Mo
- Contient : `vmlinuz`, `initrd.gz`, fichiers d'installeur

**Netboot Ubuntu** :
- Source : `http://archive.ubuntu.com/ubuntu/dists/noble/main/installer-amd64/current/legacy-images/netboot/netboot.tar.gz`
- Taille : ~50 Mo
- Contient : `vmlinuz`, `initrd.gz`, fichiers d'installeur

### Fonctionnement du netboot

1. **Le client boote** : télécharge kernel/initrd netboot (~50 Mo)
2. **L'installeur démarre** : l'initrd netboot lance l'installeur réseau
3. **Téléchargement des paquets** : l'installeur télécharge les paquets depuis les mirroirs Ubuntu/Debian
4. **Installation** : OS installé directement depuis les dépôts internet

**Avantages** :
-  Toujours les derniers paquets (pas les paquets périmés de l'ISO)
-  Bande passante minimale vers le serveur PXE (pas de téléchargement d'ISO)
-  Besoins de stockage plus petits
-  Fichiers de boot officiels et signés

### Netboot installeur Debian

**ISOs supportés** :
- `debian-*-netinst.iso` — installeur réseau
- Petits ISOs d'installeur Debian avec répertoire `/install/`

**Détection** :
```
ISO structure:
├── install/
│   ├── vmlinuz
│   └── initrd.gz
```

**URL netboot** : `https://deb.debian.org/debian/dists/trixie/main/installer-amd64/current/images/netboot/netboot.tar.gz`

**Paramètres de boot** : `priority=critical ip=dhcp`

### Netboot Ubuntu Server

**ISOs supportés** :
- `ubuntu-*-live-server-*.iso` — installeur live server avec répertoire `/install/`
- Anciens installeurs Ubuntu server

**Détection** :
```
ISO structure:
├── install/
│   ├── vmlinuz
│   └── initrd.gz
```

**URL netboot** : `http://archive.ubuntu.com/ubuntu/dists/noble/main/installer-amd64/current/legacy-images/netboot/netboot.tar.gz`

**Paramètres de boot** : `ip=dhcp`

###  Important : Ubuntu Desktop vs Server

Il y a **deux types** d'ISOs Ubuntu avec des méthodes de boot différentes :

| Type | Pattern de nom d'ISO | Répertoire | Méthode de boot | Netboot ? |
|------|------------------|-----------|-------------|----------|
| **Desktop/Live** | `ubuntu-*-desktop-*.iso` | `/casper/` | casper avec `iso-url=` |  Non |
| **Server Installer** | `ubuntu-*-live-server-*.iso` (avec `/install/`) | `/install/` | Netboot |  Oui |

**Ubuntu Desktop** (`/casper/`) :
- Contient un OS live complet
- Utilise le boot casper avec `iso-url=`, qui télécharge l'ISO entier dans la RAM du client (voir [Mémoire requise pour les ISOs live casper](#mémoire-requise-pour-les-isos-live-casper))
- Pas de support netboot

**Ubuntu Server Installer** (`/install/`) :
- Installeur réseau minimal
- Nécessite les fichiers netboot
- Télécharge les paquets pendant l'installation
- Beaucoup plus efficace

## Mémoire requise pour les ISOs live casper

Ubuntu Desktop et ses variantes, l'installeur live d'Ubuntu Server, Linux Mint, Pop!_OS, elementary OS et Zorin OS démarrent tous via casper, le système de live boot d'Ubuntu. Démarrées par le réseau, ces images demandent beaucoup de mémoire sur le client, car l'ISO entier est téléchargé en RAM.

### Comment les images casper démarrent par défaut

Après l'extraction, une image casper utilise la méthode de boot **Kernel/Initrd**, et son profil de distribution fournit cette ligne de commande :

```
boot=casper initrd=initrd ds=nocloud ip=dhcp root=/dev/ram0 iso-url=http://<server>:8080/isos/<image>.iso
```

1. iPXE charge le kernel et l'initrd extraits depuis Bootimus.
2. casper, lancé depuis l'initrd, télécharge l'ISO complet avec un seul `wget` et le stocke dans le système de fichiers racine de l'initramfs, qui réside en RAM.
3. casper monte le fichier téléchargé en loop et démarre le système live à partir de celui-ci. L'ISO reste en RAM pendant toute la session live ou l'installation.

L'extraction ne réduit pas ce téléchargement : le client récupère l'ISO entier, une seule fois.

`root=/dev/ram0` est là pour ce téléchargement. Quand la ligne de commande contient un argument `root=`, le kernel crée la racine de l'initramfs en ramfs, qui n'a pas de limite de taille. Sans cet argument, il utilise tmpfs, qui s'arrête à la moitié de la RAM de la machine. Les instructions netboot d'Ubuntu passent le même argument. Elles ajoutent aussi `ramdisk_size=`, qui ne concerne que l'ancien périphérique bloc RAM disk et n'est pas nécessaire ici.

### Quelle quantité de mémoire faut-il au client

L'ISO occupe la RAM à sa taille complète pendant toute la session, à côté de l'initrd décompressé et de tout ce dont le système live ou l'installeur a besoin pour lui-même. Il n'y a pas de formule exacte, car cette dernière part dépend de la distribution et de ce que tu fais pendant la session. Comme point de départ, le client devrait disposer de la taille de l'ISO plus la mémoire que la distribution demande pour fonctionner en live.

Le cas de l'[issue #283](https://github.com/garybowers/bootimus/issues/283), un ISO Linux Mint de 3,3 Go sur une machine dotée de 8 Go de RAM, laisse environ 4 Go au système live et devrait tenir.

Si l'ISO ne tient pas, le client manque de mémoire pendant le téléchargement ou plus tard dans la session, sans forcément dire pourquoi. Donne plus de RAM au client ou à la machine virtuelle, démarre un ISO plus petit, ou utilise la [méthode de boot NFS](#quand-liso-ne-tient-pas-en-ram--la-méthode-de-boot-nfs) décrite plus bas.

### Symptôme : « No space left on device »

Le client charge le kernel et l'initrd normalement. `wget` affiche ensuite sa progression pendant qu'il télécharge l'ISO, puis s'arrête en cours de route avec :

```
No space left on device
```

Le système live ne démarre pas. Dans l'issue #283, cela s'est produit à 94 % d'un ISO de 3,3 Go sur une machine de 8 Go. Le message ne signifie pas qu'un disque est plein, ni sur le client ni sur le serveur Bootimus.

**Cause** : la ligne de commande du kernel n'a pas d'argument `root=`. La racine de l'initramfs est alors un tmpfs limité à la moitié de la RAM du client, et l'ISO avec l'initrd décompressé ne tient pas dans cette moitié. On y arrive de deux façons :

- L'image a été extraite avec une version de Bootimus comprise entre la v0.1.27 et la v0.1.82. Leurs profils casper n'avaient pas `root=/dev/ram0`. Bootimus enregistre la ligne du profil dans les **paramètres de boot** de l'image lors de l'extraction et continue d'utiliser la ligne enregistrée ; mettre à jour Bootimus ne change donc pas une image déjà extraite.
- L'image a des **paramètres de boot** personnalisés sans argument `root=`.

**Solution** : mettre `root=/dev/ram0` sur la ligne de commande de l'image. Les deux méthodes fonctionnent :

- Clique sur l'image pour ouvrir ses propriétés, règle **Boot Parameters** sur la ligne ci-dessous et clique sur **Save Properties**. Cela fonctionne avec n'importe quelle version.

  ```
  boot=casper initrd=initrd ds=nocloud ip=dhcp root=/dev/ram0 iso-url={{BASE_URL}}/isos/{{FILENAME}}
  ```

- Mets à jour Bootimus, ou seulement les profils de distribution (voir [Mettre à jour les profils](distro-profiles.md#mettre-à-jour-les-profils)), vers une version dont les profils casper contiennent `root=/dev/ram0`. Ouvre ensuite les propriétés de l'image et clique sur **Re-detect** à côté de **Boot Parameters**, ou extrais à nouveau l'image. Les deux remplacent la ligne enregistrée par la ligne actuelle du profil et suppriment les paramètres de boot personnalisés. Via l'API :

  ```bash
  curl -H "Authorization: Bearer $TOKEN" -X POST "http://localhost:8081/api/images/redetect?filename=ubuntu-24.04.4-desktop-amd64.iso"
  ```

### Quand l'ISO ne tient pas en RAM : la méthode de boot NFS

Avec la méthode de boot **NFS Mount**, le client charge toujours le kernel et l'initrd extraits de l'image en HTTP, mais casper monte ensuite le contenu extrait de l'ISO depuis le serveur NFS intégré à Bootimus au lieu de télécharger l'ISO. Les fichiers sont lus sur le serveur au moment où le système live en a besoin ; l'ISO n'est donc jamais copié dans la RAM du client. Bootimus démarre l'image avec :

```
initrd=initrd root=/dev/nfs boot=casper netboot=nfs nfsroot=<server>:/<image name>/iso,vers=3,tcp,port=2049,mountport=2049,nolock ip=dhcp
```

**Prérequis** :
- Le serveur NFS intégré est activé. Il est désactivé par défaut : démarre Bootimus avec `--nfs-enabled`, ou définis `nfs_enabled: true` dans `bootimus.yaml`.
- Les clients peuvent joindre le port NFS, `2049/tcp` sauf si tu le changes avec `--nfs-port` (`nfs_port` dans `bootimus.yaml`), en plus des ports TFTP et HTTP habituels.
- L'image est extraite. L'extraction décompresse tout le contenu de l'ISO dans `<image name>/iso/` à côté de l'ISO, et c'est ce répertoire que le client monte ; le serveur a donc besoin d'espace disque pour lui.

**Étapes** :
1. Redémarre Bootimus avec le serveur NFS activé.
2. Dans l'onglet **Images**, extrais l'image si ce n'est pas déjà fait.
3. Clique sur l'image pour ouvrir ses propriétés, règle **Boot Method** sur **NFS Mount** (dans l'interface en français, **Méthode de démarrage** et **Montage NFS**) et clique sur **Save Properties** (**Enregistrer les propriétés**).
4. Démarre le client. iPXE affiche `Using NFS root (streamed, low memory)...` quand l'image démarre de cette façon.

La méthode de boot peut aussi être définie via l'API :

```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/images/boot-method \
  -H "Content-Type: application/json" \
  -d '{"filename": "ubuntu-24.04.4-desktop-amd64.iso", "boot_method": "nfs"}'
```

**Limites** :
- La méthode de boot NFS démarre toujours avec `boot=casper` ; elle ne convient donc qu'aux images casper. Elle n'a pas été testée avec Linux Mint : essaie-la sur une machine avant de compter dessus.
- Le client lit sur le serveur tant que le système live tourne. Le serveur doit donc rester joignable pendant toute la session, pas seulement au démarrage.
- La ligne de commande ci-dessus est fixe. Les **paramètres de boot** de l'image et le fichier d'auto-installation qui lui est associé ne sont pas appliqués avec cette méthode de boot.
- Le partage est en lecture seule mais sans authentification : une fois le serveur NFS activé, tout hôte qui peut joindre le port peut lire le répertoire de stockage des ISOs.
- Elle n'est pas supportée pour les clients Secure Boot. Voir le [guide Secure Boot](secure-boot.md).

### `fetch=` concerne Debian Live, pas casper

casper n'a pas de paramètre `fetch=`. Ses sources réseau sont `url=` et `iso-url=`, qui se comportent de la même façon et téléchargent l'ISO entier comme décrit plus haut, ainsi que les montages NFS ou CIFS.

`fetch=` appartient à live-boot de Debian (`boot=live`). Les profils Debian, Kali Linux, Parrot OS et Tails l'utilisent. Quand l'extraction trouve le squashfs de l'image, ces images démarrent avec :

```
initrd=initrd boot=live priority=critical fetch={{SQUASHFS}}
```

`{{SQUASHFS}}` est remplacé par l'URL du `filesystem.squashfs` extrait (voir [Placeholders](distro-profiles.md#placeholders)) ; le client télécharge donc le squashfs plutôt que l'ISO entier.

Les versions de Bootimus antérieures à la v0.1.62 donnaient aussi une ligne `fetch=` aux profils casper. casper l'ignorait, et elle a été retirée. Si une image extraite avec une telle version affiche encore `fetch=` dans ses **paramètres de boot**, remplace-les comme décrit plus haut sous « No space left on device ».

## Distributions supportées

### Entièrement testées

| Distribution | Extraction kernel | Netboot | Notes |
|--------------|-------------------|---------|-------|
| **Arch Linux** |  Oui |  N/A | `/arch/boot/x86_64/vmlinuz-linux` |
| **Fedora Workstation** |  Oui |  N/A | `/isolinux/vmlinuz` |
| **Rocky Linux** |  Oui |  N/A | `/isolinux/vmlinuz` |
| **Debian (installeur)** |  Oui |  Oui | `/install/vmlinuz` + netboot |
| **Debian Live** |  Oui |  Non | `/live/vmlinuz` |
| **Ubuntu Desktop** |  Oui |  Non | `/casper/vmlinuz` ; ISO entier téléchargé en RAM |
| **Ubuntu Server** |  Oui |  Oui | `/install/vmlinuz` + netboot |
| **Pop!_OS** |  Oui |  Non | `/casper/vmlinuz` |
| **TrueNAS SCALE** |  Oui |  Non | 25.10.2.1 : installation et démarrage sur disque dans QEMU UEFI ; ISO complète téléchargée |
| **Proxmox VE** |  Oui |  Non | `/boot/linux26` + `/boot/initrd.img` |
| **openSUSE** |  Oui |  N/A | `/boot/x86_64/loader/linux` |
| **NixOS** |  N/A |  N/A | Sanboot |

### Patterns de détection

Bootimus détecte les distributions en scannant des patterns de fichiers spécifiques :

**Arch Linux** :
```
/arch/boot/x86_64/vmlinuz-linux
/arch/boot/x86_64/initramfs-linux.img
```

**Fedora/RHEL/Rocky** :
```
/isolinux/vmlinuz
/isolinux/initrd.img
```

**Ubuntu Desktop (casper)** :
```
/casper/vmlinuz or /casper/vmlinuz.efi
/casper/initrd or /casper/initrd.gz or /casper/initrd.lz
/casper/filesystem.squashfs
```

**Ubuntu Server Installer** :
```
/install/vmlinuz or /install.amd/vmlinuz
/install/initrd.gz or /install.amd/initrd.gz
```

**Debian Installer** :
```
/install/vmlinuz or /install.amd/vmlinuz
/install/initrd.gz or /install.amd/initrd.gz
```

**TrueNAS SCALE** :
```
/vmlinuz
/initrd.img
/live/filesystem.squashfs
/TrueNAS-SCALE.update
```

Bootimus reconnaît SCALE grâce au fichier `TrueNAS-SCALE.update` et sélectionne un profil dédié. Extraire le noyau/initrd comme d’habitude : le profil télécharge l’ISO complète et la monte sur `/cdrom` pour le programme d’installation. L’ISO reste intacte. Le programme d’installation doit inclure systemd 254 ou ultérieur.

Vérifié avec SCALE 25.10.2.1 dans QEMU en UEFI avec 8 Gio de RAM : installation sur un nouveau disque virtuel, puis démarrage depuis ce disque. L’ISO complète reste en RAM pendant l’installation. Les autres versions, le matériel physique et Secure Boot ne sont pas testés. Ce profil ne couvre pas TrueNAS CORE, basé sur FreeBSD.

Extraire à nouveau les images déjà extraites pour remplacer les anciens paramètres Debian, puis vérifier les paramètres de démarrage personnalisés.

**Proxmox VE** :
```
/boot/linux26
/boot/initrd.img
```

## Dépannage

### Échec de l'extraction

**Symptômes** : erreur « Extraction failed » dans le panneau admin

**Causes courantes** :
1. **ISO corrompu** : re-télécharge l'ISO
2. **ISO non supporté** : vérifie si la distribution est supportée
3. **Espace disque** : assure-toi d'avoir assez d'espace pour l'extraction
4. **Permissions** : vérifie les permissions de fichier sur le répertoire data

**Debugging** :
```bash
# Check extraction logs
docker logs bootimus | grep -i extract

# Verify ISO integrity
sha256sum ubuntu.iso

# Check disk space
df -h /data/isos/

# Test manual mount
sudo mount -o loop ubuntu.iso /mnt
ls /mnt/casper/
sudo umount /mnt
```

### Échec du téléchargement netboot

**Symptômes** : erreur « Netboot download failed »

**Causes courantes** :
1. **Connectivité réseau** : impossible de joindre les mirroirs Debian/Ubuntu
2. **URL modifiée** : l'URL du mirroir a pu être mise à jour
3. **Échec de l'extraction du tarball** : téléchargement corrompu

**Solutions** :
```bash
# Test mirror connectivity
curl -I https://deb.debian.org/debian/dists/trixie/main/installer-amd64/current/images/netboot/netboot.tar.gz

# Check server logs
docker logs bootimus | grep -i netboot

# Manually verify netboot URL
wget http://archive.ubuntu.com/ubuntu/dists/noble/main/installer-amd64/current/legacy-images/netboot/netboot.tar.gz
tar -tzf netboot.tar.gz | grep vmlinuz
```

### Le menu de boot affiche le mauvais type d'image

**Symptômes** : l'image affiche un badge « [kernel] » mais ne boote pas avec la méthode kernel

**Cause** : base de données et filesystem désynchronisés

**Solution** :
```bash
# Re-extract kernel/initrd
curl -u admin:password -X POST http://localhost:8081/api/images/extract \
  -H "Content-Type: application/json" \
  -d '{"filename": "ubuntu-24.04.iso"}'

# Or re-scan ISOs
curl -u admin:password -X POST http://localhost:8081/api/scan
```

### Le boot d'un ISO live s'arrête avec « No space left on device »

**Symptômes** : un ISO live Ubuntu, Linux Mint ou autre basé sur casper charge son kernel et son initrd, puis `wget` échoue en plein téléchargement de l'ISO avec « No space left on device »

**Cause** : la ligne de commande du kernel de l'image n'a pas d'argument `root=`. La racine de l'initramfs, dans laquelle casper télécharge l'ISO, est alors un tmpfs limité à la moitié de la RAM du client. Sont concernées les images extraites avec Bootimus v0.1.27 à v0.1.82, ainsi que les paramètres de boot personnalisés sans `root=`. Le message ne concerne pas l'espace disque du serveur.

**Solution** :
1. Ajoute `root=/dev/ram0` aux **paramètres de boot** de l'image, ou mets à jour Bootimus et clique sur **Re-detect** dans les propriétés de l'image pour charger la ligne actuelle du profil
2. Si le client n'a pas assez de RAM pour contenir l'ISO, passe l'image à la méthode de boot **NFS Mount**

Voir [Mémoire requise pour les ISOs live casper](#mémoire-requise-pour-les-isos-live-casper) pour les détails.

### Netboot requis mais pas de bouton de téléchargement

**Symptômes** : l'image affiche « Netboot Required » mais pas de bouton de téléchargement

**Cause** : URL netboot non configurée ou détection échouée

**Solution** :
```bash
# Check image details
curl -u admin:password http://localhost:8081/api/images | jq '.data[] | select(.filename=="debian-13.2.0-amd64-netinst.iso")'

# Verify netboot_required and netboot_url fields
# If netboot_url is empty, the ISO detection may have failed

# Try re-extracting
curl -u admin:password -X POST http://localhost:8081/api/images/extract \
  -H "Content-Type: application/json" \
  -d '{"filename": "debian-13.2.0-amd64-netinst.iso"}'
```

## Étapes suivantes

-  Voir le [Guide de la console d'administration](admin.md) pour gérer les images
-  Lis le [Guide de déploiement](deployment.md) pour la configuration du stockage
-  Configure le [Serveur DHCP](dhcp.md) pour le boot PXE
-  Configure la [Gestion des clients](clients.md) pour le contrôle d'accès
