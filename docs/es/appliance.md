# Appliance de Bootimus

Una imagen de Alpine Linux lista para usar que arranca directamente en un servidor Bootimus operativo. Escríbela en un USB o conéctala a una máquina virtual, conéctala a la red en la que están tus clientes y podrán arrancar por PXE desde ella sin cambios en tu servidor DHCP.

## Qué lleva dentro

- **Alpine Linux 3.24** con el kernel `linux-lts` y firmware para las tarjetas de red cableada Realtek y Broadcom más comunes
- **Bootimus** con su base de datos SQLite integrada, con proxyDHCP y el servidor SMB de Windows activados
- **Herramientas de ejecución que usa Bootimus**: `smbd` (Samba) para instalaciones de Windows, `wimlib-imagex` para parchear `boot.wim` e inyectar drivers, `bsdtar` como alternativa para extraer ISOs, `7z` para archivos de drivers e `ipmitool` para serial-over-LAN de la BMC
- **Servidor OpenSSH** para administración remota con autenticación por clave
- **Redimensionado en el primer arranque**: la partición raíz y el sistema de archivos crecen hasta ocupar el disco en el que esté la imagen, sea cual sea

## Descargar una imagen precompilada

Cada [release de GitHub](https://github.com/garybowers/bootimus/releases) incluye imágenes del appliance para amd64 y arm64. Elige el archivo según cómo lo vayas a ejecutar:

| Archivo | Úsalo para |
| --- | --- |
| `bootimus-appliance-<version>-<arch>.img.xz` | Escribirlo en un USB o en un disco físico (imagen raw comprimida) |
| `bootimus-appliance-<version>-<arch>.qcow2` | Proxmox VE, KVM/libvirt y otros hipervisores basados en QEMU |
| `bootimus-appliance-<version>-<arch>.vmdk` | VMware Workstation, VMware Fusion y VirtualBox |

El archivo `SHA256SUMS` de la release también cubre las imágenes del appliance: `sha256sum -c --ignore-missing SHA256SUMS`.

| Arquitectura | Firmware |
| --- | --- |
| amd64 | BIOS legacy y UEFI |
| arm64 | Solo UEFI |

El gestor de arranque del propio appliance no está firmado, así que desactiva Secure Boot en la máquina física o virtual que ejecuta el appliance. Esto solo afecta al appliance en sí: los clientes que arranca por red pueden seguir usando Secure Boot mediante el conjunto de bootloaders `secureboot-official` (consulta la [guía de Secure Boot](secure-boot.md)).

Todas las imágenes ocupan 2 GiB. Necesita al menos 1 GiB de RAM; con 2 GiB va más holgado al extraer ISOs grandes.

## Escribir en un USB

Usa un USB de al menos 4 GB. Se borra todo su contenido y, en el primer arranque, el appliance ocupa el USB entero para almacenar ISOs.

[balenaEtcher](https://etcher.balena.io) escribe el `.img.xz` directamente. Rufus y otras herramientas pueden necesitar que primero extraigas el `.img` (7-Zip en Windows, `xz -d` en Linux y macOS).

Con `dd` en Linux, **comprueba con cuidado el dispositivo de destino**; `dd` sobrescribe sin preguntar:

```bash
lsblk
xz -dc bootimus-appliance-<version>-amd64.img.xz | sudo dd of=/dev/sdX bs=4M conv=fsync status=progress
```

Arranca la máquina de destino desde el USB con su menú de arranque puntual, o sube el USB en su orden de arranque. Desactiva Secure Boot antes.

## Ejecutar como máquina virtual

El adaptador de red de la máquina virtual debe estar en modo **bridged** (puente) sobre la red que usan tus clientes PXE. Las redes NAT y host-only no transportan los broadcasts DHCP a los que responde proxyDHCP.

Amplía el disco virtual antes del primer arranque (o en cualquier momento posterior) para dejar sitio a los ISOs. El appliance hace crecer su sistema de archivos raíz hacia el nuevo espacio en el siguiente arranque.

### Proxmox VE

Copia el `.qcow2` al host de Proxmox y luego:

```bash
qm create 9000 --name bootimus --memory 2048 --cores 2 --ostype l26 \
  --net0 virtio,bridge=vmbr0 --scsihw virtio-scsi-pci --serial0 socket
qm disk import 9000 bootimus-appliance-<version>-amd64.qcow2 local-lvm
qm set 9000 --scsi0 local-lvm:vm-9000-disk-0 --boot order=scsi0
qm disk resize 9000 scsi0 64G
qm start 9000
```

Sustituye `9000`, `vmbr0` y `local-lvm` por un ID de VM libre, el bridge de tu LAN y tu almacenamiento. El firmware SeaBIOS por defecto funciona. Para UEFI, añade `--bios ovmf` a `qm create` y ejecuta `qm set 9000 --efidisk0 local-lvm:1,efitype=4m,pre-enrolled-keys=0` después de la línea `qm disk import`, lo que mantiene Secure Boot desactivado. Al añadir el disco EFI solo después de la importación, la imagen importada sigue siendo `vm-9000-disk-0`, el nombre que espera el comando siguiente. El banner de consola aparece en la consola VGA y en la consola serie (`qm terminal 9000`).

### KVM con libvirt

```bash
sudo cp bootimus-appliance-<version>-amd64.qcow2 /var/lib/libvirt/images/bootimus.qcow2
sudo qemu-img resize /var/lib/libvirt/images/bootimus.qcow2 64G
sudo virt-install --name bootimus --memory 2048 --vcpus 2 --osinfo linux2022 --import \
  --disk /var/lib/libvirt/images/bootimus.qcow2,bus=virtio \
  --network bridge=br0,model=virtio \
  --graphics none --console pty,target_type=serial
```

`br0` debe ser un bridge del host en la red PXE. Añade `--boot uefi` para arrancar con OVMF en lugar de SeaBIOS.

### VMware Workstation y Fusion

El `.vmdk` es un disco sparse monolítico que VMware conecta tal cual.

1. Crea una máquina virtual nueva con el asistente personalizado y elige instalar el sistema operativo más tarde.
2. Sistema operativo invitado: **Linux**, versión **Other Linux 6.x kernel 64-bit** (o la entrada de Linux de 64 bits más parecida).
3. En el paso del disco elige **Use an existing virtual disk** y selecciona el `.vmdk`. Mantén el formato existente si VMware ofrece convertirlo.
4. Configura el adaptador de red en **Bridged**.
5. Antes del primer arranque, amplía el disco en **Virtual Machine Settings → Hard Disk → Expand**.

Tanto el firmware BIOS como el UEFI funcionan para amd64. La imagen arm64 es solo UEFI.

### VirtualBox

1. Crea una máquina virtual nueva de tipo **Linux**, versión **Other Linux (64-bit)**, y sin disco duro.
2. En **Settings → Storage**, añade el `.vmdk` a la controladora SATA.
3. En **Settings → Network**, conecta el adaptador 1 a **Bridged Adapter**.
4. Opcionalmente marca **Settings → System → Enable EFI**; ambos tipos de firmware funcionan.

VirtualBox no puede redimensionar discos VMDK. Para dar más espacio al appliance, clona el disco a VDI y redimensiona ese en su lugar:

```bash
VBoxManage clonemedium disk bootimus-appliance-<version>-amd64.vmdk bootimus.vdi --format VDI
VBoxManage modifymedium disk bootimus.vdi --resize 65536
```

Después conecta `bootimus.vdi` en lugar del `.vmdk`.

## Primer arranque

1. GRUB espera tres segundos y luego inicia Alpine. Los mensajes de arranque van tanto a la pantalla como al primer puerto serie.
2. Alpine levanta `eth0` con DHCP.
3. El servicio `bootimus-firstboot` hace crecer la partición raíz y el sistema de archivos hacia cualquier espacio sin usar del disco.
4. Bootimus se inicia. En su primer inicio crea el usuario `admin` con una contraseña aleatoria; el appliance guarda esa contraseña en `/var/lib/bootimus/admin-password.txt` (legible solo por root).
5. La consola muestra un banner como este, en pantalla y en la consola serie:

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

6. Abre la UI de administración desde otra máquina de la red e inicia sesión como `admin` con esa contraseña. Cámbiala con **Reset Password** en la página **Users**.
7. Sube o escanea ISOs. Se guardan en `/var/lib/bootimus/isos` y se sirven a los clientes PXE de inmediato.

El banner se regenera en cada arranque y se vuelve a mostrar tras cada inicio de sesión por consola o SSH (ejecuta `bootimus-info` para mostrarlo en cualquier momento). La línea de la contraseña aparece mientras exista `admin-password.txt`. Una vez hayas guardado la contraseña en un lugar seguro, ejecuta `bootimus-info --forget-password`, que borra el archivo y quita la línea del banner de consola al instante. Si borras el archivo a mano, la línea sigue en la pantalla previa al inicio de sesión hasta el siguiente arranque o reinicio del servicio. La contraseña generada también queda registrada en `/var/log/bootimus.log`, que solo root puede leer, así que cámbiala después de tu primer inicio de sesión. Si la pierdes, restablécela desde la consola con `bootimus user set-password admin`.

## Iniciar sesión en el appliance

- **Consola**: inicia sesión como `root`. No hay contraseña en la consola local (pantalla o puerto serie) hasta que establezcas una con `passwd`. Por tanto, cualquiera con acceso físico o a la consola del hipervisor tiene root, como en la mayoría de appliances.
- **SSH**: `sshd` escucha en el puerto 22 y solo acepta autenticación por clave para root. Añade primero tu clave pública a `/root/.ssh/authorized_keys` desde la consola.

Las shells de login cargan `/etc/conf.d/bootimus`, así que los comandos de la CLI de Bootimus como `bootimus user list` o `bootimus user set-password admin` funcionan contra la base de datos del appliance sin flags adicionales.

## Disposición del disco y redimensionado

La imagen usa una tabla de particiones GPT:

| Partición | Tamaño | Contenido |
| --- | --- | --- |
| 1 | 1 MiB | Partición de arranque BIOS (GRUB para BIOS legacy) |
| 2 | 256 MiB | Partición de sistema EFI, FAT32, etiqueta `BOOTIMUS`, montada en `/boot/efi` |
| 3 | Resto del disco | Sistema de archivos raíz ext4, etiqueta `bootimus`: Alpine más `/var/lib/bootimus` |

En cada arranque, `bootimus-firstboot` comprueba si hay espacio sin usar después de la partición 3. Si lo hay, ejecuta `growpart`, que además mueve la cabecera GPT de respaldo al nuevo final del disco, y luego hace crecer el sistema de archivos ext4 en caliente con `resize2fs`. Eso cubre ambos casos:

- **USB o disco más grande que la imagen**: se usa el dispositivo entero desde el primer arranque.
- **Disco virtual ampliado más tarde**: apaga, amplía el disco en el hipervisor y vuelve a arrancar. Si el hipervisor puede ampliar el disco con la VM en marcha, ejecuta `rc-service bootimus-firstboot restart` en lugar de reiniciar.

El log de consola muestra el tamaño resultante (`Root filesystem size: ... MiB`), y la línea **Storage** del banner muestra el espacio libre.

## Red

`/etc/network/interfaces` configura DHCP en `eth0`. Para una dirección estática, sustituye la estrofa `dhcp`:

```
auto eth0
iface eth0 inet static
    address 192.168.1.10/24
    gateway 192.168.1.1
```

y pon tu servidor DNS en `/etc/resolv.conf`. Aplícalo con `rc-service networking restart && rc-service bootimus restart`.

Al arrancar, el appliance le indica a Bootimus qué dirección anunciar a los clientes PXE: la dirección IPv4 de la interfaz que tiene la ruta por defecto, o la primera interfaz con dirección cuando no hay ruta por defecto. Define `BOOTIMUS_SERVER_ADDR` o `BOOTIMUS_BIND_INTERFACE` en `/etc/conf.d/bootimus` para elegirla tú mismo en máquinas con más de una red. Si el appliance no tiene dirección IPv4 cuando arranca Bootimus, por ejemplo porque el cable se conectó tarde o el servidor DHCP tardó en responder, Bootimus se reinicia solo en cuanto aparece una dirección.

## Configuración

`/etc/conf.d/bootimus` contiene la configuración de Bootimus como variables de entorno. Cada una se corresponde con un flag de `bootimus serve` (ejecuta `bootimus serve --help` para ver la lista completa):

| Variable | Valor por defecto en el appliance | Propósito |
| --- | --- | --- |
| `BOOTIMUS_DATA_DIR` | `/var/lib/bootimus` | ISOs, archivos de arranque, base de datos SQLite, estado de Samba |
| `BOOTIMUS_PROXY_DHCP_ENABLED` | `true` | Responder a las peticiones PXE junto a tu servidor DHCP existente |
| `BOOTIMUS_WINDOWS_SMB_ENABLED` | `true` | Ejecutar `smbd` para instalaciones desatendidas de Windows |
| `BOOTIMUS_HTTP_PORT` | `8080` | Puerto HTTP de PXE |
| `BOOTIMUS_ADMIN_PORT` | `8081` | Puerto de la UI de administración |
| `BOOTIMUS_TFTP_PORT` | `69` | Puerto TFTP |
| `BOOTIMUS_SERVER_ADDR` | detectado | Dirección anunciada a los clientes PXE |
| `BOOTIMUS_BIND_INTERFACE` | sin definir | Vincular todos los listeners a una sola interfaz |
| `BOOTIMUS_ADMIN_TLS_ENABLED` | sin definir | Servir la UI de administración por HTTPS con un certificado autofirmado |

Aplica los cambios con `rc-service bootimus restart`. El servicio se ejecuta bajo `supervise-daemon`, que reinicia Bootimus si termina, y registra en `/var/log/bootimus.log` (se mueve a `bootimus.log.1` al iniciarse el servicio si el registro supera 10 MiB).

## Instalaciones de Windows por SMB

Bootimus inicia y gestiona su propio `smbd`; no hay un servicio Samba aparte ni un `/etc/samba/smb.conf` que editar. Bootimus escribe su configuración en `/var/lib/bootimus/smb/smb.conf` y añade un recurso compartido de invitado de solo lectura por cada imagen de Windows que prepares con **Patch SMB** en las propiedades de la imagen en la página **Images**. Los clientes Windows siempre se conectan por el puerto 445. Consulta [Images](images.md) y [Auto-install](auto-install.md) para el flujo de trabajo de Windows.

## Salvedades

- **Solo red cableada.** No se incluye firmware de Wi-Fi, y de todos modos PXE por Wi-Fi no es práctico.
- **Coexistencia de proxyDHCP.** Si algo más en la red ya anuncia archivos de arranque PXE (dnsmasq, un servidor WDS de Windows, otro Bootimus), los dos proxies competirán. Define `BOOTIMUS_PROXY_DHCP_ENABLED=false` o apaga el otro.
- **El appliance tiene estado.** Los ISOs, los clientes, la configuración y la base de datos viven en el disco del appliance. Usa **Download Backup** en Settings con regularidad, sobre todo si lo ejecutas desde un USB.
- **Actualizar.** Una nueva release no actualiza en el sitio un appliance existente. O bien copias el nuevo binario `bootimus-linux-<arch>` de la release sobre `/usr/local/bin/bootimus` y ejecutas `rc-service bootimus restart`, o bien arrancas una imagen nueva y restauras una copia de seguridad. `apk upgrade` actualiza los paquetes de Alpine; las actualizaciones del kernel siguen funcionando porque GRUB siempre carga `/boot/vmlinuz-lts` y `/boot/initramfs-lts`.

## Compilar la imagen tú mismo

Requisitos en el host de compilación:

- Linux con Docker capaz de ejecutar contenedores `--privileged` y dispositivos loop
- Go (la versión de `go.mod`) para compilar Bootimus
- Unos 4 GB de espacio libre en disco

```bash
make appliance          # the host's architecture
make appliance-amd64
make appliance-arm64
```

Cada compilación deja tres archivos en `appliance/build/`:

- `bootimus-appliance-<version>-<arch>.img` (imagen de disco raw)
- `bootimus-appliance-<version>-<arch>.qcow2` (qcow2 comprimido)
- `bootimus-appliance-<version>-<arch>.vmdk` (VMDK sparse monolítico)

La compilación se ejecuta en un contenedor `alpine` privilegiado. Instala paquetes desde el mirror de Alpine por HTTPS y los verifica con las claves de firma de Alpine; el host solo necesita Docker. Compilar para la otra arquitectura requiere `qemu-user-static` y `binfmt_misc` en el host, o compilar en una máquina nativa. Si `bootimus-linux-<arch>` ya existe en la raíz del repositorio (de `make binaries`), la compilación lo reutiliza en lugar de compilar.

Opciones de `appliance/build.sh`, pasadas como variables de entorno:

| Variable | Valor por defecto | Propósito |
| --- | --- | --- |
| `IMAGE_SIZE_BYTES` | `2147483648` (2 GiB) | Tamaño de la imagen; al menos 1 GiB. El appliance crece hasta ocupar su disco de todos modos, así que rara vez hace falta cambiarlo. |
| `ALPINE_BRANCH` | `v3.24` | Rama de release de Alpine |
| `ALPINE_MIRROR` | `https://dl-cdn.alpinelinux.org/alpine` | Mirror de Alpine; debe ser `https://` |
| `VERSION` | contenido de `VERSION` | Versión incrustada en el binario y en los nombres de archivo |

Para probar una imagen amd64 en QEMU, ejecuta `make test-appliance` (UEFI; añade `APPLIANCE_FIRMWARE=bios` para SeaBIOS). Arranca sobre un disco copy-on-write de 16 GiB para que la imagen compilada no se toque, y redirige la UI de administración a `http://localhost:18081`. `make test-appliance-boot` ejecuta la comprobación headless que CI ejecuta en cada cambio del appliance: arranca la imagen raw con UEFI y la qcow2 con BIOS, cada una dos veces: primero sobre un disco de 8 GiB y luego otra vez tras ampliar ese disco a 12 GiB. En cada arranque inicia sesión con la contraseña del banner de consola y comprueba que el sistema de archivos raíz ha crecido. CI también compila la imagen arm64 y la arranca del mismo modo con UEFI.

## Personalizar

- **`appliance/mkimage.sh`** se ejecuta dentro del contenedor de compilación: particionado, la lista de paquetes de Alpine, GRUB y la conversión a qcow2 y VMDK. Añade paquetes a la lista de `apk add` aquí.
- **`appliance/setup.sh`** se ejecuta dentro del nuevo sistema de archivos raíz: servicios, consola serie, nombre de host.
- **`appliance/overlay/`** se copia tal cual al sistema de archivos raíz:
  - `etc/conf.d/bootimus`: configuración de Bootimus
  - `etc/init.d/bootimus`, `etc/init.d/bootimus-firstboot`: los servicios de OpenRC
  - `etc/network/interfaces`: configuración de red
  - `etc/profile.d/bootimus-motd.sh` y `usr/local/bin/bootimus-info`: el banner de login y de consola

Vuelve a ejecutar `make appliance` tras cualquier cambio.
