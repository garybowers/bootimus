#  Guía de gestión de imágenes

Guía completa para gestionar imágenes ISO, extraer archivos de arranque y manejar casos especiales como el netboot de Debian/Ubuntu.

##  Tabla de contenidos

- [Añadir imágenes](#añadir-imágenes)
- [Sumas de verificación y avisos de actualización](#sumas-de-verificación-y-avisos-de-actualización)
- [Imágenes de kernel unificadas (UKI)](#imágenes-de-kernel-unificadas-uki)
- [OpenBSD y NetBSD](#openbsd-y-netbsd)
- [Medios WinPE y de rescate](#medios-winpe-y-de-rescate)
- [Script de arranque personalizado](#script-de-arranque-personalizado)
- [Extracción de kernel](#extracción-de-kernel)
- [Soporte netboot](#soporte-netboot)
- [Requisitos de memoria de los ISOs live casper](#requisitos-de-memoria-de-los-isos-live-casper)
- [Distribuciones soportadas](#distribuciones-soportadas)
- [Solución de problemas](#solución-de-problemas)

## Añadir imágenes

### Subir vía interfaz web

1. Navega al panel admin: `http://your-server:8081`
2. Haz click en el botón **"Upload ISO"**
3. Arrastra y suelta el archivo ISO o haz click para buscar
4. Opcionalmente añade descripción
5. Marca **"Public"** para hacerla disponible a todos los clientes
6. Haz click en **"Upload"**

**Límites de subida**: 10 GB por archivo

### Subir vía API

```bash
curl -u admin:password -X POST http://localhost:8081/api/images/upload \
  -F "file=@/path/to/ubuntu-24.04-live-server-amd64.iso" \
  -F "description=Ubuntu 24.04 LTS Server" \
  -F "public=true"
```

### Descargar desde URL

Descarga ISOs directamente al servidor sin subida local:

**Vía interfaz web**:
1. Haz click en el botón **"Download from URL"**
2. Introduce la URL de descarga del ISO
3. Añade descripción
4. Haz click en **"Download"**

**Vía API**:
```bash
curl -u admin:password -X POST http://localhost:8081/api/images/download \
  -H "Content-Type: application/json" \
  -d '{
    "url": "https://releases.ubuntu.com/24.04/ubuntu-24.04-live-server-amd64.iso",
    "description": "Ubuntu 24.04 LTS Server"
  }'
```

**Monitorizar progreso**:
```bash
curl -u admin:password http://localhost:8081/api/downloads/progress?filename=ubuntu-24.04-live-server-amd64.iso
```

### Tareas en segundo plano

Las descargas y extracciones se ejecutan en el servidor, así que continúan aunque salgas de la página o cierres el navegador. La campana de la barra de título muestra cuántas tareas están en curso o en espera. Abre una lista con su progreso y te avisa cuando una termina o falla, aunque haya ocurrido en tu ausencia. Las tareas de réplicas de paquetes y de imágenes de disco están en la misma lista.

- **A la vez**: hasta dos descargas de imágenes, dos de netboot o herramientas, y dos extracciones. El resto espera su turno.
- **Archivos sin terminar**: una descarga recibe su nombre real solo cuando está completa y su suma de verificación coincide. Hasta entonces es un archivo oculto `.bootimus-….partial` que los escaneos ignoran y el menú de arranque nunca ofrece.
- **Cancelar y reintentar**: cancelar elimina el archivo sin terminar. Reintentar empieza desde el principio.
- **Reinicios**: si Bootimus se detiene, sus tareas aparecen como **Interrumpida** y puedes reintentarlas. No se reanudan solas.
- **Historial**: las tareas terminadas permanecen 30 días en la lista, con un máximo de 100. Vaciar la lista no borra imágenes.

Las subidas son distintas: el archivo sale de tu navegador, así que mantén la página abierta hasta que termine la subida.

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8081/api/jobs
curl -H "Authorization: Bearer $TOKEN" -X POST "http://localhost:8081/api/jobs/cancel?id=12"
curl -H "Authorization: Bearer $TOKEN" -X POST "http://localhost:8081/api/jobs/retry?id=12"
bootimus jobs
```

### Sumas de verificación y avisos de actualización

**Verificación al descargar.** Cuando una ISO se obtiene a través de **Get Images** (el catálogo integrado), Bootimus busca un archivo de sumas de verificación publicado junto a ella (`SHA256SUMS`, `sha256sum.txt` y similares) y calcula el hash de la descarga mientras la transmite. Si no coincide, la descarga falla y el archivo se elimina, de modo que una imagen truncada o manipulada nunca llega al menú de arranque. Las descargas desde una URL cualquiera también se pueden verificar pasando un `sha256` o una `checksum_url` a `/api/images/download`:

```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/images/download \
  -H "Content-Type: application/json" \
  -d '{"url": "https://releases.ubuntu.com/24.04.4/ubuntu-24.04.4-live-server-amd64.iso",
       "checksum_url": "https://releases.ubuntu.com/24.04.4/SHA256SUMS"}'
```

Las imágenes verificadas muestran una insignia **✓ Verified** en la lista de imágenes y el SHA-256 registrado en el panel de propiedades de la imagen. Las imágenes descargadas sin suma de verificación publicada, o subidas a mano, se marcan como **Unverified**; pega un SHA-256 o la URL de un archivo de sumas en el panel de propiedades y pulsa **Verify** para calcular el hash del archivo en segundo plano (`POST /api/images/verify?filename=…`, consulta la misma URL con `GET`).

**Versiones más nuevas.** Una vez al día (y en **Settings → Housekeeping → Check now**, o con `POST /api/catalogue/check`) Bootimus compara las imágenes instaladas con el catálogo. Una imagen descargada del catálogo se empareja por su distribución y línea de versión, así que `ubuntu-24.04.3-desktop-amd64.iso` se marca cuando aparece `24.04.4`; las imágenes añadidas antes de esta función se emparejan por la forma del nombre de archivo. Las imágenes marcadas llevan una insignia **Update available** y un botón **Download newer version** en el panel de propiedades, las herramientas muestran la misma insignia con **Download newer**, y el dashboard cuenta las actualizaciones pendientes. La comprobación usa el catálogo online cuando las actualizaciones remotas de perfiles están permitidas y recurre al catálogo incrustado en el binario cuando está activo `--disable-remote-profiles`. Desmarca **Check the catalogue daily** en Housekeeping para desactivarla.

### Organizar con carpetas

Los ISOs colocados en subdirectorios se agrupan automáticamente en el menú de arranque:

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

Los grupos se auto-crean al arrancar y al escanear. También pueden gestionarse manualmente desde la pestaña Groups en la UI admin. Una carpeta conserva su grupo aunque lo renombres o lo muevas, y una imagen que muevas a otro grupo sigue ahí después del siguiente escaneo.

### Organizar el menú de arranque

Cada grupo de imágenes es un submenú. **Boot Menu → Menu contents** muestra todas las entradas en el orden del menú y te permite:

- crear, renombrar, describir, anidar, ocultar y eliminar submenús
- reordenar las entradas con los botones de flecha o arrastrándolas
- mover imágenes, submenús y herramientas a un submenú, o de vuelta al menú principal
- añadir tus propios encabezados, y añadir o quitar **Boot from Local Disk**, **Drop to iPXE shell** y **Reboot** en cada menú

Cada cambio se guarda al momento y aparece en el emulador junto a la lista. Todo funciona solo con el teclado, y los usuarios de solo lectura pueden ver la organización.

- **Nada cambia por sí solo.** Mientras no organices nada, el menú mantiene su orden automático. **Restore automatic order** lo recupera más adelante. En un menú organizado, el campo **Order** de un grupo ya no cuenta.
- **Las reglas de acceso siguen vigentes.** La lista lo muestra todo; un cliente solo recibe las imágenes que puede arrancar. Un submenú en el que un cliente no puede ver nada queda oculto para él, y las contraseñas de imagen se piden como siempre.
- **No se pierde nada.** Las imágenes y los grupos nuevos aparecen solos en el menú. Al eliminar un submenú, sus imágenes y submenús pasan al menú principal y sus herramientas vuelven al menú Tools. El menú principal siempre ofrece **Boot from Local Disk**, y cada submenú tiene siempre una vuelta atrás.
- **Entrada predeterminada.** Si la imagen del próximo arranque, la imagen del perfil o el destino SAN de un cliente está en un submenú, el menú principal preselecciona ese submenú y el submenú preselecciona la entrada. La cuenta atrás corre entonces una vez por menú.

**Vía API**:
```bash
curl -u admin:password http://localhost:8081/api/boot-menu/layout

curl -u admin:password -X PUT http://localhost:8081/api/boot-menu/layout \
  -H "Content-Type: application/json" \
  -d '{"menus":[{"id":3,"entries":["image:debian-13.iso","tool:memtest86plus","heading:Leave","back"]}]}'
```

El menú `0` es el principal; los demás números son ID de grupo. Una imagen o un `group:<id>` de la lista se mueve a ese menú. La lista completa de claves de entrada está en la referencia de la API.

### Escanear ISOs existentes

Si copias ISOs manualmente al directorio de datos (incluyendo subdirectorios):

1. Copia los archivos ISO al directorio `/data/isos/` (o subdirectorios)
2. Haz click en el botón **"Scan for ISOs"** en el panel admin
3. Bootimus detecta y registra los nuevos ISOs y crea grupos desde las carpetas

**Vía API**:
```bash
curl -u admin:password -X POST http://localhost:8081/api/scan
```

## Imágenes de kernel unificadas (UKI)

Una imagen de kernel unificada (UKI) es un único ejecutable EFI que agrupa un kernel Linux, su initrd y su línea de comandos del kernel. Bootimus arranca las UKI directamente, sin extracción.

**Añadir una UKI**: sube el archivo `.efi`, descárgalo desde una URL o cópialo en `/data/isos/` y escanea, exactamente igual que con una ISO. Bootimus solo registra los archivos `.efi` que son UKI (ejecutables EFI con una sección `.linux`); otros programas EFI se rechazan y los archivos dentro de la carpeta extraída de una ISO se ignoran.

**Parámetros de arranque**: la línea de comandos incrustada en la sección `.cmdline` de la UKI se copia en los parámetros de arranque de la imagen cuando se añade por primera vez, para que puedas verla y cambiarla en las propiedades de la imagen. Bootimus arranca la imagen con:

```
kernel http://<server>:8080/isos/<image>.efi <boot parameters>
```

Con Secure Boot desactivado, estos parámetros sustituyen a la línea de comandos incrustada, por eso esta aparece rellenada. Con Secure Boot activado, el systemd-stub de la mayoría de las UKI los ignora y usa siempre la línea de comandos incrustada.

**Solo UEFI**: las UKI son programas EFI, así que los clientes con BIOS legacy no pueden arrancarlas. Si eliges una en un cliente BIOS, aparece un mensaje que indica que necesita UEFI.

## OpenBSD y NetBSD

OpenBSD y NetBSD no arrancan con un kernel e initrd al estilo Linux. Cada uno trae su propio cargador de red de segunda etapa, y ese cargador solo habla TFTP: obtiene su archivo de configuración y el kernel de instalación del directorio raíz del servidor TFTP. Bootimus soporta ambos extrayendo esos archivos de la ISO de instalación y sirviéndolos por su servidor TFTP, así que el puerto TFTP debe ser accesible desde los clientes (ya lo es para el propio PXE).

**Añadir una imagen**: sube `install77.iso` (o `cd77.iso`) para OpenBSD, o `NetBSD-10.1-amd64.iso` para NetBSD, y ejecuta **Extract Kernel/Initrd** como con cualquier otra ISO. La extracción copia los cargadores y el kernel de instalación en una carpeta `bsd/` junto a la ISO y extrae el árbol completo de la ISO para que el instalador pueda obtener sus sets desde `http://<server>:8080/boot/<image>/iso/`.

| Distribución | Cargadores tomados de la ISO | Kernel |
|--------------|------------------------------|--------|
| OpenBSD | `pxeboot` (BIOS), `BOOTX64.EFI`, `BOOTIA32.EFI`, `BOOTAA64.EFI` (UEFI) desde `/<version>/<arch>/` | `bsd.rd` |
| NetBSD | `pxeboot_ia32.bin` (BIOS) desde `/<arch>/installation/misc/`, `bootx64.efi` (UEFI) cuando la ISO lo incluye | `netbsd-INSTALL.gz` |

**Cómo funciona el arranque**: la entrada del menú encadena a un pequeño script iPXE en el puerto HTTP, que registra que este cliente (por dirección IP) eligió esa imagen y luego encadena el cargador correspondiente por TFTP desde `bsd/<image>/`. Durante los 15 minutos siguientes, las peticiones desde esa IP de los archivos que los cargadores buscan en la raíz TFTP (`etc/boot.conf`, `etc/random.seed`, `bsd.rd`, `bsd` para OpenBSD; `boot.cfg`, `EFI/NetBSD/boot.cfg`, `netbsd` y `netbsd-INSTALL.gz` para NetBSD) se responden desde esa imagen. El archivo de configuración se genera al vuelo y apunta al cargador hacia el kernel bajo `bsd/<image>/`, así que las rutas explícitas también funcionan. Si la ISO no tiene el cargador para el firmware del cliente, el cliente ve un mensaje que lo indica y vuelve al menú.

**Consola serie y otros ajustes del cargador**: pon las líneas de configuración adicionales del cargador en los **Boot Parameters** de la imagen, separadas por punto y coma. Para OpenBSD se añaden al `boot.conf` generado, por ejemplo `stty com0 115200;set tty com0`. Para NetBSD se añaden al `boot.cfg` generado, por ejemplo `consdev=com0`.

**Limitaciones conocidas**:

- Este soporte es nuevo y todavía no se ha verificado en hardware real. Por favor, informa de qué funciona y qué no.
- El `pxeboot_ia32.bin` de NetBSD realiza su propio intercambio DHCP tras cargarse y lee el campo `filename` de DHCP para decidir entre NFS y TFTP. Sin un prefijo `tftp:` ahí, usa NFS por defecto, que Bootimus no proporciona para este fin. Si el cargador informa de que no puede abrir `boot.cfg` o el kernel, escribe `boot tftp:bsd/<image>/netbsd-INSTALL.gz` en su prompt, o da a los clientes NetBSD `filename "tftp:boot.cfg";` en tu servidor DHCP. Los cargadores de OpenBSD siempre usan TFTP y no necesitan este paso.
- La asociación por cliente se basa en la dirección IP, así que dos clientes detrás de la misma dirección NAT que arranquen imágenes BSD distintas en 15 minutos recibirían la misma configuración.
- La autoinstalación de los instaladores BSD todavía no está conectada. Los instaladores pueden obtener igualmente los sets del árbol de la ISO extraído por HTTP.

## Medios WinPE y de rescate

Bootimus arranca los instaladores de Windows mediante [wimboot](https://ipxe.org/wimboot), y esa misma vía cubre ahora los medios de rescate basados en WinPE, como el WinPE de Sergei Strelec, Active@ Boot Disk y Hiren's BootCD PE.

**Diseños soportados**: cualquier ISO que lleve un `BCD` (bajo `boot/` o `efi/microsoft/boot/`), `boot/boot.sdi` y al menos un archivo `.wim`. Los medios de instalación tienen además `sources/install.wim` o `install.esd`; los medios sin uno se clasifican con el perfil **WinPE / Rescue Media** (`winpe`) en lugar de **Windows**, de modo que no se les aplica ningún tratamiento de autoinstalación ni SMB. Se encuentran los archivos WIM en cualquier lugar de los cuatro primeros niveles de directorios, así que `SSTR/*.wim` de Strelec y diseños similares funcionan sin renombrar nada.

**Elegir el WIM**: tras la extracción, el panel de propiedades de la imagen lista todos los WIM encontrados con su tamaño. Elige el que debe cargar wimboot y, cuando un WIM contiene varias imágenes, el índice de imagen. El índice solo se añade a la línea de wimboot cuando es mayor que uno, y un `index=` explícito en los parámetros de arranque tiene prioridad. Lo mismo se puede establecer a través de la API:

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"wim_path":"SSTR/strelec10x64Eng.wim","wim_index":1}' \
  "http://localhost:8081/api/images/winpe?filename=WinPE_Strelec.iso"
```

**Cómo arranca**: cuando el WIM seleccionado contiene su propio `BCD` y `boot.sdi`, como ocurre en los medios de instalación de Windows bajo `\Windows\Boot\DVD\PCAT`, solo se envía ese WIM al cliente y wimboot toma ambos archivos de su interior. Esto evita la pantalla en negro que producen algunos medios cuando se usa el BCD del DVD. Un WIM que no los contiene, por ejemplo un WinPE creado con `MakeWinPEMedia` del Windows ADK, se envía junto con el `BCD` y `boot.sdi` de la ISO. Bootimus comprueba el WIM con `wimlib-imagex` al extraer la imagen y cada vez que se guardan sus propiedades o la selección de WIM, de modo que una imagen extraída con una versión anterior se corrige guardando sus propiedades una vez. Los parámetros de arranque se limitan a las opciones propias de wimboot (`rawbcd`, `rawwim`, `gui`, `linear`, `quiet`, `pause`, `index`, `initrdfile`), exactamente igual que para los instaladores de Windows.

**Limitaciones**:

- Los programas que el entorno de rescate espera encontrar en su propio medio de arranque (por ejemplo la carpeta `SSTR` de herramientas portables de Strelec) no están dentro del WIM, así que faltan tras un arranque PXE salvo que el propio entorno pueda obtenerlos por red. El escritorio WinPE básico y las herramientas integradas en el WIM funcionan.
- Los medios que necesitan sus propias entradas BCD (menús `bootmgr` personalizados, menús de selección multi-WIM) arrancan directamente en el WIM elegido en lugar de mostrar ese menú. Un [script de arranque personalizado](#script-de-arranque-personalizado) puede cargar en su lugar los archivos de arranque del propio medio.
- Todavía no se pueden subir archivos `.wim` sueltos; ponlos en una ISO con un `BCD` y `boot.sdi`, o usa una ISO de rescate completa.

## Script de arranque personalizado

Cada imagen puede llevar sus propios comandos iPXE. Cuando el campo **Custom Boot Script** de las propiedades de la imagen está relleno, Bootimus envía esos comandos en lugar de los que generaría e ignora el método de arranque, los parámetros de arranque, la elección de kernel e initrd y la selección de WIM de la imagen. Al vaciar el campo se vuelven a usar los comandos generados.

Bootimus sigue escribiendo todo lo que rodea al script: la entrada del menú, la petición de la contraseña de la imagen, el menú de elección de archivo de respuesta y el salto de vuelta al menú cuando el script termina. Escribe solo los comandos que cargan e inician la imagen, y termina los que pueden fallar con `|| goto failed` para que el cliente vuelva al menú:

```
kernel {{BASE_URL}}/wimboot
initrd {{BASE_URL}}/boot/{{CACHE_DIR}}/iso/Boot/BCD BCD
initrd {{BASE_URL}}/boot/{{CACHE_DIR}}/iso/Boot/boot.sdi boot.sdi
initrd {{BASE_URL}}/boot/{{CACHE_DIR}}/iso/sources/boot.wim boot.wim
boot || goto failed
```

Los marcadores de posición se sustituyen para cada cliente:

| Marcador | Valor |
|----------|-------|
| `{{BASE_URL}}` | URL del servidor de arranque, por ejemplo `http://192.168.1.10:8080`. En una réplica es la URL del primario para las imágenes que la réplica no ha copiado |
| `{{CACHE_DIR}}` | Carpeta de la imagen bajo `/boot/`, codificada para URL |
| `{{FILENAME}}` | Nombre del archivo ISO tal como se sirve bajo `/isos/`, codificado para URL |
| `{{SERVER_ADDR}}` | Dirección del servidor sin esquema ni puerto |
| `{{MAC}}` | Dirección MAC del cliente que arranca |
| `{{SQUASHFS}}` | URL del squashfs extraído, si la imagen tiene uno |
| `{{AUTOINSTALL_URL}}` | URL del archivo de autoinstalación renderizado para el cliente que arranca |

El mismo campo se puede establecer mediante la API; una cadena vacía lo borra:

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"boot_script":"chain {{BASE_URL}}/isos/{{FILENAME}} || goto failed"}' \
  "http://localhost:8081/api/images?filename=custom.iso"
```

A tener en cuenta:

- El script admite hasta 16 KiB de texto.
- Los parámetros de autoinstalación no se añaden automáticamente. Pasa tú mismo `{{AUTOINSTALL_URL}}` al instalador donde la imagen lo necesite.
- Las etiquetas que definas comparten el espacio de nombres del menú. Dales un prefijo distintivo; `start`, `failed`, `local` y los nombres que empiezan por `iso`, `group` o `tool-` pertenecen a Bootimus.
- Usa **Preview Menu** en la fila de un cliente para ver el script exactamente como lo recibe ese cliente.

## Extracción de kernel

La mayoría de ISOs modernos soportan arranque HTTP directo vía el comando `sanboot` de iPXE, que descarga y arranca el ISO entero. Sin embargo, extraer el kernel y el initrd proporciona beneficios significativos:

###  Beneficios de la extracción de kernel

- **Tiempos de arranque más rápidos**: Solo descarga kernel/initrd (~100 MB) en vez del ISO entero (1-10 GB)
- **Menor ancho de banda**: Crítico para redes con múltiples clientes
- **Mejor compatibilidad**: Algunos ISOs no soportan `sanboot` correctamente
- **Instalación por red**: Usa archivos netboot para los instaladores de Debian/Ubuntu
- **UEFI Secure Boot**: La extracción detecta el shim firmado del ISO, permitiendo que los clientes con Secure Boot verifiquen el kernel — consulta la [guía de Secure Boot](secure-boot.md)

Los ISOs live basados en casper (Ubuntu, Linux Mint y otros) son una excepción al primer punto: tras la extracción el cliente sigue descargando el ISO entero, en RAM. Consulta [Requisitos de memoria de los ISOs live casper](#requisitos-de-memoria-de-los-isos-live-casper).

### Cómo extraer

**Vía interfaz web**:
1. Navega a la pestaña **Images**
2. Encuentra tu imagen ISO
3. Haz click en el botón **"Extract"**
4. Espera a que se complete la extracción

**Vía API**:
```bash
curl -u admin:password -X POST http://localhost:8081/api/images/extract \
  -H "Content-Type: application/json" \
  -d '{"filename": "ubuntu-24.04-live-server-amd64.iso"}'
```

### Extracción manual

Si el extractor integrado no soporta tu ISO, puedes extraer los archivos de arranque manualmente y bootimus los detectará automáticamente.

1. Crea un directorio con el mismo nombre que el ISO (sin la extensión `.iso`):
   ```bash
   mkdir -p data/isos/my-custom-distro/
   ```

2. Coloca el kernel y el initrd en ese directorio con estos nombres exactos:
   ```
   data/isos/
   ├── my-custom-distro.iso
   └── my-custom-distro/
       ├── vmlinuz          # kernel
       └── initrd           # initrd/initramfs
   ```

3. Haz click en **"Scan for ISOs"** en el panel admin (o reinicia bootimus). La imagen se detectará automáticamente como extraída y se establecerá al método de arranque por kernel.

Esto también funciona para ISOs en subdirectorios:
```
data/isos/linux/my-custom-distro.iso
data/isos/linux/my-custom-distro/vmlinuz
data/isos/linux/my-custom-distro/initrd
```

### Qué se extrae

Bootimus detecta automáticamente la distribución y extrae:

- **Kernel**: `vmlinuz` (o `linux`, `bzImage`)
- **Initrd**: `initrd`, `initrd.gz`, `initrd.lz`
- **Squashfs** (Ubuntu/Debian live): `filesystem.squashfs`
- **Metadatos de distribución**: tipo de OS, parámetros de arranque

**Ubicación de archivos extraídos**:
```
/data/isos/
├── ubuntu-24.04.iso                    # Original ISO
└── ubuntu-24.04/                       # Extracted directory
    ├── vmlinuz                         # Kernel
    ├── initrd                          # Initrd
    └── casper/
        └── filesystem.squashfs         # Squashfs filesystem
```

### Selección automática del método de arranque

Tras la extracción, Bootimus selecciona automáticamente el método de arranque óptimo:

| Distribución | Método de arranque | Descarga |
|--------------|-------------|-----------|
| Ubuntu, Linux Mint y otros ISOs live casper | Kernel/initrd con `iso-url=` | ISO entero, en RAM (consulta [Requisitos de memoria de los ISOs live casper](#requisitos-de-memoria-de-los-isos-live-casper)) |
| Debian Live | Kernel/initrd con `fetch=` | Solo squashfs |
| Ubuntu Server (netboot) | Netboot | ~50 MB (archivos netboot) |
| Debian Installer (netboot) | Netboot | ~30 MB (archivos netboot) |
| Arch Linux | HTTP boot | ~100 MB (kernel/initrd) |
| Fedora/RHEL | HTTP boot | ~150 MB (kernel/initrd + stage2) |

## Soporte netboot

Algunos ISOs instaladores (Debian, Ubuntu Server) no contienen un OS completo - están diseñados para descargar paquetes durante la instalación. Para estos, Bootimus soporta descargar archivos netboot oficiales.

Los archivos netboot de Debian y Kali se descargan por HTTPS y se comparan con el archivo `SHA256SUMS` que publica la distribución. Si no se puede obtener o la suma no coincide, no se desempaqueta nada. Las herramientas de arranque integradas se comprueban igual cuando su proyecto publica una suma; el log del servidor indica las que no se pudieron comprobar.

###  Detectar requisito de netboot

Cuando extraes un ISO instalador de Debian o Ubuntu Server, Bootimus detecta que requiere netboot:

**Indicadores**:
- El ISO contiene directorio `/install/` (no `/casper/`)
- Tipo instalador (no live/desktop)
- Tamaño pequeño de ISO (< 1 GB)

**El panel admin muestra**:
-  Badge "Netboot Required"
- 📥 Botón "Download Netboot"

### Descargar archivos netboot

**Vía interfaz web**:
1. Navega a la pestaña **Images**
2. Encuentra el ISO instalador con el badge "Netboot Required"
3. Haz click en el botón **"Download Netboot"**
4. Espera a la descarga y extracción

**Vía API**:
```bash
curl -u admin:password -X POST http://localhost:8081/api/images/netboot/download \
  -H "Content-Type: application/json" \
  -d '{"filename": "debian-13.2.0-amd64-netinst.iso"}'
```

### ¿Qué son los archivos netboot?

Los archivos netboot son archivos de arranque mínimos oficiales proporcionados por las distribuciones:

**Netboot de Debian**:
- Fuente: `https://deb.debian.org/debian/dists/trixie/main/installer-amd64/current/images/netboot/netboot.tar.gz`
- Tamaño: ~30 MB
- Contiene: `vmlinuz`, `initrd.gz`, archivos del instalador

**Netboot de Ubuntu**:
- Fuente: `http://archive.ubuntu.com/ubuntu/dists/noble/main/installer-amd64/current/legacy-images/netboot/netboot.tar.gz`
- Tamaño: ~50 MB
- Contiene: `vmlinuz`, `initrd.gz`, archivos del instalador

### Cómo funciona netboot

1. **El cliente arranca**: Descarga el kernel/initrd netboot (~50 MB)
2. **El instalador arranca**: El initrd netboot arranca el instalador de red
3. **Descarga de paquetes**: El instalador descarga paquetes desde los mirrors de Ubuntu/Debian
4. **Instalación**: OS instalado directamente desde los repositorios de internet

**Beneficios**:
-  Siempre obtienes los últimos paquetes (no paquetes obsoletos del ISO)
-  Mínimo ancho de banda al servidor PXE (sin descarga de ISO)
-  Menores requisitos de almacenamiento
-  Archivos de arranque oficiales y firmados

### Netboot de Debian Installer

**ISOs soportados**:
- `debian-*-netinst.iso` - Instalador de red
- ISOs pequeños del instalador Debian con directorio `/install/`

**Detección**:
```
ISO structure:
├── install/
│   ├── vmlinuz
│   └── initrd.gz
```

**URL netboot**: `https://deb.debian.org/debian/dists/trixie/main/installer-amd64/current/images/netboot/netboot.tar.gz`

**Parámetros de arranque**: `priority=critical ip=dhcp`

### Netboot de Ubuntu Server

**ISOs soportados**:
- `ubuntu-*-live-server-*.iso` - Instalador live server con directorio `/install/`
- Instaladores antiguos de Ubuntu server

**Detección**:
```
ISO structure:
├── install/
│   ├── vmlinuz
│   └── initrd.gz
```

**URL netboot**: `http://archive.ubuntu.com/ubuntu/dists/noble/main/installer-amd64/current/legacy-images/netboot/netboot.tar.gz`

**Parámetros de arranque**: `ip=dhcp`

###  Importante: Ubuntu Desktop vs Server

Hay **dos tipos** de ISOs de Ubuntu con métodos de arranque diferentes:

| Tipo | Patrón de nombre de ISO | Directorio | Método de arranque | ¿Netboot? |
|------|------------------|-----------|-------------|----------|
| **Desktop/Live** | `ubuntu-*-desktop-*.iso` | `/casper/` | casper con `iso-url=` |  No |
| **Server Installer** | `ubuntu-*-live-server-*.iso` (con `/install/`) | `/install/` | Netboot |  Sí |

**Ubuntu Desktop** (`/casper/`):
- Contiene OS live completo
- Usa arranque casper con `iso-url=`, que descarga el ISO entero en la RAM del cliente (consulta [Requisitos de memoria de los ISOs live casper](#requisitos-de-memoria-de-los-isos-live-casper))
- Sin soporte netboot

**Ubuntu Server Installer** (`/install/`):
- Instalador de red mínimo
- Requiere archivos netboot
- Descarga paquetes durante la instalación
- Mucho más eficiente

## Requisitos de memoria de los ISOs live casper

Ubuntu Desktop y sus variantes, el instalador live de Ubuntu Server, Linux Mint, Pop!_OS, elementary OS y Zorin OS arrancan todos mediante casper, el sistema de arranque live de Ubuntu. Arrancadas por red, estas imágenes necesitan mucha memoria en el cliente, porque el ISO entero se descarga en RAM.

### Cómo arrancan las imágenes casper por defecto

Tras la extracción, una imagen casper usa el método de arranque **Kernel/Initrd**, y su perfil de distribución aporta esta línea de comandos:

```
boot=casper initrd=initrd ds=nocloud ip=dhcp root=/dev/ram0 iso-url=http://<server>:8080/isos/<image>.iso
```

1. iPXE carga el kernel y el initrd extraídos desde Bootimus.
2. casper, que se ejecuta desde el initrd, descarga el ISO completo con un único `wget` y lo guarda en el sistema de archivos raíz del initramfs, que reside en RAM.
3. casper monta el archivo descargado en loop e inicia el sistema live desde él. El ISO permanece en RAM durante toda la sesión live o la instalación.

La extracción no reduce esta descarga: el cliente obtiene el ISO entero, una sola vez.

`root=/dev/ram0` está ahí por esa descarga. Cuando la línea de comandos tiene un argumento `root=`, el kernel crea la raíz del initramfs como ramfs, que no tiene límite de tamaño. Sin él usa tmpfs, que se detiene en la mitad de la RAM de la máquina. Las instrucciones de netboot de Ubuntu pasan el mismo argumento. Añaden además `ramdisk_size=`, que solo afecta al antiguo dispositivo de bloques RAM disk y aquí no hace falta.

### Cuánta memoria necesita el cliente

El ISO ocupa la RAM con su tamaño completo durante toda la sesión, junto al initrd descomprimido y a todo lo que el sistema live o el instalador necesita para sí mismo. No hay una fórmula exacta, porque esa última parte depende de la distribución y de lo que hagas en la sesión. Como punto de partida, el cliente debería tener el tamaño del ISO más la memoria que la distribución pide para funcionar en modo live.

El caso del [issue #283](https://github.com/garybowers/bootimus/issues/283), un ISO de Linux Mint de 3,3 GB en una máquina con 8 GB de RAM, deja unos 4 GB para el sistema live y debería caber.

Si el ISO no cabe, el cliente se queda sin memoria durante la descarga o más adelante en la sesión, y puede que no diga por qué. Da más RAM al cliente o a la máquina virtual, arranca un ISO más pequeño o usa el [método de arranque NFS](#cuando-el-iso-no-cabe-en-ram-el-método-de-arranque-nfs) descrito más abajo.

### Síntoma: "No space left on device"

El cliente carga el kernel y el initrd con normalidad. Después `wget` muestra su progreso mientras descarga el ISO y se detiene a mitad de camino con:

```
No space left on device
```

El sistema live no arranca. En el issue #283 ocurrió al 94 % de un ISO de 3,3 GB en una máquina de 8 GB. El mensaje no significa que haya un disco lleno, ni en el cliente ni en el servidor Bootimus.

**Causa**: La línea de comandos del kernel no tiene argumento `root=`. Por eso la raíz del initramfs es un tmpfs limitado a la mitad de la RAM del cliente, y el ISO junto con el initrd descomprimido no cabe en esa mitad. Se llega ahí de dos maneras:

- La imagen se extrajo con una versión de Bootimus entre la v0.1.27 y la v0.1.82. A sus perfiles casper les faltaba `root=/dev/ram0`. Bootimus guarda la línea del perfil en los **parámetros de arranque** de la imagen al extraerla y sigue usando la línea guardada, así que actualizar Bootimus no cambia una imagen ya extraída.
- La imagen tiene **parámetros de arranque** personalizados sin argumento `root=`.

**Solución**: pon `root=/dev/ram0` en la línea de comandos de la imagen. Cualquiera de las dos vías sirve:

- Haz click en la imagen para abrir sus propiedades, pon en **Boot Parameters** la línea de abajo y haz click en **Save Properties**. Funciona con cualquier versión.

  ```
  boot=casper initrd=initrd ds=nocloud ip=dhcp root=/dev/ram0 iso-url={{BASE_URL}}/isos/{{FILENAME}}
  ```

- Actualiza Bootimus, o solo los perfiles de distribución (consulta [Actualizar perfiles](distro-profiles.md#actualizar-perfiles)), a una versión cuyos perfiles casper incluyan `root=/dev/ram0`. Después abre las propiedades de la imagen y haz click en **Re-detect** junto a **Boot Parameters**, o vuelve a extraer la imagen. Ambas cosas sustituyen la línea guardada por la actual del perfil y descartan los parámetros de arranque personalizados. Mediante la API:

  ```bash
  curl -H "Authorization: Bearer $TOKEN" -X POST "http://localhost:8081/api/images/redetect?filename=ubuntu-24.04.4-desktop-amd64.iso"
  ```

### Cuando el ISO no cabe en RAM: el método de arranque NFS

Con el método de arranque **NFS Mount** el cliente sigue cargando por HTTP el kernel y el initrd extraídos de la imagen, pero después casper monta el contenido extraído del ISO desde el servidor NFS integrado en Bootimus en lugar de descargar el ISO. Los archivos se leen del servidor cuando el sistema live los necesita, así que el ISO nunca se copia en la RAM del cliente. Bootimus arranca la imagen con:

```
initrd=initrd root=/dev/nfs boot=casper netboot=nfs nfsroot=<server>:/<image name>/iso,vers=3,tcp,port=2049,mountport=2049,nolock ip=dhcp
```

**Requisitos previos**:
- El servidor NFS integrado está habilitado. Por defecto está desactivado: arranca Bootimus con `--nfs-enabled`, o define `nfs_enabled: true` en `bootimus.yaml`.
- Los clientes pueden alcanzar el puerto NFS, `2049/tcp` salvo que lo cambies con `--nfs-port` (`nfs_port` en `bootimus.yaml`), junto con los puertos habituales de TFTP y HTTP.
- La imagen está extraída. La extracción desempaqueta todo el contenido del ISO en `<image name>/iso/` junto al ISO, y ese directorio es el que monta el cliente, así que el servidor necesita espacio en disco para él.

**Pasos**:
1. Reinicia Bootimus con el servidor NFS habilitado.
2. En la pestaña **Images**, extrae la imagen si aún no lo está.
3. Haz click en la imagen para abrir sus propiedades, pon **Boot Method** en **NFS Mount** (en la interfaz en español, **Método de arranque** y **Montaje NFS**) y haz click en **Save Properties** (**Guardar propiedades**).
4. Arranca el cliente. iPXE muestra `Using NFS root (streamed, low memory)...` cuando la imagen arranca de este modo.

El método de arranque también se puede definir mediante la API:

```bash
curl -H "Authorization: Bearer $TOKEN" -X POST http://localhost:8081/api/images/boot-method \
  -H "Content-Type: application/json" \
  -d '{"filename": "ubuntu-24.04.4-desktop-amd64.iso", "boot_method": "nfs"}'
```

**Limitaciones**:
- El método de arranque NFS siempre arranca con `boot=casper`, así que solo sirve para imágenes casper. No se ha probado con Linux Mint; pruébalo en una máquina antes de depender de él.
- El cliente lee del servidor mientras el sistema live esté en ejecución. El servidor debe seguir accesible durante toda la sesión, no solo durante el arranque.
- La línea de comandos anterior es fija. Los **parámetros de arranque** de la imagen y el archivo de autoinstalación que tenga asociado no se aplican con este método de arranque.
- El recurso compartido es de solo lectura pero sin autenticación: una vez habilitado el servidor NFS, cualquier host que alcance el puerto puede leer el directorio de almacenamiento de ISOs.
- No está soportado para clientes con Secure Boot. Consulta la [guía de Secure Boot](secure-boot.md).

### `fetch=` es para Debian Live, no para casper

casper no tiene parámetro `fetch=`. Sus fuentes de red son `url=` e `iso-url=`, que se comportan igual y descargan el ISO entero como se describe arriba, y los montajes NFS o CIFS.

`fetch=` pertenece a live-boot de Debian (`boot=live`). Los perfiles de Debian, Kali Linux, Parrot OS y Tails lo usan. Cuando la extracción encuentra el squashfs de la imagen, esas imágenes arrancan con:

```
initrd=initrd boot=live priority=critical fetch={{SQUASHFS}}
```

`{{SQUASHFS}}` se sustituye por la URL del `filesystem.squashfs` extraído (consulta [Placeholders](distro-profiles.md#placeholders)), así que el cliente descarga el squashfs en lugar del ISO entero.

Las versiones de Bootimus anteriores a la v0.1.62 también daban a los perfiles casper una línea `fetch=`. casper la ignoraba, y se ha eliminado. Si una imagen extraída con una de esas versiones todavía muestra `fetch=` en sus **parámetros de arranque**, sustitúyelos como se describe más arriba en "No space left on device".

## Distribuciones soportadas

### Totalmente probadas

| Distribución | Extracción de kernel | Netboot | Notas |
|--------------|-------------------|---------|-------|
| **Arch Linux** |  Sí |  N/A | `/arch/boot/x86_64/vmlinuz-linux` |
| **Fedora Workstation** |  Sí |  N/A | `/isolinux/vmlinuz` |
| **Rocky Linux** |  Sí |  N/A | `/isolinux/vmlinuz` |
| **Debian (installer)** |  Sí |  Sí | `/install/vmlinuz` + netboot |
| **Debian Live** |  Sí |  No | `/live/vmlinuz` |
| **Ubuntu Desktop** |  Sí |  No | `/casper/vmlinuz`; ISO entero descargado en RAM |
| **Ubuntu Server** |  Sí |  Sí | `/install/vmlinuz` + netboot |
| **Pop!_OS** |  Sí |  No | `/casper/vmlinuz` |
| **TrueNAS SCALE** |  Sí |  No | 25.10.2.1: instalación y arranque desde disco en QEMU UEFI; descarga de la ISO completa |
| **Proxmox VE** |  Sí |  No | `/boot/linux26` + `/boot/initrd.img` |
| **openSUSE** |  Sí |  N/A | `/boot/x86_64/loader/linux` |
| **NixOS** |  N/A |  N/A | Sanboot |

### Patrones de detección

Bootimus detecta distribuciones escaneando patrones de archivos específicos:

**Arch Linux**:
```
/arch/boot/x86_64/vmlinuz-linux
/arch/boot/x86_64/initramfs-linux.img
```

**Fedora/RHEL/Rocky**:
```
/isolinux/vmlinuz
/isolinux/initrd.img
```

**Ubuntu Desktop (casper)**:
```
/casper/vmlinuz or /casper/vmlinuz.efi
/casper/initrd or /casper/initrd.gz or /casper/initrd.lz
/casper/filesystem.squashfs
```

**Ubuntu Server Installer**:
```
/install/vmlinuz or /install.amd/vmlinuz
/install/initrd.gz or /install.amd/initrd.gz
```

**Debian Installer**:
```
/install/vmlinuz or /install.amd/vmlinuz
/install/initrd.gz or /install.amd/initrd.gz
```

**TrueNAS SCALE**:
```
/vmlinuz
/initrd.img
/live/filesystem.squashfs
/TrueNAS-SCALE.update
```

Bootimus reconoce SCALE por el archivo `TrueNAS-SCALE.update` y selecciona un perfil específico. Extraiga el kernel/initrd como de costumbre: el perfil descarga la ISO completa y la monta en `/cdrom` para el instalador. La ISO no se modifica. El instalador debe incluir systemd 254 o posterior.

Verificado con SCALE 25.10.2.1 en QEMU UEFI con 8 GiB de RAM: instalación en un disco virtual nuevo y arranque posterior desde él. La ISO completa permanece en RAM durante la instalación. Otras versiones, hardware físico y Secure Boot no se han probado. Este perfil no cubre TrueNAS CORE, basado en FreeBSD.

Vuelva a extraer las imágenes ya extraídas para sustituir los antiguos parámetros de Debian. Después revise los parámetros de arranque personalizados.

**Proxmox VE**:
```
/boot/linux26
/boot/initrd.img
```

## Solución de problemas

### Falló la extracción

**Síntomas**: error "Extraction failed" en el panel admin

**Causas comunes**:
1. **ISO corrupto**: Re-descarga el ISO
2. **ISO no soportado**: Comprueba si la distribución está soportada
3. **Espacio en disco**: Asegura espacio suficiente para la extracción
4. **Permisos**: Revisa los permisos de archivo en el directorio de datos

**Debugueo**:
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

### Falló la descarga netboot

**Síntomas**: error "Netboot download failed"

**Causas comunes**:
1. **Conectividad de red**: No se puede alcanzar los mirrors de Debian/Ubuntu
2. **URL cambió**: La URL del mirror puede haberse actualizado
3. **Falló la extracción del tarball**: Descarga corrupta

**Soluciones**:
```bash
# Test mirror connectivity
curl -I https://deb.debian.org/debian/dists/trixie/main/installer-amd64/current/images/netboot/netboot.tar.gz

# Check server logs
docker logs bootimus | grep -i netboot

# Manually verify netboot URL
wget http://archive.ubuntu.com/ubuntu/dists/noble/main/installer-amd64/current/legacy-images/netboot/netboot.tar.gz
tar -tzf netboot.tar.gz | grep vmlinuz
```

### El menú de arranque muestra el tipo de imagen incorrecto

**Síntomas**: La imagen muestra el badge "[kernel]" pero no arranca con el método kernel

**Causa**: Base de datos y filesystem desincronizados

**Solución**:
```bash
# Re-extract kernel/initrd
curl -u admin:password -X POST http://localhost:8081/api/images/extract \
  -H "Content-Type: application/json" \
  -d '{"filename": "ubuntu-24.04.iso"}'

# Or re-scan ISOs
curl -u admin:password -X POST http://localhost:8081/api/scan
```

### El arranque de un ISO live se detiene con "No space left on device"

**Síntomas**: Un ISO live de Ubuntu, Linux Mint u otro basado en casper carga su kernel e initrd, y después `wget` falla a mitad de la descarga del ISO con "No space left on device"

**Causa**: La línea de comandos del kernel de la imagen no tiene argumento `root=`. Por eso la raíz del initramfs, donde casper descarga el ISO, es un tmpfs limitado a la mitad de la RAM del cliente. Afecta a las imágenes extraídas con Bootimus v0.1.27 a v0.1.82 y a los parámetros de arranque personalizados sin `root=`. El mensaje no tiene que ver con el espacio en disco del servidor.

**Solución**:
1. Añade `root=/dev/ram0` a los **parámetros de arranque** de la imagen, o actualiza Bootimus y haz click en **Re-detect** en las propiedades de la imagen para cargar la línea actual del perfil
2. Si el cliente no tiene RAM suficiente para contener el ISO, cambia la imagen al método de arranque **NFS Mount**

Consulta [Requisitos de memoria de los ISOs live casper](#requisitos-de-memoria-de-los-isos-live-casper) para más detalles.

### Netboot requerido pero sin botón de descarga

**Síntomas**: La imagen muestra "Netboot Required" pero sin botón de descarga

**Causa**: URL netboot no configurada o falló la detección

**Solución**:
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

## Siguientes pasos

-  Mira la [Guía de la consola admin](admin.md) para gestionar imágenes
-  Lee la [Guía de despliegue](deployment.md) para configuración de almacenamiento
-  Configura el [servidor DHCP](dhcp.md) para arranque PXE
-  Configura la [Gestión de clientes](clients.md) para control de acceso
