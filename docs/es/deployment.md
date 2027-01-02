#  Guía de despliegue

Guía completa para desplegar Bootimus en varios entornos con configuraciones de red y almacenamiento.

##  Tabla de contenidos

- [Inicio rápido](#inicio-rápido)
- [Despliegue con Docker](#despliegue-con-docker)
- [Despliegue con binario](#despliegue-con-binario)
- [Configuración de red](#configuración-de-red)
- [Configuración de almacenamiento](#configuración-de-almacenamiento)
- [Copia de seguridad y restauración](#copia-de-seguridad-y-restauración)
- [Proteger la interfaz admin](#proteger-la-interfaz-admin)
- [Opciones de base de datos](#opciones-de-base-de-datos)
- [Actualizaciones remotas y privacidad](#actualizaciones-remotas-y-privacidad)
- [Despliegue en producción](#despliegue-en-producción)
- [Multi-sitio](#multi-sitio)

## Inicio rápido

### Docker (recomendado)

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

### Binario standalone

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

## Despliegue con Docker

### Docker Compose con PostgreSQL

```bash
# Clone repository
git clone https://github.com/garybowers/bootimus
cd bootimus

# Start with PostgreSQL
docker-compose up -d

# View logs
docker-compose logs -f bootimus
```

El stack de Docker Compose incluye:
- **Servidor Bootimus**: Servidor principal de arranque PXE/HTTP
- **PostgreSQL**: Base de datos para gestión de clientes/imágenes
- **Health checks**: Monitorización automática de servicios
- **Almacenamiento persistente**: Volúmenes de datos para ISOs y base de datos

### Estructura de directorios

Bootimus crea automáticamente los subdirectorios:
- `/data/isos/` - Archivos de imagen ISO y archivos de arranque extraídos (en subdirectorios por ISO)
- `/data/bootloaders/` - Archivos de bootloader custom (opcional)
- `/data/bootimus.db` - Base de datos SQLite (si se usa modo SQLite)

## Configuración de red

### Red bridge interna por defecto

Por defecto, los contenedores usan una red bridge interna con port forwarding:

```yaml
networks:
  bootimus_net:
    driver: bridge
    ipam:
      config:
        - subnet: 172.20.0.0/16
          gateway: 172.20.0.1
```

- **Servidor Bootimus**: `172.20.0.3`
- **PostgreSQL**: `172.20.0.2`
- **Acceso desde el host**: Vía port forwarding (p. ej., `localhost:8081`)

### Red bridged con IP estática en la LAN

Para entornos PXE de producción, puede que quieras el contenedor directamente en tu LAN con una IP estática.

#### Paso 1: Encuentra tu interfaz de red

```bash
ip addr show  # Linux
# Look for your primary interface (e.g., eth0, ens33, enp0s3)
```

#### Paso 2: Edita docker-compose.yml

Descomenta las secciones de red `host_bridge`:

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

#### Paso 3: Configura los detalles de red

Actualiza estos valores para tu red:
- `parent`: La interfaz de red de tu host (p. ej., `eth0`, `ens33`)
- `subnet`: Tu subnet LAN (p. ej., `192.168.1.0/24`)
- `gateway`: IP de tu router (p. ej., `192.168.1.1`)
- `ip_range`: La IP estática para Bootimus (p. ej., `192.168.1.100/32`)
- `BOOTIMUS_SERVER_ADDR`: Igual que la IP estática

#### Paso 4: Arranca el contenedor

```bash
docker-compose down
docker-compose up -d
```

#### Paso 5: Verifica la conectividad

```bash
# From another machine on the LAN
curl http://192.168.1.100:8081

# Ping the container
ping 192.168.1.100
```

###  Notas importantes para redes Macvlan

- **Red Macvlan**: El contenedor aparece como un dispositivo separado en tu LAN
- **El host no puede alcanzar el contenedor**: La máquina host no puede comunicarse directamente con contenedores macvlan. Usa una VM/contenedor separado para acceso admin, o crea una interfaz macvlan en el host.
- **Conflictos de DHCP**: Asegúrate de que la IP estática está fuera de tu rango DHCP o reservada en tu servidor DHCP
- **Reglas de firewall**: El contenedor bypassa el firewall del host — configura el firewall del contenedor por separado si es necesario

### Acceder a contenedores Macvlan desde el host

Si necesitas acceder al contenedor macvlan desde la máquina host:

```bash
# Create a macvlan interface on the host
sudo ip link add macvlan0 link eth0 type macvlan mode bridge
sudo ip addr add 192.168.1.101/32 dev macvlan0
sudo ip link set macvlan0 up
sudo ip route add 192.168.1.100/32 dev macvlan0

# Now you can access the container from the host
curl http://192.168.1.100:8081
```

## Despliegue con binario

### Requisitos del sistema

- **OS**: Linux (amd64, arm64, armv7)
- **Privilegios**: Root requerido para el puerto 69 (TFTP), o usa puertos no privilegiados
- **Disco**: 10 GB+ para almacenamiento de ISOs
- **Memoria**: 512 MB mínimo, 2 GB+ recomendado

### Instalación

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

### Servicio systemd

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

## Configuración de almacenamiento

### Estructura del directorio de datos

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

### Directorios separados para ISOs y bootloaders

Por defecto, las imágenes ISO y los conjuntos de bootloaders personalizados están en `isos/` y `bootloaders/` dentro del directorio de datos. Cualquiera de los dos puede ubicarse en otro lugar, por ejemplo para guardar las ISOs en un volumen más grande:

| Ajuste | Flag | Variable de entorno | Valor por defecto |
|---------|------|----------------------|---------|
| `iso_dir` | `--iso-dir` | `BOOTIMUS_ISO_DIR` | `<data_dir>/isos` |
| `bootloaders_dir` | `--bootloaders-dir` | `BOOTIMUS_BOOTLOADERS_DIR` | `<data_dir>/bootloaders` |
| `mirrors_dir` | `--mirrors-dir` | `BOOTIMUS_MIRRORS_DIR` | `<data_dir>/mirrors` |

```bash
bootimus serve --data-dir /opt/bootimus/data --iso-dir /mnt/images
```

- Bootimus crea los directorios si no existen. No mueve los archivos existentes: para trasladar una instalación, detén Bootimus, mueve el contenido del directorio y vuelve a iniciarlo con el nuevo ajuste.
- Los servicios NFS, NBD y SMB y las URL `/isos/` y `/boot/` sirven desde el directorio de ISOs configurado. Las URL no cambian.
- El directorio de ISOs no puede ser el directorio de datos ni contenerlo, y los dos directorios no pueden ser el mismo ni estar uno dentro del otro. Bootimus se niega a arrancar con una disposición así.
- Las copias de seguridad omiten el directorio de ISOs esté donde esté. Los conjuntos de bootloaders se guardan siempre en el archivo como `bootloaders/` y se restauran en el directorio de bootloaders configurado.
- En Docker, monta el volumen adicional y define la variable de entorno, por ejemplo `-v /mnt/images:/images -e BOOTIMUS_ISO_DIR=/images`.
- `mirrors_dir` contiene las [réplicas de paquetes](package-mirrors.md), que pueden ocupar cientos de gigabytes. Se aplican las mismas reglas de disposición, y las copias de seguridad lo omiten.

### Requisitos de espacio en disco

- **ISOs**: 1-10 GB por ISO
- **Archivos extraídos**: 100 MB-3 GB por ISO
- **Base de datos**: < 100 MB
- **Recomendado**: 50 GB+ para múltiples ISOs

### Buenas prácticas de almacenamiento

1. **Usa SSD**: Arranques más rápidos para los clientes
2. **Backups regulares**: Backup de base de datos e ISOs
3. **Monitoriza el espacio en disco**: Configura alertas de poco espacio
4. **Limpia ISOs antiguos**: Elimina ISOs sin usar para liberar espacio

## Copia de seguridad y restauración

### Hacer una copia de seguridad

**Settings → Backup → Download Backup** (o `GET /api/backup/export`) genera un `.tar.gz` con una instantánea consistente de la base de datos (`bootimus.db` para SQLite, un `pg_dump` como `bootimus.sql` para PostgreSQL) más todo lo demás del directorio de datos excepto las carpetas `isos/` y `tools/`, que son descargas reproducibles.

```bash
curl -H "Authorization: Bearer $TOKEN" -o bootimus-backup.tar.gz \
  http://localhost:8081/api/backup/export
```

Si la exportación falla a medias, por ejemplo porque no se puede leer un archivo, Bootimus interrumpe la transferencia en lugar de terminar el archivo comprimido. `curl` termina entonces con un error, y el archivo parcial no supera `gzip -t` y la restauración lo rechaza, así que compruebe el código de salida en los scripts de copia de seguridad. Un archivo que crece mientras se lee se guarda con la longitud que tenía cuando la exportación llegó a él.

### Restaurar una copia de seguridad

Sube una copia de seguridad desde **Settings → Backup → Upload and Restore**, o con la API:

```bash
curl -H "Authorization: Bearer $TOKEN" -F backup=@bootimus-backup.tar.gz \
  http://localhost:8081/api/backup/import
```

El archivo se valida (tar gzip, sin rutas absolutas ni `..`, sin enlaces simbólicos, una base de datos en el nivel superior, límite de 2 GiB) y se desempaqueta en `<data_dir>/.restore-pending/`. Nada cambia mientras Bootimus está en ejecución: la base de datos en uso no se puede sustituir bajo un servidor activo. La restauración se aplica la próxima vez que Bootimus arranca, antes de abrir la base de datos:

1. **SQLite**: el `bootimus.db` actual se renombra a `bootimus.db.pre-restore` (sustituyendo cualquier copia anterior), se eliminan los archivos WAL y journal, y la base de datos restaurada ocupa su lugar.
2. **PostgreSQL**: el volcado se reproduce con `psql` contra la base de datos configurada. `psql` debe estar en el `PATH`; la imagen Docker incluye `postgresql-client`, las instalaciones standalone lo necesitan junto a `pg_dump`. El tipo de copia debe coincidir con la base de datos configurada, así que una copia SQLite no se puede restaurar en un despliegue PostgreSQL. El volcado se revisa al subirlo y antes de restaurarlo, y se rechaza si contiene algo distinto de las tablas, los datos y los ajustes que escribe `pg_dump`, como un comando de `psql` o una función.
3. El resto de archivos (sets de bootloaders, archivos de autoinstalación, archivos personalizados, paquetes de drivers) se copian sobre el directorio de datos. Los archivos existentes con el mismo nombre se sustituyen; los archivos que no están en la copia se dejan como están.

Si algún paso falla, Bootimus registra el error y sale sin arrancar, y la restauración preparada se deja en su sitio para que puedas corregir la causa (por ejemplo un `psql` ausente) y arrancar de nuevo. Elimina `<data_dir>/.restore-pending/` a mano, o usa **Cancel** en la página Settings antes de reiniciar, para abandonar una restauración.

La página Settings muestra un aviso **Restore staged** hasta que se produce el reinicio. `GET /api/backup/import` informa de lo mismo, y `DELETE /api/backup/import` la descarta.

### Guardar la configuración en control de versiones

Una copia de seguridad es una copia completa del servidor, pero binaria. Para guardar tus ajustes como texto, por ejemplo en Git, expórtalos en un único archivo YAML:

```bash
bootimus config export /srv/bootimus-config/bootimus-export.yaml
```

El comando guarda el archivo en la ruta que indiques y sustituye el existente. El servidor puede seguir en marcha. En la interfaz de administración, **Settings → Archivo de configuración → Exportar configuración** descarga el mismo archivo como `bootimus-export.yaml`, igual que `GET /api/config/export`. El archivo tiene un orden fijo y no lleva marcas de tiempo, así que dos exportaciones solo difieren donde difiere la configuración. Bootimus no ejecuta Git: haz el commit como prefieras.

**En el archivo**: el menú de arranque y sus submenús, imágenes, destinos SAN, perfiles de despliegue, grupos de clientes, clientes estáticos, reglas de registro, programaciones, herramientas, tus propios perfiles de distribución, réplicas de paquetes y mantenimiento.

**Nunca en el archivo**: usuarios, secretos de dos factores, tokens de API, contraseñas de BMC, CHAP y arranque, las contraseñas de cuentas y claves de producto de los perfiles de despliegue, y el webhook. La lista `secrets_omitted`, al final, indica lo que se ha omitido. Tampoco están los clústeres de Kubernetes, las imágenes de nodo, las ISO, los archivos subidos ni los clientes descubiertos.

> [!WARNING]
> El texto que hayas escrito tú se exporta tal cual. Si pusiste una contraseña en un parámetro de arranque, un script de arranque, una variable, un comando final o una URL, estará en el archivo. Los archivos de instalación automática suelen contener contraseñas, por lo que se omiten salvo que añadas `--include-auto-install` o marques la casilla.

Para leer un archivo, usa **Settings → Archivo de configuración → Revisar importación**, o bien:

```bash
bootimus config import bootimus-export.yaml --dry-run
bootimus config import bootimus-export.yaml
```

- Ves cada cambio antes de aplicarlo. Si algo del archivo está mal, no se cambia nada.
- Las contraseñas guardadas en el servidor se conservan. Después, Bootimus enumera las que aún debes introducir y las ISO y otros archivos que faltan. Hasta entonces, las imágenes y los menús con contraseña de arranque siguen bloqueados y los perfiles no instalan equipos.
- Los elementos que no están en el archivo se mantienen, salvo que añadas `--prune` o marques la casilla para eliminarlos. Una sección que falta en el archivo no se toca. Las réplicas de paquetes, las herramientas integradas o descargadas, los equipos de un clúster de Kubernetes y las imágenes cuya ISO está en el servidor nunca se eliminan.
- En un script, añade `--yes` para aplicar los cambios sin preguntar.
- Tras importar desde la línea de comandos, reinicia el servidor si está en marcha para que las programaciones y las réplicas usen los nuevos ajustes. Importar desde la interfaz de administración no requiere reinicio.

#### Las ISO en un servidor nuevo

Las ISO son demasiado grandes para el archivo, así que este solo las describe: nombre, ajustes de arranque, suma SHA-256 y dirección de descarga. Bootimus recuerda la dirección de cada ISO que descarga. Para una que subiste o copiaste, introdúcela en **Dirección de descarga**, en las propiedades de la imagen. Los nombres de usuario, las contraseñas y todo lo que sigue a un `?` se quitan de la dirección antes de guardarla.

Después de importar, el diálogo y la página **Images** muestran las ISO que faltan. Para cada una puedes:

- pulsar **Descargar**, tras cambiar la dirección si ya no funciona
- o copiar el archivo en la ruta indicada, pulsar **Volver a mirar** y después **Comprobar y extraer**

**Preparar todas** lo hace con todas las imágenes que tienen una dirección o un archivo copiado. En la línea de comandos, añade `--download-isos`: el servidor en marcha empieza en menos de 15 segundos, o la próxima vez que se inicie.

Bootimus compara cada archivo con la suma, extrae sus archivos de arranque y conserva los ajustes de arranque importados. Los archivos netboot de Debian y Kali se descargan de nuevo si el servidor anterior los tenía. Hasta que una imagen está lista, no aparece en el menú de arranque y un escaneo no la elimina.

> [!NOTE]
> Las distribuciones retiran las versiones antiguas y los enlaces de descarga de Windows caducan, así que algunas direcciones dejan de funcionar. Si el archivo no es el mismo, Bootimus no lo usa salvo que pulses **Usarla de todos modos**. Las ISO subidas o copiadas antes de la versión 0.2.2 no tienen suma en el archivo, salvo que las hayas verificado. Las que se descargaron antes de esa versión no tienen dirección, así que introdúcela tú.

## Proteger la interfaz admin

La interfaz admin habla HTTP plano por defecto, así que los tokens de login, las contraseñas de BMC y las copias de seguridad cruzan la red sin cifrar. Activa TLS para cualquier cosa que vaya más allá de un laboratorio en tu escritorio.

### Certificado autofirmado

```bash
./bootimus serve --admin-tls
```

En el primer arranque Bootimus genera un certificado ECDSA P-256 válido durante diez años, lo guarda como `<data_dir>/tls/admin.crt` y `admin.key` (modo 0600) y lo reutiliza en cada arranque posterior. Los subject alternative names cubren la dirección del servidor, el nombre de host, `localhost` y las direcciones de loopback. La huella SHA-256 se registra en el arranque y se muestra en **Server Info** para que puedas compararla con la que indica tu navegador.

Los navegadores avisarán sobre el certificado hasta que confíes en él:

- **Firefox**: abre la URL admin, elige *Advanced* → *Accept the Risk and Continue*.
- **Chrome / Edge**: abre la URL admin, haz click en *Advanced* → *Proceed*, o importa `admin.crt` en el almacén de confianza del sistema para silenciar el aviso de forma permanente.
- **curl**: pasa `--cacert data/tls/admin.crt`, o `-k` para omitir la verificación.

Borra los dos archivos y reinicia para generar un certificado nuevo, por ejemplo tras cambiar la dirección del servidor.

### Tu propio certificado

```bash
./bootimus serve --admin-tls --admin-tls-cert /etc/bootimus/admin.pem --admin-tls-key /etc/bootimus/admin-key.pem
```

Ambos archivos deben ser PEM. El archivo del certificado puede contener la cadena completa. Bootimus requiere TLS 1.2 o superior. Tras renovar los archivos, envía `SIGHUP` al proceso y el nuevo certificado se carga sin reiniciar:

```bash
kill -HUP $(pidof bootimus)
```

Si la recarga falla, el certificado anterior sigue en uso y el error se registra.

Equivalente en el archivo de configuración:

```yaml
admin_tls:
  enabled: true
  cert_file: /etc/bootimus/admin.pem
  key_file: /etc/bootimus/admin-key.pem
  redirect_port: 8082   # optional: plain HTTP here redirects to HTTPS
```

Variables de entorno: `BOOTIMUS_ADMIN_TLS_ENABLED`, `BOOTIMUS_ADMIN_TLS_CERT_FILE`, `BOOTIMUS_ADMIN_TLS_KEY_FILE`, `BOOTIMUS_ADMIN_TLS_SELF_SIGNED`, `BOOTIMUS_ADMIN_TLS_REDIRECT_PORT`.

### Notas

- Solo cambia el puerto admin. El puerto de arranque sigue en HTTP porque los clientes iPXE descargan de él los kernels y los menús, y por esa razón la UI admin sigue construyendo los enlaces a ISOs y archivos con `http://`.
- El inicio de sesión OIDC establece su cookie de estado con el flag `Secure` siempre que la petición llegó por TLS, así que pon en `oidc.redirect_url` la dirección `https://` de la interfaz admin.
- Un reverse proxy como Caddy, nginx o Traefik delante del puerto admin sigue siendo una buena alternativa cuando ya tienes uno; en ese caso deja `admin_tls.enabled` desactivado y termina TLS en el proxy.

## Opciones de base de datos

### Modo SQLite (por defecto)

SQLite está **habilitado por defecto** — ¡no se requiere configuración!

```bash
# Run with SQLite (default)
./bootimus serve

# Database automatically created at: <data_dir>/bootimus.db
```

**Beneficios**:
-  Cero configuración
-  Base de datos en un solo archivo
-  Perfecto para despliegues de un solo servidor
-  Backups fáciles (solo copia el archivo)

**Limitaciones**:
-  Menor concurrencia que PostgreSQL
-  Solo un servidor (sin clustering)

### Modo PostgreSQL

Para despliegues enterprise con alta concurrencia:

#### Método con archivo de configuración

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

#### Método con variables de entorno

```bash
export BOOTIMUS_DB_HOST=postgres.example.com
export BOOTIMUS_DB_PORT=5432
export BOOTIMUS_DB_USER=bootimus
export BOOTIMUS_DB_PASSWORD=secretpassword
export BOOTIMUS_DB_NAME=bootimus
export BOOTIMUS_DB_SSLMODE=require

./bootimus serve
```

**Beneficios**:
-  Alta concurrencia
-  Despliegues multi-servidor
-  Replicación avanzada
-  Mejor rendimiento a escala

**Requisitos**:
- Servidor PostgreSQL 12+
- Conectividad de red a la base de datos
- Infraestructura adicional

## Actualizaciones remotas y privacidad

Bootimus es self-hosted y **no** llama a casa en segundo plano. Viene con un catálogo completo de perfiles de distro y herramientas embebido en el binario, así que es totalmente funcional sin acceso saliente a internet.

La **única** vez que Bootimus contacta un servicio externo es cuando un operador dispara **explícitamente** una actualización de perfiles/herramientas — mediante los botones "Check for Updates" en la interfaz admin, el comando de CLI `bootimus profiles update`, o los endpoints `POST /api/profiles/update` y `POST /api/tools/update`. Cada uno de ellos realiza un `GET` sin autenticar de un archivo JSON estático en GitHub (`raw.githubusercontent.com/garybowers/bootimus/main/...`) y no envía información del sistema ni identificadores.

Para garantizar que nunca ocurra ningún contacto remoto (p. ej., despliegues air-gapped), arráncalo con las actualizaciones remotas desactivadas:

```bash
bootimus serve --disable-remote-profiles
# or in bootimus.yaml:  disable_remote_profiles: true
# or via env:           BOOTIMUS_DISABLE_REMOTE_PROFILES=true
```

Consulta la [Guía de perfiles de distro](distro-profiles.md#actualizaciones-remotas-y-privacidad) para todos los detalles.

## Despliegue en producción

### Docker con SQLite (lo más simple)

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

### Docker Compose con PostgreSQL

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

### Opciones de configuración

Bootimus usa defaults sensatos y requiere configuración mínima.

#### Precedencia de configuración

1. Flags de línea de comandos (mayor prioridad)
2. Variables de entorno (prefijadas con `BOOTIMUS_`)
3. Archivo de configuración (`bootimus.yaml`)

#### Ejemplo de archivo de configuración

```yaml
# bootimus.yaml
tftp_port: 69
http_port: 8080
admin_port: 8081
data_dir: ./data          # Base data directory
iso_dir: ""                # ISO images and extracted boot files (default: <data_dir>/isos)
bootloaders_dir: ""        # Custom bootloader sets (default: <data_dir>/bootloaders)
mirrors_dir: ""            # Réplicas de paquetes (por defecto: <data_dir>/mirrors)
server_addr: ""           # Auto-detected if not specified
bind_interface: ""        # Vincula todos los servicios a una sola tarjeta de red, p. ej. eth0 (solo Linux; todas las interfaces si no se especifica)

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

#### Variables de entorno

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

### Ocultar el enlace de patrocinio

`bootimus serve` muestra al arrancar un enlace a la página de patrocinio del proyecto. Para ocultarlo:

```bash
bootimus serve --disable-sponsors
# or in bootimus.yaml:  disable_sponsors: true
# or via env:           BOOTIMUS_DISABLE_SPONSORS=true
```

## Solución de problemas

### Permission Denied en el puerto 69

```bash
# Run as root
sudo ./bootimus serve

# Or use Docker with NET_BIND_SERVICE capability
docker run --cap-add NET_BIND_SERVICE ...

# Or use non-privileged port
./bootimus serve --tftp-port 6969
```

### Falló la conexión a la base de datos

```bash
# Check SQLite database
ls -la data/bootimus.db

# For PostgreSQL, test connection
psql -h localhost -U bootimus -d bootimus

# Check PostgreSQL logs
docker logs bootimus-db
```

### No se puede alcanzar el contenedor en la LAN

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

### Sin espacio en disco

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

## Multi-sitio

Las sucursales pueden ejecutar una réplica de solo lectura que refleja esta instancia y arranca los clientes locales desde copias locales. Consulta la [guía multi-sitio](multi-site.md).

## Siguientes pasos

-  Lee la [Guía de gestión de imágenes](images.md) para manejo de ISOs
-  Mira la [Guía de la consola admin](admin.md) para gestión
-  Configura el [servidor DHCP](dhcp.md) para arranque PXE
