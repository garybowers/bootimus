# Kubernetes

Bootimus puede arrancar equipos por red en un sistema operativo hecho para Kubernetes. Hay dos formas de usarlo, ambas en la página **Kubernetes**:

- **Sidero Omni**: pega el enlace PXE que te da Omni y elige equipos. Se unen a Omni por sí solos, y Omni hace el resto.
- **Tus propios clústeres**: sube las configuraciones de máquina que creaste para Talos Linux o Flatcar Container Linux, y Bootimus da a cada equipo la que le corresponde.

Bootimus solo arranca los equipos. No crea, actualiza ni vigila clústeres.

## Imágenes de nodo

Una **imagen de nodo** es el kernel y el initramfs que arrancan los equipos. Bootimus guarda su propia copia, así que los equipos pueden arrancar aunque el origen esté sin conexión.

**Add Node Image** ofrece dos formas de añadir una:

| Pestaña | Para | Qué escribes |
|---------|------|--------------|
| **PXE link** | Omni, o cualquier imagen de Talos de una Image Factory | El enlace. Bootimus lee de él la versión, el tipo de procesador y la factory, y empieza la descarga |
| **Other image** | Clústeres con tus propias configuraciones | El proveedor (Talos o Flatcar), una versión y un ID de schematic o un canal de publicación. Después haz clic en **Download** |

Las descargas se hacen en segundo plano: puedes salir de la página, y la barra de título muestra su progreso. La columna **State** indica si una imagen se está descargando, está lista o ha fallado, y por qué.

Los enlaces funcionan con equipos Intel y AMD de 64 bits (amd64) y con equipos ARM (arm64), también con una factory que alojes tú. Las imágenes añadidas en **Other image** son para amd64.

## Arrancar equipos en Sidero Omni

> **Aún no se ha probado con una cuenta real de Omni.** En máquinas virtuales, con BIOS y con UEFI, una imagen real de Talos v1.15.0 arrancó y se conectó a un sustituto de Omni. Si usas Omni, [cuéntanos cómo te fue](https://github.com/garybowers/bootimus/issues).

### Antes de empezar

- Los equipos tienen que poder conectarse a Omni, normalmente por Internet. La imagen viene de Bootimus, pero el registro no funciona sin conexión.
- Desactiva Secure Boot en los equipos. Las imágenes Secure Boot aún no son compatibles, y Bootimus rechaza sus enlaces.
- Los equipos tienen que [arrancar por red desde Bootimus](dhcp.md).

### Pasos

1. En Omni, elige **Download Installation Media** y luego la versión de Talos, bare metal y el tipo de procesador de tus equipos. Copia el enlace llamado **PXE boot (iPXE script)**. Tiene este aspecto: `https://pxe.factory.talos.dev/pxe/<id>/v1.15.0/metal-amd64`.
2. En Bootimus, abre **Kubernetes**, haz clic en **Add Node Image** y pega el enlace. Si la factory tiene que crear antes la imagen, leer el enlace puede tardar hasta 2 minutos. La imagen ocupa unos 115 MB.
3. Cuando su estado sea **Ready**, haz clic en **Boot Machines**. Marca equipos que Bootimus conoce o escribe las direcciones MAC de otros. Puedes encender los equipos apagados con Wake-on-LAN.
4. Arranca los equipos desde la red, o reinícialos. Se registran en Omni y aparecen allí.
5. En Omni, añádelos a un clúster. Omni instala Talos en sus discos y los reinicia.

Si el estado no dice **Joins by itself: join token included**, el enlace no vino de Omni. Aun así puedes usar esa imagen en un clúster propio.

Solo los equipos que elijas arrancan en Omni. Bootimus rechaza un equipo que pertenece aquí a un clúster, está desactivado o tiene una instalación desatendida o un trabajo de imagen de disco pendiente o en curso, y muestra el motivo al lado. Una imagen que habías fijado para el próximo arranque de un equipo elegido se descarta.

### Qué significan los estados

**Omni Machines** muestra los equipos que elegiste:

| Estado | Significado |
|--------|-------------|
| **Waiting for network boot** | El equipo recibe la imagen la próxima vez que arranque desde la red |
| **Not started in time** | No arrancó en 24 horas, así que vuelve a recibir el menú de arranque normal. Haz clic en **Boot into Omni Again** |
| **Booted into Omni** | Bootimus envió la imagen completa. Busca el equipo en Omni |
| **Installed** | El equipo ha vuelto a arrancar desde la red. El menú de arranque inicia ahora primero su propio disco |

Bootimus no habla con Omni, así que estos estados solo muestran lo que ha visto el propio Bootimus.

- **Boot into Omni Again** repite el primer paso en el siguiente arranque por red. Omni decide qué pasa con el disco.
- **Mark Installed** hace que el equipo arranque desde su propio disco sin esperar a otro arranque por red. A partir de ahí Bootimus ya no le entrega la imagen.
- **Remove** deja de arrancar el equipo en Omni. En su siguiente arranque por red recibe el menú de arranque normal, o la imagen que le hayas fijado. Bootimus no inicia en él ninguna instalación ni trabajo de imagen de un perfil de despliegue. Un equipo ya registrado sigue en Omni hasta que lo quites allí.

### Con contraseña en el menú de arranque

Los equipos elegidos y los nodos de tus propios clústeres arrancan su imagen aunque el [menú de arranque esté bloqueado](../en/boot-passwords.md). Una vez instalado Talos, en un arranque por red reciben el menú bloqueado como cualquier otro equipo. Para que pasen a su propio disco sin nadie delante, activa **Default to local disk on the locked menu** y fija un tiempo de espera, o pon el disco como primer dispositivo de arranque.

### Si un equipo se reinicia demasiado pronto

Un equipo que se reinicia antes de que Omni haya instalado Talos no tiene nada en su disco desde lo que arrancar.

- **UEFI**: Bootimus no puede saber que el disco está vacío. Haz clic en **Boot into Omni Again** y reinicia el equipo.
- **BIOS**: el equipo vuelve a Omni por sí solo, hasta 24 horas después de que lo eligieras.

### Actualizar a una versión más reciente

Haz clic en **Update** junto a la imagen y pega un enlace nuevo. Los equipos siguen arrancando la copia anterior hasta que la nueva esté completa, y entonces se eliminan los archivos antiguos. El enlace nuevo tiene que ser para el mismo tipo de procesador y, si la imagen se une a Omni, venir también de Omni.

Esto cambia lo que los equipos arrancan desde la red. Los equipos ya instalados se actualizan en Omni.

### Mantener el enlace en secreto

**Quien tenga el enlace puede añadir equipos a tu cuenta de Omni.** Trátalo como una contraseña.

- Bootimus muestra que hay un token de unión, pero nunca el token, el enlace ni el ID de schematic de una imagen que se une por sí sola. Tampoco aparecen en los logs, el registro de auditoría ni los webhooks.
- En **Other image** escribes tú el ID de schematic. Hasta que la descarga demuestre que la imagen no contiene ajustes de unión, solo los administradores ven ese ID. Si los contiene, después ya no lo ve nadie. Por eso, para las imágenes de Omni usa el enlace.
- El token de unión se guarda en la base de datos de Bootimus, porque los equipos lo necesitan para arrancar. Mantén privadas la base de datos y sus copias de seguridad.
- Las credenciales del enlace, que usan algunas factories privadas, solo sirven para la descarga y nunca se guardan. Si reintentas más tarde, puede que Bootimus te pida pegar el enlace otra vez.
- Solo los equipos elegidos reciben el script de arranque y la imagen. Como con cualquier servidor PXE, un dispositivo de tu red que copie la dirección MAC de uno de esos equipos también podría obtenerlos, y con ellos el token de unión. Es posible hasta 24 horas después de elegir el equipo, aunque Talos ya esté instalado. Haz clic en **Mark Installed** cuando lo esté y Bootimus dejará de entregarlos de inmediato.

Si un enlace se filtra, sustituye el token de unión en Omni y luego actualiza la imagen con un enlace nuevo.

### Todavía no compatible

- Imágenes Secure Boot.
- La API de Omni. Bootimus no puede listar tus imágenes de Omni ni mostrar el estado de un equipo en Omni.
- Elegir equipos con reglas de inscripción, y comandos de línea de comandos.

## Tus propios clústeres

Aquí creas tú las configuraciones de máquina, por ejemplo con `talosctl gen config`, y Bootimus se las da a los equipos.

1. Añade una imagen de nodo y descárgala.
2. En **Clusters**, haz clic en **Add Cluster**. Elige la imagen de nodo y, si quieres, un disco de instalación predeterminado y parámetros de kernel adicionales.
3. Haz clic en **Configure** y pega o sube las configuraciones de control plane y worker: configuraciones de máquina de Talos (YAML) o Ignition (JSON) para Flatcar. **Load template** te da un esquema para rellenar.
4. En **Cluster Nodes**, elige el clúster y haz clic en **Add Node**. Escribe la dirección MAC y el rol. El disco de instalación y el parche de configuración son opcionales.
5. Arranca el equipo desde la red en las 24 horas siguientes. Arranca la imagen y obtiene su configuración de Bootimus.

En su siguiente arranque por red el equipo cuenta como instalado, y el menú de arranque inicia entonces primero su propio disco. **Reinstall** lo arranca otra vez en la imagen con su configuración.

Estos placeholders se rellenan para cada equipo, en las configuraciones y en el parche:

| Placeholder | Valor |
|-------------|-------|
| `{{MAC}}` | Dirección MAC |
| `{{HOSTNAME}}` | El nombre del cliente, o `node-` y los seis últimos caracteres de la dirección MAC |
| `{{INSTALL_DISK}}` | El disco de instalación del nodo, o el predeterminado del clúster |
| `{{CLUSTER_NAME}}` | Nombre del clúster |
| `{{SERVER_ADDR}}` | Dirección de Bootimus |

Para Talos, Bootimus también pone el nombre de host y el disco de instalación en la configuración. El parche es YAML que se combina sobre el resultado.

Una configuración solo se entrega a un equipo que hayas añadido, con una clave aleatoria válida durante 24 horas. Si Bootimus tiene un inventario de hardware del equipo, su UUID también tiene que coincidir. Las configuraciones contienen los secretos de tu clúster y se envían por HTTP sin cifrar, así que mantén privada la red de arranque.

Un equipo pertenece aquí a un clúster o arranca en Omni, nunca ambas cosas. Quítalo de uno antes de añadirlo al otro.

## Webhooks

Ambas formas envían los mismos eventos de webhook, que activas en **Settings → Webhook**: `node.approved` cuando eliges un equipo, `node.install_started` cuando ha cargado la imagen o su configuración, y `node.install_completed` en su siguiente arranque por red.

## Varias sedes

Las imágenes de nodo, los clústeres y los nodos no se copian a las [réplicas](multi-site.md). Arranca estos equipos desde el primario.

## API

| Método | Endpoint | Descripción |
|--------|----------|-------------|
| `GET` | `/api/node-images` | Listar imágenes de nodo. El ID de schematic se omite en las imágenes que se unen por sí solas |
| `POST` | `/api/node-images/import` | Añadir una imagen desde un enlace: `{url, name}`, o actualizarla: `{url, id}`. Inicia la descarga |
| `POST` | `/api/node-images` | Añadir una imagen por versión: `{name, provider, version, image_ref}` |
| `POST` | `/api/node-images/download?id=<id>` | Descargar una imagen en segundo plano |
| `DELETE` | `/api/node-images/delete?id=<id>` | Eliminar una imagen y sus archivos. Se rechaza mientras un clúster la use o un equipo espere para arrancarla |
| `GET` | `/api/node-images/nodes?id=<id>` | Equipos que arrancan en una imagen que se une por sí sola; sin `id`, todos |
| `POST` | `/api/node-images/nodes/assign` | Elegir equipos: `{node_image_id, macs, reboot}`. Responde con un resultado por equipo |
| `GET` / `POST` | `/api/clusters` | Listar o añadir clústeres |
| `PUT` / `DELETE` | `/api/clusters/update?id=<id>`, `/api/clusters/delete?id=<id>` | Cambiar o eliminar un clúster |
| `GET` / `POST` | `/api/clusters/config?id=<id>` | Qué configuraciones tiene un clúster, o guardarlas: `{control_plane_config, worker_config}` |
| `GET` | `/api/clusters/nodes?id=<id>` | Nodos de un clúster |
| `POST` | `/api/clusters/nodes/assign` | Añadir un nodo: `{mac, cluster_id, role, install_disk, config_patch, reboot}` |
| `POST` | `/api/clusters/nodes/reinstall`, `/mark-installed`, `/unassign` | Arrancar un equipo otra vez en su imagen, marcarlo como instalado o quitarlo: `{mac}`. También para equipos de Omni |
