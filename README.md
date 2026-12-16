# Plutón SQL

Herramienta de escritorio para administrar bases de datos SQL, escrita en Go ([Wails v2](https://wails.io)) con interfaz Svelte + TypeScript.

- **Motores:** PostgreSQL, MySQL/MariaDB, SQLite y SQL Server.
- **Plataformas:** Linux (Wayland y X11) y Windows.
- **Funciones:** conexiones guardadas, explorador de esquema (bases, esquemas, tablas, columnas) y editor de consultas con resultados en tabla.

## Requisitos

| Herramienta | Versión |
|---|---|
| Go | 1.25 o superior |
| Node.js + npm | 20 o superior |
| Wails CLI | v2 |

Instalar el CLI de Wails:

```bash
go install github.com/wailsapp/wails/v2/cmd/wails@latest
```

`go install` deja el binario en `$(go env GOPATH)/bin` (por defecto `~/go/bin`). Si `wails version` responde `command not found`, esa carpeta no está en tu `PATH`.

#### Agregar la ruta de Wails al `PATH`

**Linux / macOS** — añade la carpeta a tu shell y recarga:

```bash
# bash (~/.bashrc) o zsh (~/.zshrc)
echo 'export PATH="$PATH:$(go env GOPATH)/bin"' >> ~/.bashrc
source ~/.bashrc

# fish
fish_add_path (go env GOPATH)/bin
```

**Windows (PowerShell)** — añade `%USERPROFILE%\go\bin` al `PATH` del usuario y abre una terminal nueva:

```powershell
[Environment]::SetEnvironmentVariable("Path", $env:Path + ";$env:USERPROFILE\go\bin", "User")
```

También desde *Configuración del sistema → Variables de entorno → Path → Nuevo*.

Comprueba con `wails version`. Sin tocar el `PATH` también sirve `make build WAILS=$HOME/go/bin/wails`.

### Linux

Se necesitan GTK3 y WebKitGTK 4.1.

```bash
# Fedora
sudo dnf install -y gtk3-devel webkit2gtk4.1-devel gcc-c++ pkg-config

# Debian / Ubuntu
sudo apt install -y libgtk-3-dev libwebkit2gtk-4.1-dev build-essential pkg-config
```

Todos los comandos de Wails en Linux llevan `-tags webkit2_41` para usar WebKitGTK 4.1.

> `wails doctor` puede marcar `libwebkit` como no encontrado porque busca la versión 4.0. Si `pkg-config --modversion webkit2gtk-4.1` responde, es un falso negativo.

### Windows

Basta con Go, Node.js y el CLI de Wails. WebView2 viene incluido en Windows 10 y 11.

## Compilar

```bash
git clone https://github.com/SrChr1s/pluton-sql.git
cd pluton-sql

make build            # Linux (usa -tags webkit2_41)
make build-windows    # Windows amd64 (cross-compilando desde Linux, o nativo)
```

El binario queda en `build/bin/` (`pluton-sql` o `pluton-sql.exe`). Los drivers de base de datos son Go puro, así que no hace falta CGO para la compilación cruzada.

`make` primero genera un parche de `crypto/tls` (`tools/tlsoverlay`) y compila con `go build -overlay`. **No modifica tu instalación de Go.** El parche desactiva la mitigación BEAST de Go (un primer registro TLS de 1 byte) que SQL Server 2005/2008 no tolera con TLS 1.0 y corta la conexión. Solo afecta a conexiones TLS 1.0 con cifrado CBC. Si compilas con `wails build` a secas, todo funciona excepto conectar a esos SQL Server antiguos con TLS.

Si `wails` no está en tu `PATH`: `make build WAILS=$HOME/go/bin/wails`.

## Instalar

### Linux

Instalación de usuario, sin `sudo` (binario en `~/.local/bin`, más el icono y el lanzador de aplicaciones):

```bash
make install            # compila e instala en ~/.local
make uninstall          # lo quita
```

Para todo el sistema: `sudo make install PREFIX=/usr/local`. Si `~/.local/bin` no está en tu `PATH`, el lanzador del menú de aplicaciones funciona igual (usa la ruta completa).

Paquetes en `dist/` para repartir (requiere [nfpm](https://nfpm.goreleaser.com): `go install github.com/goreleaser/nfpm/v2/cmd/nfpm@latest`):

```bash
make package-linux      # .rpm, .deb y un .tar.gz con la estructura de /usr
sudo dnf install dist/pluton-sql-*.rpm            # Fedora
sudo apt install ./dist/pluton-sql_*_amd64.deb    # Debian / Ubuntu
```

Los paquetes dependen de GTK 3 y WebKitGTK 4.1 y recomiendan `gnome-keyring` para guardar las contraseñas. La versión sale de `VERSION` en el `Makefile` (`make package-linux VERSION=0.2.0`); mantenla igual que `info.productVersion` de `wails.json`.

### Windows

- **Portable:** `make build-windows` deja `build/bin/pluton-sql.exe`, que se ejecuta tal cual.
- **Instalador:** `make installer-windows` genera un instalador NSIS en `build/bin/` (acceso directo, desinstalador y descarga de WebView2 si falta). Necesita [NSIS](https://nsis.sourceforge.io) (`makensis` en el `PATH`; en Fedora, `sudo dnf install mingw32-nsis`).

### Releases automáticas

Al subir una etiqueta `vX.Y.Z`, el workflow `.github/workflows/release.yml` ejecuta los tests, construye los paquetes de Linux (`.rpm`, `.deb`, `.tar.gz`) y de Windows (instalador y zip portable) y publica la Release con `SHA256SUMS.txt`:

```bash
# 1. sube la versión en Makefile (VERSION) y wails.json (info.productVersion), y haz commit
git tag v0.1.4 && git push origin v0.1.4
```

La etiqueta debe coincidir con ambas versiones, o el workflow falla antes de construir. Localmente, `make package-windows` hace lo mismo que el job de Windows.

## Ejecutar

```bash
./build/bin/pluton-sql
```

Modo desarrollo, con recarga en caliente del frontend:

```bash
make dev
```

### Linux: Wayland, X11 y NVIDIA

- En Wayland funciona de forma nativa. Para forzar X11: `GDK_BACKEND=x11 ./build/bin/pluton-sql`.
- En X11 con GPU NVIDIA, WebKitGTK puede mostrar la ventana en blanco. Ahí la aplicación define `WEBKIT_DISABLE_DMABUF_RENDERER=1` al arrancar para evitarlo, a costa de pintar con la CPU (animaciones más lentas). En Wayland no la define, para que WebKit use la GPU. Si tú ya definiste esa variable (`0` = GPU, `1` = CPU), se respeta tu valor.

## Uso

1. Pulsa **＋** en el panel *Conexiones* para crear una conexión: nombre, motor, host, puerto, usuario, contraseña y base de datos. Para SQLite, indica la ruta del archivo `.db`.
2. Usa **Probar** para verificar los datos y **Guardar** para guardarla.
3. Haz clic en una conexión para activarla. El árbol de esquema se carga bajo demanda: base de datos → esquema → tabla → columnas.
4. Un clic en una tabla del árbol abre sus datos en una pestaña editable (la flecha de la izquierda despliega sus columnas): paginación, orden (clic en la cabecera), filtro `WHERE` y recuento (**Contar**). **SQL** abre un `SELECT` de esa tabla como consulta.
5. Para editar datos: doble clic (o `Enter`) en una celda, `Tab` pasa a la siguiente, `Esc` cancela y el botón **NULL** pone el valor nulo. **+ Fila** añade una fila nueva (las columnas que dejes vacías usan su valor por defecto) y el icono de papelera marca una fila para borrar.
   Nada se escribe hasta pulsar **Aplicar** (`Ctrl+S`): todos los cambios van en **una sola transacción**, y si uno falla no se aplica ninguno. **Descartar** los deshace. Al cambiar de página, orden o filtro, o al cerrar la pestaña con cambios pendientes, pide confirmación.
   Las vistas son de solo lectura. Si una tabla no tiene clave primaria, las filas se identifican por todas sus columnas y cada cambio debe afectar **exactamente una fila**; con filas idénticas se rechaza. Las columnas binarias no son editables.
6. **Estructura:** el selector *Datos / Estructura* de cada tabla (o el icono de capas que aparece al pasar el ratón por una tabla del árbol) muestra las columnas con su tipo completo, `PK` y `AUTO`, los índices, las claves foráneas (con enlace a la tabla referenciada) y el **DDL** (`CREATE TABLE`), que puedes copiar o abrir en una consulta sin ejecutarlo. En PostgreSQL y SQL Server el DDL se reconstruye desde el catálogo y puede omitir triggers y opciones de almacenamiento (los scripts generados sí incluyen los triggers).
7. **Modificar la estructura:** en la vista *Estructura* puedes añadir, modificar, renombrar y eliminar columnas (lápiz de cada fila), crear y eliminar índices, añadir y eliminar claves foráneas, y renombrar o eliminar la tabla. Para crear una tabla nueva, pasa el ratón por la base de datos o el esquema en el árbol y pulsa **+**.
   **Comentarios de columna** (PostgreSQL, MySQL/MariaDB y SQL Server; SQLite no los tiene): se ven en la columna *Comentario* de la estructura y como tooltip al pasar el ratón por la cabecera de la columna en los datos de la tabla, se editan desde el lápiz de la columna (o al crearla) y salen en el DDL y en *Generar scripts*. En MySQL, cambiar el tipo de una columna conserva su comentario. En SQL Server se guardan como la propiedad extendida `MS_Description`, la misma que usa SSMS.
   Cada cambio muestra primero el **SQL exacto** que se va a ejecutar, con avisos (operaciones destructivas, datos que pueden no encajar…), y solo se ejecuta al confirmar. En PostgreSQL, SQLite y SQL Server las sentencias van en una transacción; **MySQL no admite DDL transaccional** y lo avisa. SQLite no permite con `ALTER TABLE` modificar columnas ni añadir o borrar claves foráneas: lo dice con un mensaje claro en vez de recrear la tabla en silencio.
8. En una pestaña de consulta, escribe SQL y pulsa **Ctrl+Enter** para ejecutar la selección o, si no hay, **la sentencia bajo el cursor** (la que lo contiene; entre dos sentencias, la anterior). **Ctrl+Shift+Enter** (o **Ejecutar**, o `F5`) ejecuta la selección o todo el script, y un destello marca qué tramo se envió. **Ctrl+Shift+F** (o **Formatear**) da formato al SQL de la selección o de todo el texto (palabras clave en mayúsculas, sangría de 2) y se deshace con un solo `Ctrl+Z`; no entiende los `DELIMITER` de MySQL. En SQL Server, Ctrl+Enter ejecuta una sentencia suelta del lote GO (separada por `;`; un lote sin `;` va entero), sin las anteriores del mismo lote. **■ Cancelar** interrumpe una consulta en curso.
   **Varias sentencias:** un script puede traer varias sentencias separadas por `;` (en SQL Server, por líneas `GO`). Se ejecutan en orden **por una misma conexión**, así que un `SET`, un `USE` o una tabla temporal siguen vigentes en las siguientes, y se detiene en la primera que falla (las anteriores ya se ejecutaron y se conservan). Con más de una sentencia, el panel de resultados muestra una pestaña por cada conjunto de filas (*Resultado 1*, *Resultado 2*…) y una pestaña **Mensajes** con lo que hizo cada sentencia, su duración y el error, si lo hubo; el error se subraya en la sentencia que falló. Un `;` dentro de una cadena, un comentario, un cuerpo `$$ … $$` (PostgreSQL), un `DELIMITER` (MySQL) o un trigger (SQLite) no separa sentencias. Un script conserva como máximo 20 conjuntos de filas. Exportar usa la sentencia del resultado que estás viendo.
9. **Archivos .sql:** **Abrir** (`Ctrl+O`) carga un script en una pestaña nueva y **Guardar** (`Ctrl+S`) lo escribe en su archivo; **Guardar como…** (`Ctrl+Shift+S`) elige otro destino. La pestaña muestra un punto si tiene cambios sin guardar y pide confirmación al cerrarla. Se conserva el fin de línea del archivo (CRLF o LF) y la escritura es atómica. Solo se abren archivos de texto UTF-8 de hasta 10 MB.
10. **Historial y consultas guardadas** (`Ctrl+H`): cada ejecución de la conexión (un script entero cuenta como una) queda registrada con su duración, filas y error si lo hubo; las ejecuciones consecutivas idénticas se agrupan (`×3`). Haz clic en una entrada para abrirla en una pestaña nueva, o guárdala con un nombre en *Guardadas* (sirven para cualquier conexión).
11. **Exportar:** el botón *Exportar* de una consulta o de una tabla genera **CSV**, **JSON** o **INSERT**. Se vuelve a ejecutar la consulta en el servidor y se exportan **todas** las filas (no solo las 1000 de la vista), escribiendo en streaming; el destino solo se reemplaza si la exportación termina entera, y cancelar no deja archivos a medias. En una tabla se respetan el filtro y el orden actuales. El CSV puede usar `;`, tabulador o `|` y un BOM para que Excel lea bien los acentos. Se exporta **una sola sentencia** (con varias, SQL Server ejecutaría el lote entero). Los `uniqueidentifier` de SQL Server se muestran y exportan como GUID.
12. **Generar scripts** (equivale a *Tareas → Generar scripts* de SSMS): el botón de **Tareas** de la barra lateral —o *Generar scripts…* en el menú de un esquema— abre un asistente que escribe un script SQL de toda la base o de los objetos que elijas (tablas, vistas, procedimientos y funciones), con **esquema**, **datos** o **ambos**. El orden es ejecutable: esquemas, tablas (las padres antes que las hijas), datos, índices, claves foráneas, vistas y rutinas; las claves foráneas van al final, así que el orden de las filas no importa. Opcionalmente antepone `DROP … IF EXISTS`. El resultado se guarda en un **archivo `.sql`** (en streaming, atómico y cancelable) o se abre en una **pestaña nueva** (hasta 8 MB). En SQL Server usa `GO`, `SET IDENTITY_INSERT` y omite las columnas calculadas y `rowversion`; en PostgreSQL usa `OVERRIDING SYSTEM VALUE` y reajusta las secuencias al final; en MySQL usa `DELIMITER` para las rutinas (sintaxis del cliente `mysql`, no del servidor). Si un objeto no se puede escribir (p. ej. una rutina cifrada) el script lleva un comentario `-- ERROR` en su lugar y sigue con el resto.
    - Con clic derecho en una tabla, vista o rutina, **Script como** abre en una pestaña nueva su `CREATE`, `DROP`, `SELECT`, una plantilla de `INSERT` o (tablas) un `INSERT` con sus primeras 1000 filas.
    - El script no lleva `USE`: se ejecuta en la base a la que estés conectado. En SQL Server las tablas se reconstruyen desde el catálogo, con sus `CHECK`, índices filtrados, columnas incluidas y orden descendente. Los **triggers** de cada tabla van al final del script (tras los datos, para que no se disparen al cargarlos, y tras las funciones que usan); al borrar antes de crear, las rutinas se borran después de las tablas. Los binarios se escriben siempre en hexadecimal. En MySQL y SQLite las claves foráneas van dentro del `CREATE TABLE`, así que la casilla *Incluir claves foráneas* no las separa.
13. **Importar CSV:** el botón *Importar* de una tabla abre un asistente con vista previa, detección del separador y mapeo de columnas (por nombre o por posición). Todo va en **una transacción**: si falla una fila, se indica cuál y no se inserta ninguna; cancelar también lo revierte. En columnas que no son de texto el valor vacío se importa como `NULL`. Los saltos de línea de Windows (`\r\n`) dentro de un campo entrecomillado se conservan, el binario exportado como `0x…` vuelve a bytes y los errores indican la **línea del archivo**. Un NULL de una columna de texto sale como cadena vacía en el CSV: marca *cadena vacía = NULL* para recuperarlo.
    - Los valores binarios se exportan como texto si son UTF-8 válido y en hexadecimal si no.
    - Un CSV abierto en una hoja de cálculo puede interpretar como fórmula una celda que empiece por `=`, `+`, `-` o `@`: no abras con Excel archivos exportados de datos que no controlas.
14. **Autocompletado:** el editor sugiere tablas, vistas y columnas de la conexión mientras escribes (o con `Ctrl+Espacio`), y entiende el contexto: tras `FROM`/`JOIN`/`INTO`/`UPDATE` ofrece tablas (las de otros esquemas cualificadas), tras `alias.` las columnas de esa tabla —aunque el alias se declare después, en el `FROM`—, y en el resto las columnas de las tablas de la consulta, indicando de cuál es cada una. Cita los nombres que lo necesitan (mayúsculas en PostgreSQL, espacios, palabras reservadas) con las comillas de cada motor. No sugiere dentro de cadenas ni comentarios. El índice se carga una vez por base de datos y se actualiza al cambiar la estructura, al ejecutar un `CREATE`/`ALTER`/`DROP` o con *Recargar esquema*. No entiende subconsultas ni CTE: ahí simplemente no sugiere.
15. Edita una conexión con **✎** o doble clic, y elimínala con **✕**. Dentro del formulario de edición, **Clonar** abre una conexión nueva con los mismos datos (nombre «… (copia)», y también la contraseña si no escribes otra); la original no cambia.
16. **Workspaces:** la barra de iconos de la izquierda agrupa las conexiones guardadas (p. ej. *Producción*, *Cliente X*, *Local*). Cada workspace es un botón con su inicial y un color propio; **＋** crea uno nuevo, el icono de cuadrícula (*Todas las conexiones*) muestra todo, y con clic derecho en un workspace puedes renombrarlo o eliminarlo. Asigna cada conexión desde su formulario o **arrastrándola** desde la lista hasta el workspace (o hasta *Todas las conexiones* para dejarla sin workspace); mover una conexión en uso no cierra su sesión. Al cambiar de workspace se recuerda cuál era la conexión activa de cada uno y se recupera al volver (con sus pestañas); los pools de la conexión que dejas siguen abiertos hasta que la desconectes. Al eliminar un workspace sus conexiones no se borran: quedan sin workspace.
17. **Diagrama entidad-relación:** *Tareas → Diagrama del esquema* (o clic derecho en un esquema → *Ver diagrama del esquema*) abre en una pestaña las tablas del esquema como cajas con sus columnas (**PK** y **FK** marcadas) unidas por flechas según las claves foráneas: patas de gallo en el lado «muchos» y una barra en el lado «uno». Las tablas referenciadas quedan a la izquierda y las que dependen de ellas a la derecha; las que no tienen relaciones, debajo. Arrastra una tabla o el fondo para moverlas, usa la rueda para el zoom (**Ajustar** encuadra todo) y pasa el ratón sobre una tabla para resaltar sus relaciones. El buscador atenúa las tablas que no coinciden, el doble clic abre los datos y el clic derecho ofrece *Ver estructura*. Las posiciones que muevas se recuerdan por esquema (**Reordenar** vuelve a la disposición automática). Límites: solo tablas (no vistas), un máximo de 200 (las demás se avisan), las claves foráneas hacia otro esquema no se dibujan y las compuestas se representan con una sola flecha. F5 recarga el diagrama. **Diagrama de una tabla:** clic derecho en una tabla → *Ver diagrama* (o, dentro de un diagrama, clic derecho en una caja → *Ver solo esta tabla y sus relaciones*) dibuja la tabla con las que ella referencia y las que la referencian (un salto); el botón *Esquema completo* vuelve al diagrama entero. Su disposición se recuerda aparte de la del esquema, y si la tabla desaparece se avisa y se muestra el esquema completo.
18. **Errores con salida:** los errores de los drivers se explican en español (qué pasó y qué probar) y el texto original queda debajo como detalle. Si una conexión falla, el aviso ofrece *Reintentar* y *Editar conexión*. Si falla una consulta, el bloque de error indica la línea y la columna, *Ir al error* lleva el cursor allí, el punto exacto queda subrayado en el editor hasta que editas y la barra de estado dice *Error*. Clic derecho en una columna del árbol: copiar su nombre (o *tabla.columna*), verla en la estructura, modificarla, renombrarla o eliminarla.

**Transacciones manuales:** el botón **Auto / Manual** de cada pestaña de consulta cambia el modo. En *Manual* la primera ejecución abre una transacción en su propia conexión y las siguientes siguen dentro de ella (también las lecturas de *Cargar más*), hasta que pulses **Commit** (confirmar) o **Rollback** (revertir). Una marca naranja en la pestaña y la barra de estado indican «Transacción abierta · N sentencias · tiempo». No puedes volver a *Auto* ni cambiar de base de datos con una transacción abierta. Cerrar la pestaña, desconectar la conexión o salir de la app con una transacción abierta pide confirmación y la **revierte**; si se pierde la conexión, el servidor la revierte y se avisa. En PostgreSQL, tras un error la transacción queda abortada y solo admite Rollback. **MySQL confirma implícitamente al ejecutar `CREATE`, `ALTER` o `DROP`** (no admite DDL transaccional) y lo avisa al activar el modo. Con *Confirmar escrituras* activo, el aviso previo recuerda que la transacción sigue sin confirmar. En *Manual* no se admiten `COMMIT`, `ROLLBACK` ni `BEGIN` escritos a mano (los botones son los únicos que cierran la transacción; `SAVEPOINT` y `ROLLBACK TO` sí valen). En *Auto*, un script que cambia el estado de la sesión (`SET`, `USE`, tablas temporales) o deja un `BEGIN` sin cerrar no conserva ese estado para la ejecución siguiente: cada ejecución parte de una conexión limpia, y un `BEGIN` huérfano se revierte con un aviso.

Los resultados de una consulta se limitan a 1000 filas. Si se truncaron, el pie de la rejilla ofrece **Cargar 1000 más** y **Cargar todo** (hasta 50 000 filas en pantalla): la consulta se vuelve a ejecutar en el servidor y se descartan las filas ya leídas, sin dejar cursores abiertos. Solo se ofrece en consultas de solo lectura (`SELECT`, `WITH`, `VALUES`…; nunca si contienen `INSERT`, `UPDATE`, `DELETE`, `MERGE` o `INTO`) para no repetir una escritura, y sin `ORDER BY` avisa de que el orden puede variar entre lecturas. Para el resultado completo, usa **Exportar**.

**Plan de ejecución:** **Plan** (`Ctrl+E`) muestra cómo ejecutaría el motor la sentencia bajo el cursor o la selección, **sin ejecutarla**, en una pestaña *Plan* junto a los resultados: un árbol plegable con filas estimadas, una barra de coste y el operador más caro resaltado; *Texto* enseña el plan tal como lo devuelve el motor. **Analizar** (`Ctrl+Shift+E`) la **ejecuta de verdad** para añadir filas y tiempos reales por operador, y marca con ×N donde la estimación falló 10 veces o más. Al analizar, PostgreSQL y SQL Server ejecutan siempre la sentencia dentro de una transacción que se revierte al terminar (una escritura pide confirmación antes; si la pestaña tiene una transacción manual abierta, dentro de ella y sin revertirla). MySQL y MariaDB no admiten analizar escrituras; SQLite solo da el plan estimado. Funciona con una sola sentencia a la vez.

**Paleta de comandos:** `Ctrl+P` abre un buscador difuso (basta con las letras en orden: «ven.ped» encuentra `ventas.pedidos`) sobre las tablas y vistas de la base actual, las pestañas abiertas, las consultas guardadas, tus conexiones y las acciones (nueva consulta, abrir script, plan de ejecución, dar formato, exportar, generar scripts, diagrama del esquema, historial, modo de transacción, Commit/Rollback si hay una abierta, cambiar de tema…). Con una tabla resaltada, `Enter` abre sus datos y `Alt+Enter` su estructura. `Ctrl+Shift+P`, o empezar con `>`, limita la búsqueda a las acciones. Enseña como máximo 50 resultados y se maneja con `↑` `↓` `Enter` `Esc`.

### Dónde se guardan los datos

- **Conexiones:** `connections.json` en el directorio de configuración del usuario (`~/.config/pluton-sql/` en Linux, `%AppData%\pluton-sql\` en Windows). No contiene contraseñas.
- **Workspaces:** `workspaces.json` en la misma carpeta; la pertenencia de cada conexión va en `connections.json`. El workspace activo se recuerda por usuario del webview.
- **Historial y consultas guardadas:** `history.json` y `saved_queries.json` en la misma carpeta, con permisos `0600`. **Guardan el SQL tal cual se ejecutó**, así que pueden contener datos sensibles (por ejemplo un `INSERT` con contraseñas): el historial se limita a 500 entradas por conexión y se borra al eliminar la conexión o con **Borrar historial**.
- **Contraseñas:** en el llavero del sistema (Secret Service en Linux, Credential Manager en Windows). En Linux necesitas un servicio de llavero activo, como GNOME Keyring o KWallet.

### Servidores antiguos con TLS 1.0 / 1.1

En el formulario de conexión, el selector **Versión mínima de TLS** permite negociar TLS 1.0 o 1.1 con servidores legacy (no aplica a SQLite). Es inseguro: con esta opción no se verifica el certificado del servidor. Úsala solo con servidores que no puedas actualizar. Para SQL Server antiguo compila con `make build` (ver *Compilar*).

### Diagnóstico de conexión

`PLUTON_DEBUG=1 ./build/bin/pluton-sql` imprime la traza del driver de SQL Server (`[mssql]`) y cada lectura/escritura TCP (`[tcp]`: tiempo, tamaño y primeros bytes; los datos TLS van cifrados).

## Desarrollo

```bash
make test                       # tests del backend (con el parche TLS)
make test-frontend              # tests del autocompletado (vitest)
make test-integration           # además, contra PostgreSQL y MariaDB reales (requiere Docker)
docker compose --profile mssql up -d --wait   # opcional: SQL Server, que activa sus casos en los tests de integración
cd frontend && npm run check    # comprobación de tipos del frontend
```

El icono de la app es `build/appicon.png`, generado desde `build/appicon.svg` (el mismo Plutón de `Logo.svelte`): si tocas el dibujo, vuelve a exportar el SVG a PNG de 1024×1024.

Si cambias los métodos expuestos en `internal/service`, los bindings de `frontend/wailsjs/` se regeneran con `wails generate module -tags webkit2_41` (también lo hace `make build`).

Los tests de integración usan `docker-compose.yml` (PostgreSQL 16 y MariaDB 11 en los puertos 15432 y 13306, con datos de `testdata/integration/`). Al terminar: `docker compose down`.

### Estructura

```
main.go, app.go        arranque de Wails y servicios expuestos
internal/config        perfiles de conexión (JSON)
internal/secrets       contraseñas en el llavero del sistema
internal/driver        un Dialect por motor (DSN y consultas de catálogo)
internal/session       pools de conexión abiertos
internal/service       API que consume el frontend
frontend/src           interfaz Svelte (App, componentes, lib/api.ts)
```

## Licencia

[MIT](LICENSE) © 2026 SrChr1s.
