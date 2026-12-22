# Appliance Bootimus

Une image Alpine Linux prête à l'emploi qui démarre directement sur un serveur Bootimus fonctionnel. Écris-la sur une clé USB ou attache-la à une machine virtuelle, connecte-la au réseau sur lequel se trouvent tes clients, et ils pourront booter en PXE dessus sans aucune modification de ton serveur DHCP.

## Ce qu'il y a dedans

- **Alpine Linux 3.24** avec le noyau `linux-lts` et le firmware des cartes réseau filaires Realtek et Broadcom courantes
- **Bootimus** avec sa base de données SQLite intégrée, proxyDHCP et le serveur SMB Windows activés
- **Outils d'exécution utilisés par Bootimus** : `smbd` (Samba) pour les installations Windows, `wimlib-imagex` pour le patch de `boot.wim` et l'injection de pilotes, `bsdtar` comme solution de repli pour l'extraction des ISOs, `7z` pour les archives de pilotes et `ipmitool` pour le serial-over-LAN des BMC
- **Serveur OpenSSH** pour l'administration à distance par clé
- **Redimensionnement au premier boot** : la partition root et le système de fichiers s'étendent pour occuper tout le disque sur lequel se trouve l'image

## Télécharger une image précompilée

Chaque [release GitHub](https://github.com/garybowers/bootimus/releases) contient des images de l'appliance pour amd64 et arm64. Choisis le fichier selon la façon dont tu vas l'exécuter :

| Fichier | À utiliser pour |
| --- | --- |
| `bootimus-appliance-<version>-<arch>.img.xz` | L'écriture sur une clé USB ou un disque physique (image brute compressée) |
| `bootimus-appliance-<version>-<arch>.qcow2` | Proxmox VE, KVM/libvirt et les autres hyperviseurs basés sur QEMU |
| `bootimus-appliance-<version>-<arch>.vmdk` | VMware Workstation, VMware Fusion et VirtualBox |

Le fichier `SHA256SUMS` de la release couvre aussi les images de l'appliance : `sha256sum -c --ignore-missing SHA256SUMS`.

| Architecture | Firmware |
| --- | --- |
| amd64 | BIOS legacy et UEFI |
| arm64 | UEFI uniquement |

Le chargeur de démarrage de l'appliance elle-même n'est pas signé, donc désactive Secure Boot sur la machine ou la machine virtuelle qui exécute l'appliance. Cela ne concerne que l'appliance elle-même : les clients qu'elle démarre par le réseau peuvent toujours utiliser Secure Boot via le set de bootloaders `secureboot-official` (voir le [guide Secure Boot](secure-boot.md)).

Chaque image fait 2 Gio. Elle a besoin d'au moins 1 Gio de RAM ; 2 Gio sont plus confortables pour extraire de gros ISOs.

## Écrire sur une clé USB

Utilise une clé d'au moins 4 Go. Tout son contenu est effacé, et au premier boot l'appliance prend toute la clé pour le stockage des ISOs.

[balenaEtcher](https://etcher.balena.io) écrit directement le `.img.xz`. Rufus et d'autres outils peuvent nécessiter d'extraire d'abord le `.img` (7-Zip sous Windows, `xz -d` sous Linux et macOS).

Avec `dd` sous Linux, **vérifie soigneusement le périphérique cible** ; `dd` écrase sans demander :

```bash
lsblk
xz -dc bootimus-appliance-<version>-amd64.img.xz | sudo dd of=/dev/sdX bs=4M conv=fsync status=progress
```

Démarre la machine cible sur la clé via son menu de démarrage ponctuel, ou remonte l'USB dans son ordre de démarrage. Désactive d'abord Secure Boot.

## Exécuter en machine virtuelle

L'adaptateur réseau de la machine virtuelle doit être **en mode pont** (bridged) sur le réseau utilisé par tes clients PXE. Les réseaux NAT et host-only ne transportent pas les broadcasts DHCP auxquels répond proxyDHCP.

Agrandis le disque virtuel avant le premier boot (ou à tout moment par la suite) pour faire de la place aux ISOs. L'appliance étend son système de fichiers root dans le nouvel espace au boot suivant.

### Proxmox VE

Copie le `.qcow2` sur l'hôte Proxmox, puis :

```bash
qm create 9000 --name bootimus --memory 2048 --cores 2 --ostype l26 \
  --net0 virtio,bridge=vmbr0 --scsihw virtio-scsi-pci --serial0 socket
qm disk import 9000 bootimus-appliance-<version>-amd64.qcow2 local-lvm
qm set 9000 --scsi0 local-lvm:vm-9000-disk-0 --boot order=scsi0
qm disk resize 9000 scsi0 64G
qm start 9000
```

Remplace `9000`, `vmbr0` et `local-lvm` par un ID de VM libre, ton bridge LAN et ton stockage. Le firmware SeaBIOS par défaut fonctionne. Pour UEFI, ajoute `--bios ovmf` à `qm create` et lance `qm set 9000 --efidisk0 local-lvm:1,efitype=4m,pre-enrolled-keys=0` après la ligne `qm disk import`, ce qui laisse Secure Boot désactivé. Comme le disque EFI n'est ajouté qu'après l'import, l'image importée reste `vm-9000-disk-0`, le nom attendu par la commande suivante. La bannière de console apparaît sur la console VGA et sur la console série (`qm terminal 9000`).

### KVM avec libvirt

```bash
sudo cp bootimus-appliance-<version>-amd64.qcow2 /var/lib/libvirt/images/bootimus.qcow2
sudo qemu-img resize /var/lib/libvirt/images/bootimus.qcow2 64G
sudo virt-install --name bootimus --memory 2048 --vcpus 2 --osinfo linux2022 --import \
  --disk /var/lib/libvirt/images/bootimus.qcow2,bus=virtio \
  --network bridge=br0,model=virtio \
  --graphics none --console pty,target_type=serial
```

`br0` doit être un bridge de l'hôte sur le réseau PXE. Ajoute `--boot uefi` pour démarrer avec OVMF au lieu de SeaBIOS.

### VMware Workstation et Fusion

Le `.vmdk` est un disque sparse monolithique que VMware attache tel quel.

1. Crée une nouvelle machine virtuelle avec l'assistant personnalisé et choisis d'installer le système d'exploitation plus tard.
2. Système d'exploitation invité : **Linux**, version **Other Linux 6.x kernel 64-bit** (ou l'entrée Linux 64 bits la plus proche).
3. À l'étape du disque, choisis **Use an existing virtual disk** et sélectionne le `.vmdk`. Conserve le format existant si VMware propose de le convertir.
4. Règle l'adaptateur réseau sur **Bridged**.
5. Avant le premier boot, agrandis le disque sous **Virtual Machine Settings → Hard Disk → Expand**.

Les firmwares BIOS et UEFI fonctionnent tous deux pour amd64. L'image arm64 est UEFI uniquement.

### VirtualBox

1. Crée une nouvelle machine virtuelle de type **Linux**, version **Other Linux (64-bit)**, sans disque dur.
2. Sous **Settings → Storage**, ajoute le `.vmdk` au contrôleur SATA.
3. Sous **Settings → Network**, connecte l'adaptateur 1 à **Bridged Adapter**.
4. Coche éventuellement **Settings → System → Enable EFI** ; les deux types de firmware fonctionnent.

VirtualBox ne peut pas redimensionner les disques VMDK. Pour donner plus d'espace à l'appliance, clone le disque en VDI et redimensionne plutôt celui-ci :

```bash
VBoxManage clonemedium disk bootimus-appliance-<version>-amd64.vmdk bootimus.vdi --format VDI
VBoxManage modifymedium disk bootimus.vdi --resize 65536
```

Attache ensuite `bootimus.vdi` à la place du `.vmdk`.

## Premier boot

1. GRUB attend trois secondes, puis démarre Alpine. Les messages de démarrage s'affichent à la fois à l'écran et sur le premier port série.
2. Alpine monte `eth0` en DHCP.
3. Le service `bootimus-firstboot` étend la partition root et le système de fichiers dans tout l'espace inutilisé du disque.
4. Bootimus démarre. À son premier démarrage, il crée l'utilisateur `admin` avec un mot de passe aléatoire ; l'appliance enregistre ce mot de passe dans `/var/lib/bootimus/admin-password.txt` (lisible par root uniquement).
5. La console affiche une bannière comme celle-ci, à l'écran et sur la console série :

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

6. Ouvre l'UI admin depuis une autre machine du réseau et connecte-toi en tant que `admin` avec ce mot de passe. Change-le avec **Reset Password** sur la page **Users**.
7. Upload ou scanne des ISOs. Ils sont stockés sous `/var/lib/bootimus/isos` et servis immédiatement aux clients PXE.

La bannière est régénérée à chaque boot et réaffichée après chaque connexion en console ou en SSH (lance `bootimus-info` pour l'afficher à tout moment). La ligne du mot de passe apparaît tant que `admin-password.txt` existe. Une fois le mot de passe conservé en lieu sûr, lance `bootimus-info --forget-password`, qui supprime le fichier et retire aussitôt la ligne de la bannière de console. Si tu supprimes le fichier à la main, la ligne reste sur l'écran d'avant connexion jusqu'au prochain boot ou redémarrage du service. Le mot de passe généré figure aussi dans `/var/log/bootimus.log`, lisible par root uniquement ; change-le donc après ta première connexion. Si tu le perds, réinitialise-le depuis la console avec `bootimus user set-password admin`.

## Se connecter à l'appliance

- **Console** : connecte-toi en tant que `root`. Il n'y a pas de mot de passe sur la console locale (écran ou port série) tant que tu n'en as pas défini un avec `passwd`. Toute personne ayant un accès physique ou un accès à la console de l'hyperviseur a donc les droits root, comme avec la plupart des appliances.
- **SSH** : `sshd` tourne sur le port 22 et n'accepte que l'authentification par clé pour root. Ajoute d'abord ta clé publique à `/root/.ssh/authorized_keys` depuis la console.

Les shells de connexion chargent `/etc/conf.d/bootimus`, donc les commandes CLI de Bootimus comme `bootimus user list` ou `bootimus user set-password admin` fonctionnent avec la base de données de l'appliance sans options supplémentaires.

## Partitionnement du disque et redimensionnement

L'image utilise une table de partitions GPT :

| Partition | Taille | Contenu |
| --- | --- | --- |
| 1 | 1 Mio | Partition de démarrage BIOS (GRUB pour le BIOS legacy) |
| 2 | 256 Mio | Partition système EFI, FAT32, étiquette `BOOTIMUS`, montée sur `/boot/efi` |
| 3 | Reste du disque | Système de fichiers root ext4, étiquette `bootimus` : Alpine plus `/var/lib/bootimus` |

À chaque boot, `bootimus-firstboot` vérifie s'il y a de l'espace inutilisé après la partition 3. Si c'est le cas, il lance `growpart`, qui déplace aussi l'en-tête GPT de secours à la nouvelle fin du disque, puis agrandit à chaud le système de fichiers ext4 avec `resize2fs`. Cela couvre les deux cas :

- **Clé USB ou disque plus grand que l'image** : tout le périphérique est utilisé dès le premier boot.
- **Disque virtuel agrandi plus tard** : éteins la machine, agrandis le disque dans l'hyperviseur et redémarre. Si l'hyperviseur peut agrandir le disque pendant que la VM tourne, lance plutôt `rc-service bootimus-firstboot restart` au lieu de redémarrer.

Le journal de la console affiche la taille obtenue (`Root filesystem size: ... MiB`), et la ligne **Storage** de la bannière indique l'espace libre.

## Réseau

`/etc/network/interfaces` configure le DHCP sur `eth0`. Pour une adresse statique, remplace la section `dhcp` :

```
auto eth0
iface eth0 inet static
    address 192.168.1.10/24
    gateway 192.168.1.1
```

et indique ton serveur DNS dans `/etc/resolv.conf`. Applique la configuration avec `rc-service networking restart && rc-service bootimus restart`.

Au démarrage, l'appliance indique à Bootimus quelle adresse annoncer aux clients PXE : l'adresse IPv4 de l'interface qui porte la route par défaut, ou celle de la première interface ayant une adresse s'il n'y a pas de route par défaut. Définis `BOOTIMUS_SERVER_ADDR` ou `BOOTIMUS_BIND_INTERFACE` dans `/etc/conf.d/bootimus` pour la choisir toi-même sur les machines qui ont plus d'un réseau. Si l'appliance n'a pas d'adresse IPv4 au démarrage de Bootimus, par exemple parce que le câble a été branché tard ou que le serveur DHCP a tardé à répondre, Bootimus redémarre de lui-même dès qu'une adresse apparaît.

## Paramètres

`/etc/conf.d/bootimus` contient les paramètres de Bootimus sous forme de variables d'environnement. Chacune correspond à une option de `bootimus serve` (lance `bootimus serve --help` pour la liste complète) :

| Variable | Valeur par défaut de l'appliance | Rôle |
| --- | --- | --- |
| `BOOTIMUS_DATA_DIR` | `/var/lib/bootimus` | ISOs, fichiers de boot, base de données SQLite, état de Samba |
| `BOOTIMUS_PROXY_DHCP_ENABLED` | `true` | Répondre aux requêtes PXE à côté de ton serveur DHCP existant |
| `BOOTIMUS_WINDOWS_SMB_ENABLED` | `true` | Exécuter `smbd` pour les installations Windows sans surveillance |
| `BOOTIMUS_HTTP_PORT` | `8080` | Port HTTP PXE |
| `BOOTIMUS_ADMIN_PORT` | `8081` | Port de l'UI admin |
| `BOOTIMUS_TFTP_PORT` | `69` | Port TFTP |
| `BOOTIMUS_SERVER_ADDR` | détectée | Adresse annoncée aux clients PXE |
| `BOOTIMUS_BIND_INTERFACE` | non définie | Lier tous les listeners à une seule interface |
| `BOOTIMUS_ADMIN_TLS_ENABLED` | non définie | Servir l'UI admin en HTTPS avec un certificat auto-signé |

Applique les modifications avec `rc-service bootimus restart`. Le service tourne sous `supervise-daemon`, qui redémarre Bootimus s'il s'arrête, et journalise dans `/var/log/bootimus.log` (déplacé vers `bootimus.log.1` au démarrage du service lorsque le journal dépasse 10 Mio).

## Installations Windows via SMB

Bootimus démarre et gère son propre `smbd` ; il n'y a ni service Samba séparé ni `/etc/samba/smb.conf` à modifier. Bootimus écrit sa configuration dans `/var/lib/bootimus/smb/smb.conf` et ajoute un partage invité en lecture seule pour chaque image Windows que tu prépares avec **Patch SMB** dans les propriétés de l'image sur la page **Images**. Les clients Windows se connectent toujours sur le port 445. Voir [Images](images.md) et [Installation automatique](auto-install.md) pour le workflow Windows.

## Limitations

- **Réseau filaire uniquement.** Aucun firmware Wi-Fi n'est inclus, et le PXE en Wi-Fi n'est de toute façon pas praticable.
- **Coexistence proxyDHCP.** Si quelque chose d'autre sur le réseau annonce déjà des fichiers de boot PXE (dnsmasq, un serveur Windows WDS, un autre Bootimus), deux proxies vont se faire concurrence. Définis `BOOTIMUS_PROXY_DHCP_ENABLED=false` ou désactive l'autre.
- **L'appliance est stateful.** Les ISOs, les clients, les paramètres et la base de données résident sur le disque de l'appliance. Utilise régulièrement **Download Backup** dans Settings, surtout si elle tourne sur une clé USB.
- **Mise à jour.** Une nouvelle release ne met pas à jour une appliance existante sur place. Soit tu copies le nouveau binaire `bootimus-linux-<arch>` de la release par-dessus `/usr/local/bin/bootimus` et tu lances `rc-service bootimus restart`, soit tu démarres une image neuve et tu restaures une sauvegarde. `apk upgrade` met à jour les paquets Alpine ; les mises à jour du noyau continuent de fonctionner car GRUB charge toujours `/boot/vmlinuz-lts` et `/boot/initramfs-lts`.

## Construire l'image toi-même

Prérequis sur l'hôte de build :

- Linux avec Docker capable d'exécuter des conteneurs `--privileged` et des périphériques loop
- Go (la version indiquée dans `go.mod`) pour compiler Bootimus
- Environ 4 Go d'espace disque libre

```bash
make appliance          # the host's architecture
make appliance-amd64
make appliance-arm64
```

Chaque build laisse trois fichiers dans `appliance/build/` :

- `bootimus-appliance-<version>-<arch>.img` (image disque brute)
- `bootimus-appliance-<version>-<arch>.qcow2` (qcow2 compressé)
- `bootimus-appliance-<version>-<arch>.vmdk` (VMDK sparse monolithique)

Le build tourne dans un conteneur `alpine` privilégié. Il installe les paquets depuis le miroir Alpine en HTTPS et les vérifie avec les clés de signature Alpine ; l'hôte n'a besoin que de Docker. Construire pour l'autre architecture nécessite `qemu-user-static` et `binfmt_misc` sur l'hôte, sinon construis sur une machine native. Si `bootimus-linux-<arch>` existe déjà à la racine du dépôt (issu de `make binaries`), le build le réutilise au lieu de compiler.

Paramètres de `appliance/build.sh`, passés en variables d'environnement :

| Variable | Défaut | Rôle |
| --- | --- | --- |
| `IMAGE_SIZE_BYTES` | `2147483648` (2 Gio) | Taille de l'image ; au moins 1 Gio. L'appliance s'étend de toute façon pour occuper son disque, donc il est rarement nécessaire de la modifier. |
| `ALPINE_BRANCH` | `v3.24` | Branche de release Alpine |
| `ALPINE_MIRROR` | `https://dl-cdn.alpinelinux.org/alpine` | Miroir Alpine ; doit être en `https://` |
| `VERSION` | contenu de `VERSION` | Version intégrée dans le binaire et les noms de fichiers |

Pour essayer une image amd64 dans QEMU, lance `make test-appliance` (UEFI ; ajoute `APPLIANCE_FIRMWARE=bios` pour SeaBIOS). Elle démarre sur un disque copy-on-write de 16 Gio pour laisser l'image construite intacte, et redirige l'UI admin vers `http://localhost:18081`. `make test-appliance-boot` lance la vérification headless que la CI exécute à chaque modification de l'appliance : elle démarre l'image brute en UEFI et le qcow2 en BIOS, chacun deux fois : d'abord sur un disque de 8 Gio, puis à nouveau après avoir agrandi ce disque à 12 Gio. À chaque démarrage, elle se connecte avec le mot de passe de la bannière de console et vérifie que le système de fichiers root s'est bien étendu. La CI construit aussi l'image arm64 et la démarre de la même façon en UEFI.

## Personnaliser

- **`appliance/mkimage.sh`** s'exécute dans le conteneur de build : partitionnement, liste des paquets Alpine, GRUB et conversion en qcow2 et VMDK. Ajoute des paquets à la liste `apk add` ici.
- **`appliance/setup.sh`** s'exécute dans le nouveau système de fichiers root : services, console série, nom d'hôte.
- **`appliance/overlay/`** est copié tel quel dans le système de fichiers root :
  - `etc/conf.d/bootimus` : paramètres de Bootimus
  - `etc/init.d/bootimus`, `etc/init.d/bootimus-firstboot` : les services OpenRC
  - `etc/network/interfaces` : configuration réseau
  - `etc/profile.d/bootimus-motd.sh` et `usr/local/bin/bootimus-info` : la bannière de connexion et de console

Relance `make appliance` après chaque modification.
