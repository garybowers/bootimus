# Kubernetes

Bootimus peut démarrer des machines par le réseau dans un système d'exploitation conçu pour Kubernetes. Il y a deux façons de s'en servir, toutes deux sur la page **Kubernetes** :

- **Sidero Omni** : colle le lien PXE que te donne Omni et choisis des machines. Elles rejoignent Omni toutes seules, et Omni fait le reste.
- **Tes propres clusters** : envoie les configurations de machine que tu as créées pour Talos Linux ou Flatcar Container Linux, et Bootimus donne la bonne à chaque machine.

Bootimus ne fait que démarrer les machines. Il ne crée, ne met à jour et ne surveille aucun cluster.

## Images de nœud

Une **image de nœud** contient le noyau et l'initramfs que les machines démarrent. Bootimus en garde sa propre copie : les machines peuvent donc démarrer même quand la source est hors ligne.

**Add Node Image** propose deux façons d'en ajouter une :

| Onglet | Pour | Ce que tu saisis |
|--------|------|------------------|
| **PXE link** | Omni, ou toute image Talos d'une Image Factory | Le lien. Bootimus y lit la version, le type de processeur et la factory, puis lance le téléchargement |
| **Other image** | Les clusters avec tes propres configurations | Le fournisseur (Talos ou Flatcar), une version, et un ID de schematic ou un canal de publication. Clique ensuite sur **Download** |

Les téléchargements se font en arrière-plan : tu peux quitter la page, la barre de titre montre leur avancement. La colonne **State** indique si une image se télécharge, est prête ou a échoué, et pourquoi.

Les liens fonctionnent pour les machines Intel et AMD 64 bits (amd64) et pour les machines ARM (arm64), y compris avec une factory que tu héberges toi-même. Les images ajoutées sous **Other image** sont pour amd64.

## Démarrer des machines dans Sidero Omni

> **Pas encore testé avec un vrai compte Omni.** Dans des machines virtuelles, en BIOS et en UEFI, une vraie image Talos v1.15.0 a démarré et s'est connectée à un Omni factice. Si tu utilises Omni, [dis-nous comment ça s'est passé](https://github.com/garybowers/bootimus/issues).

### Avant de commencer

- Les machines doivent pouvoir joindre Omni, en général par Internet. L'image vient de Bootimus, mais l'enregistrement ne fonctionne pas hors ligne.
- Désactive Secure Boot sur les machines. Les images Secure Boot ne sont pas encore prises en charge, et Bootimus refuse leurs liens.
- Les machines doivent [démarrer par le réseau depuis Bootimus](dhcp.md).

### Étapes

1. Dans Omni, choisis **Download Installation Media**, puis la version de Talos, bare metal et le type de processeur de tes machines. Copie le lien nommé **PXE boot (iPXE script)**. Il ressemble à `https://pxe.factory.talos.dev/pxe/<id>/v1.15.0/metal-amd64`.
2. Dans Bootimus, ouvre **Kubernetes**, clique sur **Add Node Image** et colle le lien. Si la factory doit d'abord construire l'image, la lecture du lien peut prendre jusqu'à 2 minutes. L'image pèse environ 115 Mo.
3. Quand son état est **Ready**, clique sur **Boot Machines**. Coche des machines que Bootimus connaît, ou saisis les adresses MAC d'autres machines. Tu peux réveiller les machines éteintes avec Wake-on-LAN.
4. Démarre les machines depuis le réseau, ou redémarre-les. Elles s'enregistrent auprès d'Omni et y apparaissent.
5. Dans Omni, ajoute-les à un cluster. Omni installe Talos sur leurs disques et les redémarre.

Si l'état n'indique pas **Joins by itself: join token included**, le lien ne vient pas d'Omni. Tu peux tout de même utiliser cette image dans un cluster à toi.

Seules les machines que tu choisis démarrent dans Omni. Bootimus refuse une machine qui fait partie d'un cluster ici, qui est désactivée, ou dont une installation sans surveillance ou une tâche d'imagerie disque est en attente ou en cours, et affiche la raison à côté. Une image que tu avais prévue pour le prochain démarrage d'une machine choisie est abandonnée.

### Ce que signifient les états

**Omni Machines** liste les machines que tu as choisies :

| État | Signification |
|------|---------------|
| **Waiting for network boot** | La machine reçoit l'image à son prochain démarrage réseau |
| **Not started in time** | Elle n'a pas démarré dans les 24 heures et reçoit donc de nouveau le menu de démarrage normal. Clique sur **Boot into Omni Again** |
| **Booted into Omni** | Bootimus a envoyé toute l'image. Cherche la machine dans Omni |
| **Installed** | La machine a redémarré depuis le réseau entre-temps. Le menu de démarrage lance maintenant d'abord son propre disque |

Bootimus ne communique pas avec Omni : ces états montrent seulement ce que Bootimus a vu lui-même.

- **Boot into Omni Again** recommence la première étape au prochain démarrage réseau. C'est Omni qui décide de ce qui arrive au disque.
- **Mark Installed** fait démarrer la machine depuis son propre disque sans attendre un autre démarrage réseau. Bootimus ne lui donne alors plus l'image.
- **Remove** cesse de démarrer la machine dans Omni. À son prochain démarrage réseau, elle reçoit le menu de démarrage normal, ou l'image que tu as prévue pour elle. Bootimus n'y lance aucune installation ni tâche d'imagerie d'un profil de déploiement. Une machine déjà enregistrée reste dans Omni jusqu'à ce que tu l'y supprimes.

### Avec un mot de passe du menu de démarrage

Les machines choisies et les nœuds de tes propres clusters démarrent leur image même quand le [menu de démarrage est verrouillé](../en/boot-passwords.md). Une fois Talos installé, elles reçoivent le menu verrouillé lors d'un démarrage réseau, comme toute autre machine. Pour qu'elles passent à leur propre disque sans personne sur place, active **Default to local disk on the locked menu** et règle un délai, ou fais du disque le premier périphérique de démarrage.

### Si une machine redémarre trop tôt

Une machine qui redémarre avant qu'Omni ait installé Talos n'a rien à démarrer sur son disque.

- **UEFI** : Bootimus ne peut pas savoir que le disque est vide. Clique sur **Boot into Omni Again**, puis redémarre la machine.
- **BIOS** : la machine retourne toute seule dans Omni, jusqu'à 24 heures après que tu l'as choisie.

### Passer à une version plus récente

Clique sur **Update** à côté de l'image et colle un nouveau lien. Les machines continuent à démarrer l'ancienne copie jusqu'à ce que la nouvelle soit complète, puis les anciens fichiers sont supprimés. Le nouveau lien doit concerner le même type de processeur et, pour une image qui rejoint Omni, venir lui aussi d'Omni.

Cela change ce que les machines démarrent depuis le réseau. Pour les machines déjà installées, fais la mise à jour dans Omni.

### Garder le lien secret

**Toute personne qui a le lien peut ajouter des machines à ton compte Omni.** Traite-le comme un mot de passe.

- Bootimus indique qu'un jeton d'adhésion est présent, mais n'affiche jamais le jeton, le lien ni l'ID de schematic d'une image qui rejoint toute seule. Ils n'apparaissent pas non plus dans les logs, le journal d'audit et les webhooks.
- Sous **Other image**, tu saisis toi-même l'ID de schematic. Tant que le téléchargement n'a pas montré que l'image ne contient pas de réglages d'adhésion, seuls les administrateurs voient cet ID. Si elle en contient, plus personne ne le voit ensuite. Pour les images d'Omni, utilise donc le lien.
- Le jeton d'adhésion est stocké dans la base de données de Bootimus, car les machines en ont besoin pour démarrer. Garde la base et ses sauvegardes privées.
- Un identifiant contenu dans le lien, comme en utilisent certaines factories privées, sert uniquement au téléchargement et n'est jamais enregistré. Si tu réessaies plus tard, Bootimus peut te demander de coller à nouveau le lien.
- Seules les machines choisies reçoivent le script de démarrage et l'image. Comme avec tout serveur PXE, un appareil de ton réseau qui copie l'adresse MAC d'une telle machine pourrait aussi les obtenir, et avec eux le jeton d'adhésion. C'est possible jusqu'à 24 heures après que tu as choisi la machine, même si Talos est déjà installé. Clique sur **Mark Installed** une fois l'installation faite : Bootimus cesse aussitôt de les donner.

Si un lien fuite, remplace le jeton d'adhésion dans Omni, puis mets l'image à jour avec un nouveau lien.

### Pas encore pris en charge

- Les images Secure Boot.
- L'API d'Omni. Bootimus ne peut pas lister tes images Omni ni montrer l'état d'une machine dans Omni.
- Choisir des machines par des règles d'enrôlement, et les commandes en ligne de commande.

## Tes propres clusters

Ici, tu crées toi-même les configurations de machine, par exemple avec `talosctl gen config`, et Bootimus les donne aux machines.

1. Ajoute une image de nœud et télécharge-la.
2. Sous **Clusters**, clique sur **Add Cluster**. Choisis l'image de nœud et, si tu veux, un disque d'installation par défaut et des paramètres noyau supplémentaires.
3. Clique sur **Configure** et colle ou envoie les configurations control plane et worker : configurations de machine Talos (YAML) ou Ignition (JSON) pour Flatcar. **Load template** te donne une trame à remplir.
4. Sous **Cluster Nodes**, choisis le cluster et clique sur **Add Node**. Saisis l'adresse MAC et le rôle. Le disque d'installation et le patch de configuration sont facultatifs.
5. Démarre la machine depuis le réseau dans les 24 heures. Elle démarre l'image et récupère sa configuration auprès de Bootimus.

À son prochain démarrage réseau, la machine est considérée comme installée, et le menu de démarrage lance alors d'abord son propre disque. **Reinstall** la redémarre dans l'image avec sa configuration.

Ces placeholders sont remplis pour chaque machine, dans les configurations et dans le patch :

| Placeholder | Valeur |
|-------------|--------|
| `{{MAC}}` | Adresse MAC |
| `{{HOSTNAME}}` | Le nom du client, ou `node-` et les six derniers caractères de l'adresse MAC |
| `{{INSTALL_DISK}}` | Le disque d'installation du nœud, ou celui par défaut du cluster |
| `{{CLUSTER_NAME}}` | Nom du cluster |
| `{{SERVER_ADDR}}` | Adresse de Bootimus |

Pour Talos, Bootimus définit aussi le nom d'hôte et le disque d'installation dans la configuration. Le patch est du YAML fusionné par-dessus le résultat.

Une configuration n'est donnée qu'à une machine que tu as ajoutée, avec une clé aléatoire valable 24 heures. Si Bootimus a un inventaire matériel de la machine, son UUID doit aussi correspondre. Les configurations contiennent les secrets de ton cluster et sont envoyées en HTTP non chiffré : garde le réseau de démarrage privé.

Une machine fait partie d'un cluster ici ou démarre dans Omni, jamais les deux. Retire-la de l'un avant de l'ajouter à l'autre.

## Webhooks

Les deux façons envoient les mêmes événements webhook, à activer sous **Settings → Webhook** : `node.approved` quand tu choisis une machine, `node.install_started` quand elle a chargé l'image ou sa configuration, et `node.install_completed` à son prochain démarrage réseau.

## Plusieurs sites

Les images de nœud, les clusters et les nœuds ne sont pas copiés vers les [réplicas](multi-site.md). Démarre ces machines depuis le primaire.

## API

| Méthode | Endpoint | Description |
|---------|----------|-------------|
| `GET` | `/api/node-images` | Lister les images de nœud. L'ID de schematic est omis pour les images qui rejoignent toutes seules |
| `POST` | `/api/node-images/import` | Ajouter une image depuis un lien : `{url, name}`, ou en mettre une à jour : `{url, id}`. Lance le téléchargement |
| `POST` | `/api/node-images` | Ajouter une image par version : `{name, provider, version, image_ref}` |
| `POST` | `/api/node-images/download?id=<id>` | Télécharger une image en arrière-plan |
| `DELETE` | `/api/node-images/delete?id=<id>` | Supprimer une image et ses fichiers. Refusé tant qu'un cluster l'utilise ou qu'une machine attend de la démarrer |
| `GET` | `/api/node-images/nodes?id=<id>` | Machines qui démarrent dans une image qui rejoint toute seule ; sans `id`, toutes |
| `POST` | `/api/node-images/nodes/assign` | Choisir des machines : `{node_image_id, macs, reboot}`. Répond avec un résultat par machine |
| `GET` / `POST` | `/api/clusters` | Lister ou ajouter des clusters |
| `PUT` / `DELETE` | `/api/clusters/update?id=<id>`, `/api/clusters/delete?id=<id>` | Modifier ou supprimer un cluster |
| `GET` / `POST` | `/api/clusters/config?id=<id>` | Quelles configurations un cluster possède, ou les enregistrer : `{control_plane_config, worker_config}` |
| `GET` | `/api/clusters/nodes?id=<id>` | Nœuds d'un cluster |
| `POST` | `/api/clusters/nodes/assign` | Ajouter un nœud : `{mac, cluster_id, role, install_disk, config_patch, reboot}` |
| `POST` | `/api/clusters/nodes/reinstall`, `/mark-installed`, `/unassign` | Redémarrer une machine dans son image, la marquer comme installée ou la retirer : `{mac}`. Aussi pour les machines Omni |
