# Réplicas de paquetes

Bootimus puede guardar copias locales de repositorios de paquetes de Linux y decidir cuándo llegan sus actualizaciones a tus equipos. Funciona con repositorios **pacman** (Arch Linux), **apt** (Debian, Ubuntu) y **rpm** (Fedora, RHEL, openSUSE). Incluye ajustes listos para Arch, Debian, Ubuntu y Fedora, y puedes añadir cualquier otro repositorio en uno de esos formatos.

Nada se sincroniza solo. Una réplica solo descarga cuando inicias una sincronización, salvo que le pongas una programación.

## Cómo funciona

- Una **sincronización** copia los paquetes nuevos del origen y crea una **instantánea**: el estado exacto del repositorio en ese momento. Si no ha cambiado nada, no se crea ninguna.
- Un **canal** es lo que usan los equipos. Cada canal usa una instantánea, y sus equipos solo ven los paquetes que contiene.
- **Publicar** una instantánea (Promote) mueve un canal a ella. Así se entregan las actualizaciones.

Las réplicas nuevas tienen dos canales:

| Canal | Comportamiento |
|-------|----------------|
| `testing` | Pasa a cada instantánea nueva tras una sincronización |
| `stable` | Está vacío hasta que publicas una instantánea, y solo cambia cuando vuelves a publicar |

Puedes adaptar este esquema: añade y elimina canales, y elige si cada uno sigue las instantáneas nuevas.

Los paquetes que comparten varias instantáneas se guardan una sola vez, así que cada instantánea adicional solo ocupa lo que ha cambiado.

## Inicio rápido

1. Abre **Package Mirrors** y haz clic en **Add Mirror**.
2. Elige una distribución. Todos los ajustes se pueden cambiar.
3. Haz clic en **Check Size** para ver cuánto se descargaría y luego en **Save**.
4. Haz clic en **Sync Now**. Puedes detener una sincronización en cualquier momento; la siguiente continúa donde se quedó.
5. Haz clic en **Promote** junto a `stable`. Es fácil pasar por alto este paso: hasta entonces `stable` está vacío y los equipos que lo usan reciben un error «no encontrado» (404). La página te indica qué canales siguen vacíos.
6. Haz clic en **Machine Setup** en un canal y copia los ajustes a tus equipos.

Lo mismo desde la línea de comandos:

```bash
bootimus mirror presets
bootimus mirror add arch --preset arch
bootimus mirror plan arch
bootimus mirror sync arch
bootimus mirror promote arch stable
bootimus mirror client-config arch stable
```

Los comandos usan la misma configuración que el servidor (`--data-dir`, `--config` o variables de entorno) y se pueden ejecutar mientras está en marcha.

## Retener actualizaciones

```bash
bootimus mirror sync arch                      # testing recibe los paquetes nuevos, stable no
bootimus mirror compare arch stable testing    # qué cambiaría
bootimus mirror promote arch stable testing    # publicar lo que se ha probado
bootimus mirror rollback arch stable           # volver a la instantánea anterior
```

Revertir cambia lo que ofrece el canal. Los equipos que ya instalaron los paquetes nuevos los conservan hasta que se les pide bajar de versión, por ejemplo con `pacman -Syuu` o `dnf distro-sync`; en apt hay que indicar o fijar las versiones anteriores.

La página web marca un canal como **Behind** cuando hay una instantánea más reciente, y **Compare with Latest** enumera los paquetes que cambiarían.

## Preajustes incluidos

| Preajuste | Contenido | Tamaño aproximado |
|-----------|-----------|-------------------|
| `arch` | core, extra, multilib | 115 GB |
| `debian-13`, `debian-12` | main, contrib, non-free, non-free-firmware para amd64 | 122 GB, 97 GB |
| `debian-13-security`, `debian-12-security` | Actualizaciones de seguridad | 18 GB, 19 GB |
| `ubuntu-26.04`, `ubuntu-24.04` | Versión, actualizaciones y seguridad para amd64 | 320 GB, 555 GB |
| `fedora-44`, `fedora-43` | Everything y actualizaciones para x86_64 | 188 GB, 193 GB |

Los tamaños son de una sola instantánea y crecen con el tiempo. **Check Size** da el valor actual. Para ahorrar espacio, quita los componentes, suites o repositorios que no necesites.

Debian publica las actualizaciones de seguridad en un repositorio aparte, así que añade su preajuste de seguridad como segunda réplica.

## Otras distribuciones y repositorios

Elige **Another distribution or repository…** en el formulario, o indica los ajustes en la línea de comandos:

```bash
bootimus mirror add docker --format apt \
  --upstream https://download.docker.com/linux/debian \
  --repo trixie --component stable --arch amd64 \
  --verify --key-file docker.asc

bootimus mirror add rocky-9 --format rpm \
  --upstream https://dl.rockylinux.org/pub/rocky \
  --repo '9/BaseOS/{arch}/os' --repo '9/AppStream/{arch}/os' --arch x86_64
```

| Ajuste | pacman | apt | rpm |
|--------|--------|-----|-----|
| Repositorios | Nombres, como `core` | Suites, como `trixie` | Rutas bajo la URL; `{arch}` se sustituye |
| Componentes | - | Como `main` | - |
| Repositorio en la propia URL | - | `./` | `/` |
| Estructura | Dónde está un repositorio, `{repo}/os/{arch}` por defecto | - | - |

Las siguientes URL de origen son de reserva y se usan en orden cuando falla una anterior.

### Compartir preajustes

**Export Preset** (o `bootimus mirror export <name>`) escribe los ajustes de una réplica en un archivo JSON. Cárgalo en el formulario de otro servidor, o usa `bootimus mirror add <name> --file preset.json`.

Los preajustes también se pueden publicar en un perfil de distribución, en su lista `package_mirrors`. Entonces aparecen en el formulario junto a los incluidos, y los de los perfiles oficiales llegan con **Check for Updates**. Consulta [Perfiles de distribución](distro-profiles.md#preajustes-de-réplicas-de-paquetes).

## Firmas

Los equipos comprueban las firmas con sus propias claves, igual que con las réplicas oficiales. Bootimus no vuelve a firmar nada. También puede comprobarlas al sincronizar, para detectar un origen manipulado antes de publicar nada:

| Formato | Qué se comprueba al sincronizar |
|---------|---------------------------------|
| pacman | La firma de cada paquete. En Arch, las claves de los empaquetadores vienen de `archlinux-keyring` y deben estar certificadas por al menos tres claves maestras de la distribución |
| apt | La firma del índice, que cubre la suma de comprobación de cada paquete |
| rpm | La firma del índice, si el origen la ofrece |

Está activado en los preajustes de Arch, Debian y Ubuntu. **Fedora no firma el índice de sus repositorios**, así que en su caso la sincronización se basa en HTTPS y sumas de comprobación, y los equipos comprueban la firma de cada paquete. Cada descarga se compara siempre con la suma del índice.

Si falla una comprobación, falla la sincronización y cada canal sigue en su instantánea actual.

## Ajustes

| Ajuste | Opción de CLI | Por defecto | Significado |
|--------|---------------|-------------|-------------|
| Storage location | `--location` | `default` | Dónde se guardan los archivos; consulta [Almacenamiento](#almacenamiento). Se cambia después con **Move** o `bootimus mirror move` |
| Automatic sync | `--schedule` | Desactivada | Programación cron, como `0 3 * * 1`; vacía significa solo manual |
| Snapshots to keep | `--keep` | 4 | Las instantáneas antiguas se eliminan tras una sincronización, salvo las que usa un canal; `0` las conserva todas |
| Disk space to leave free | `--min-free` | 20 GB | Una sincronización que usaría este espacio no empieza |
| Parallel downloads | `--parallel` | 6 | Descargas simultáneas |
| Download limit | `--bandwidth` | Ninguno | En megabits por segundo |
| Accept an expired index | `--allow-expired` | Desactivado | Para suites de apt que ya no se actualizan |
| Serve this mirror | `--enabled` | Activado | Si se desactiva, la réplica no se sirve y su programación no se ejecuta |

Cámbialos con **Edit** o `bootimus mirror set <name>`.

## Almacenamiento

Las réplicas se guardan en `mirrors/` en el directorio de datos si no eliges otro sitio. Pueden ser grandes, así que cada una puede estar en su propio disco o carpeta.

En **Storage**, en la página Package Mirrors, haz clic en **Add Storage Location** y elige la ubicación al añadir una réplica. Cada ubicación muestra su espacio libre. En la línea de comandos:

```bash
bootimus mirror location add big-disk /mnt/big/mirrors
bootimus mirror location list
bootimus mirror add debian --preset debian-13 --location big-disk
```

- Bootimus crea la carpeta si existe la que la contiene. No puede solaparse con los directorios de datos, de ISO o de bootloaders, ni con otra ubicación.
- En Docker, monta primero el disco en el contenedor, por ejemplo con `-v /mnt/big:/big`, y usa la ruta dentro del contenedor.
- `--mirrors-dir` coloca la propia ubicación predeterminada en [otro disco](deployment.md#directorios-separados-para-isos-y-bootloaders).
- Las copias de seguridad incluyen los ajustes, pero no los paquetes descargados.

### Mover una réplica

Haz clic en **Move** en una réplica o ejecuta `bootimus mirror move debian big-disk`. Los equipos pueden seguir instalando durante el traslado. Al copiar a otro disco se comprueba la suma de verificación de cada paquete, y la copia anterior solo se borra cuando la nueva está completa. Si detienes el traslado, la réplica se queda donde estaba.

### Cuando falta un disco

Bootimus deja pequeños archivos de marca en cada ubicación. Si no están, por ejemplo porque el disco no está montado, las sincronizaciones se detienen con un error en vez de llenar el disco que hay debajo, y los equipos reciben un error hasta que el disco vuelve.

Si el disco está montado ahora en otro sitio, cambia la ubicación con **Edit** o con `bootimus mirror location set big-disk /nueva/ruta`. Si se ha perdido, apunta la ubicación a una carpeta vacía con `--take-over` y vuelve a sincronizar. Se crean instantáneas nuevas, y hay que volver a promover los canales que no las siguen.

### Usar un NAS

Monta el recurso compartido NFS o SMB en el servidor como cualquier otro disco y añade después una carpeta suya como ubicación:

```bash
mount -t nfs4 192.168.1.20:/export /mnt/nas
bootimus mirror location add nas /mnt/nas/mirrors
```

En Docker, deja que Docker monte el recurso. Inicia el contenedor con `-v nas:/nas` y usa `/nas/mirrors` como carpeta:

```bash
docker volume create -d local -o type=nfs4 -o o=addr=192.168.1.20,rw -o device=:/export nas
bootimus mirror location add nas /nas/mirrors
```

- Pon solo réplicas en el recurso compartido. Deja el directorio de datos en un disco local, porque la base de datos SQLite que contiene no funciona de forma fiable en recursos de red.
- Bootimus necesita permiso de escritura en el recurso. Con SMB, móntalo con el `uid` de la cuenta con la que se ejecuta Bootimus.
- Si el NAS deja de responder, sus réplicas devuelven un error a los pocos segundos y las guardadas en otros sitios siguen funcionando. Cuando vuelve, todo continúa sin reiniciar. Una sincronización o un traslado que ya estaba en marcha espera al NAS.

## Direcciones

Las réplicas se sirven por HTTP en el puerto de arranque, sin inicio de sesión:

```
http://<server>:8080/mirror/<name>/<channel>/
http://<server>:8080/mirror/<name>/snapshot-<id>/
```

La segunda forma sirve siempre la misma instantánea, lo que resulta útil para una compilación que deba ser reproducible.

## Instalaciones desatendidas

Los [archivos de autoinstalación](auto-install.md) pueden instalar desde una réplica, de modo que los equipos nuevos empiezan con los paquetes que has publicado.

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

Para dar canales distintos a grupos de equipos, define una [variable](auto-install.md#variables) como `channel` en cada grupo de clientes y escribe `{{VAR.channel}}` en lugar de `stable`.

## Límites

- Los canales cambian de instantánea completa. No se puede retener un solo paquete ni publicar automáticamente al cabo de unos días.
- Las [réplicas de Bootimus](multi-site.md) no copian estos repositorios.
- Los índices `Contents` de apt (los usa `apt-file`) no se copian.
