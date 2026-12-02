# Teamspaces privados: decisiones de diseño (parche Zacatrus)

Ficha: Notion «Orbit: teamspaces privados (parche propio hasta que upstream cierre la #136)».
Rama de trabajo: `dev/teamspaces-privados` sobre `zaca`. El entregable final es UN commit sobre
`zaca` con trailers `Zaca-Marca` y `Zaca-Prueba` (ver ZACA-CHANGES.md). Mientras dura el trabajo
la rama lleva commits parciales; se aplastan al entregar.

Cada decisión: pregunta, opciones, la elegida y por qué, y qué costaría cambiarla.

## D1. Dónde vive el esquema (fuera del registro de migraciones)

**Pregunta.** Cómo crear las tablas sin chocar con las migraciones de upstream ni dejar una
migración «aplicada pero desaparecida» al quitar el parche.

**Opciones.**
1. Fichero de migración con timestamp en `apps/server/migrations/`. Entra en `schema_migrations`;
   al quitar el parche, el binario sin él arranca con `migration N is not known to this binary` y
   se niega. Habría que borrar la fila a mano el día de la migración.
2. `CREATE TABLE IF NOT EXISTS` ejecutado por el propio runner de migraciones al final de
   `MigrationRunner::run()` (crates/platform). Nada se anota en `schema_migrations`.

**Elegida: 2.** Un hunk de una línea al final de `run()` llama a `zaca_schema::ensure()`, que vive en
un fichero nuevo (`crates/platform/src/db/zaca_schema.rs`). Así lo ejecutan TODOS los caminos que
migran: `App::build` (el servidor), la CLI (`migrate run`, `db-reset`, `seed`…) y `TestDatabase::new()`
(los tests de upstream que no arrancan la app). Con upstream, `run()` se ejecuta aunque no haya
migraciones pendientes, así que el DDL corre en cada arranque (idempotente, milisegundos). En
Postgres corre bajo el lock de migraciones que ya toma `run_guarded_migrations`.

Caso aparte: `backup restore` en Postgres reconstruye el esquema desde el catálogo y compara las
tablas volcadas con las reconstruidas; una tabla que no está en el catálogo hace fallar la
restauración. Otro hunk de una línea en `backup/postgres.rs::restore` ejecuta el mismo DDL antes de
la comparación. En SQLite (lo que corre en producción) la copia es el fichero entero y no hay
problema.

**Coste de cambiar.** Pasar a un fichero de migración es mover el SQL y borrar dos líneas.

## D2. Nombres y forma de las tablas

- `zaca_teamspace_private (teamspace_id PK, workspace_id, created_by, created_at)`: una fila = el
  teamspace es privado. **Sin FK a `teamspaces`**: si upstream reconstruyera la tabla `teamspaces`
  (DROP + CREATE, como hace para cambiar un CHECK), un `ON DELETE CASCADE` borraría nuestras filas
  y el teamspace pasaría a público en silencio (fallo abierto). Sin FK quedan filas huérfanas al
  borrar un teamspace, inofensivas (los ids son UUIDv7, no se reutilizan).
- `zaca_teamspace_members (teamspace_id, workspace_id, user_id, created_at, PK(teamspace_id,
  user_id), FK (workspace_id, user_id) → memberships ON DELETE CASCADE)`: como `project_members`.
  Aquí la FK sí interesa: al echar a alguien del workspace desaparece su fila, y si vuelve no
  recupera el acceso solo (fallo cerrado).
- Nunca `teamspaces.private` ni `teamspace_members`: son los nombres que probablemente use upstream.

## D3. Regla de visibilidad

Ve un teamspace privado: owner y admin del workspace siempre; `member` si está en
`zaca_teamspace_members`; `guest` nunca (ya no ve docs). No se tiene en cuenta el permiso de rol
personalizado `projects.view_private`: es de proyectos, y la ficha dice «owners y admins».

Lo gestiona (cambiar Workspace/Privado, añadir y quitar gente) **cualquiera que lo vea**, como dice
la ficha (en proyectos privados upstream ha ido a «quien tenga `projects.manage`»; si se quiere lo
mismo aquí es cambiar una condición en `zaca_teamspaces.rs`).

Quien pone un teamspace en privado queda apuntado como miembro (como en proyectos), para no
dejarse fuera a sí mismo. Volverlo a Workspace conserva la lista por si se vuelve a cerrar.

## D4. El teamspace por defecto no puede ser privado

El «por defecto» es derivado (el primero por posición) y ahí van las páginas nuevas de cualquiera,
así que si fuera privado un no-miembro crearía páginas donde no puede verlas. Se refuerza en las
tres mutaciones que pueden romperlo: poner privado el que es por defecto (422
`teamspace_default_private`), mover (si tras reordenar el primero es privado, 422) y borrar (si el
siguiente por defecto sería privado, 422). Alternativa descartada: que `default_teamspace()` salte
los privados; tocaría SQL de upstream en tres sitios y el «Default» del sidebar dejaría de ser el
primero.

## D5. Cómo se aplica el filtro (un solo sitio de verdad)

`pages::visible(param)` de upstream emite el predicado SQL que usan 22 consultas; su cuerpo pasa a
ser una llamada a `zaca_teamspaces::visible_pages_sql()`. Las copias a mano del mismo predicado
(relations.rs `readable`, el websocket de colaboración, las notificaciones, los importadores) se
cambian igual, una línea cada una. Los sitios que no pasan por SQL (avisos de menciones en página y
en comentarios) reciben una comprobación de una línea. `resolve_space` (crear o mover una página a
un teamspace) exige verlo. La lista de teamspaces y las mutaciones sobre uno (renombrar, mover,
borrar, enlazar proyecto) exigen verlo: 404, no 403.

## D6. API propia, sin tocar OpenAPI ni el cliente generado

Las rutas nuevas van en un fichero nuevo (`zaca_teamspace_routes.rs`), montadas con una línea en
`router.rs`, y **no se registran en el documento OpenAPI**. Motivo: el test de contrato de upstream
cuenta rutas y operaciones, y `packages/api/src/generated/*` se regenera en casi cada commit de
upstream; tocarlos haría que el parche chocara a cada actualización. La web las llama con el
cliente generado en crudo (`client.get/post/delete` con la URL), y el campo `private` del
teamspace se lee con un tipo local (`Teamspace & { private?: boolean }`). Consecuencia: la API
pública y el MCP no pueden cambiar la privacidad ni la lista de miembros (sí ven filtrado todo).

Rutas: `GET|PUT /api/v1/workspaces/{ws}/teamspaces/{id}/access` (`{private, members}`),
`POST …/teamspaces/{id}/members` (`{user_id}`, 201), `DELETE …/teamspaces/{id}/members/{user_id}`
(204). El `PATCH /teamspaces/{id}` de upstream no se toca (ni su `version`).

## D7. Qué queda fuera

- Móvil (`apps/mobile`): no se porta el interruptor ni la lista de miembros. La app móvil ve el
  filtrado del servidor (no verá los teamspaces privados ajenos). Hacerlo es más parche en más
  ficheros de upstream; se anota en ZACA-CHANGES.md.
- Que un teamspace enlazado a un proyecto privado herede sus miembros (fuera de alcance en la ficha).
- Los importadores de Notion y Obsidian: su listado de raíces es del propio importador sobre su
  propia importación; no hay fuga hacia otro usuario. Quedan en la lista blanca de la guardia.

## D8. El predicado nunca es NULL (lo encontró el test de fugas)

**Pregunta.** El test de fugas por enumeración abría el socket de coedición de una página privada como
no miembro… y entraba. Por qué: una página de teamspace tiene `owner_id` NULL, y el socket
(`collab/socket.rs::check_access`) usa el predicado negado dentro de un `CASE WHEN NOT (…)`. En SQL
`NOT (NULL OR false)` es NULL, el `WHEN` no se cumple y cae en «permitido». Upstream escribía esa
comprobación con `IS DISTINCT FROM` justo por esto.

**Elegida.** `visible_pages_sql` se escribe de forma que nunca dé NULL (`teamspace_id IS NULL AND
owner_id IS NOT NULL AND owner_id = $u`, o `teamspace_id IS NOT NULL AND <ve el teamspace>`, todo con
EXISTS). Vale en afirmativo y en negativo. Lección para el parche: cualquier predicado nuestro que
pueda acabar negado tiene que ser trivaluado-seguro.

## D9. Roles personalizados: «owners y admins» es el rol, no el permiso

**Pregunta.** La ficha dice que owners y admins ven todo. Pero upstream deja dar a un `member` casi
cualquier permiso de admin con un rol personalizado (`pages.purge`, `workspace.update`,
`workspace.export`…). ¿Ve un teamspace privado quien tenga esos permisos?

**Opciones.** (1) Sí: tratar «permisos de admin» como admin. (2) No: solo el rol `owner`/`admin`
ve todo; un rol personalizado es un `member` con más botones.

**Elegida: 2.** Es lo que dice la ficha y lo más cerrado. Consecuencia: la revisión encontró cuatro
sitios donde upstream usa el permiso (no el rol) para enseñar todo lo del workspace, y ahí se
aplica además el filtro del teamspace: vaciar la papelera (`empty_trash_roots` y la rama Trash de
`check_purgeable`), la lista de ficheros más grandes del panel de almacenamiento
(`largest_file_uses`, antes una constante), el export completo (`workspace_export/archive.rs::structure`)
y las raíces de las importaciones de Notion y Obsidian (`load_view`, que llevaban una copia a mano
del predicado viejo). Test: `a_custom_role_does_not_reach_the_private_trash_or_its_file_names`.

**Coste de cambiar.** Si se quisiera (1), es una condición más en `sees_teamspace_sql` (un JOIN a
los grants del rol personalizado).

## D10. La guardia estática: por función, con lista blanca revisada

`zaca/guardia-docs.sh` recorre `apps/server/src` con awk, atribuye cada `FROM|JOIN` sobre `pages`,
`page_*`, `database_*` o `teamspaces` a su `fichero::fn`, y da por filtrada la función si en su
cuerpo aparece alguna marca del filtro (`visible(`, `visible_pages_sql`, `sees_teamspace_sql`,
`teamspace_usable`, `require_visible`, `user_sees_page`, `retain_visible`, `readable(`,
`page_in_open_place_sql`). Lo que no está filtrado tiene que estar en `zaca/guardia-docs.lista`
con su motivo; lo nuevo falla, lo obsoleto avisa. Solo bash+awk para poder correrla sobre un
upstream recién bajado, antes de compilar.

**Granularidad elegida: función**, no consulta. Una función con una consulta filtrada y otra sin
filtrar se da por buena; eso lo cubre el test dinámico de fugas (todas las rutas del OpenAPI y
todas las herramientas MCP con los ids reales). Las dos guardias se complementan: la estática ve
código nuevo antes de compilar, la dinámica ve lo que de verdad sale por la red.

Las 120 funciones de la primera pasada se revisaron una a una (2-dic-2026): 115 quedaron en la
lista con motivo (ayudante tras un `page_in_tx`/`open()` filtrado, proceso de sistema, escritura
tras la comprobación, o lectura de datos propios) y 5 eran fugas que se arreglaron (D8 y D9).

## Aceptados: oráculos menores que no se arreglan (y por qué)

Todos exigen conocer el UUID (v7, no adivinable) de algo privado, y ninguno devuelve contenido:

- **Mover una página a una base privada** (`pages.rs::move_page_expecting`): `is_database` y
  `ensure_row_capacity` corren antes de `resolve_space`, así que con `parent_id` = una base privada
  la respuesta es 409 `database_in_database` (si lo movido es una base) o un error de capacidad (si
  tiene ≥5000 filas) en vez de 404. Upstream ya tenía este oráculo para las páginas privadas
  personales. Arreglarlo es reordenar código de upstream (hunk grande).
- **Reordenar teamspaces** (`refuse_private_default`): quien mueve el teamspace por defecto detrás
  de un privado oculto recibe 422 `teamspace_default_private` y sabe que existe un privado (sin
  nombre ni id). Es el precio de D4.
- **Aviso push con retraso** (`push/mod.rs::push_inbox`): una notificación de página se crea solo
  tras `user_sees_page`; si al destinatario le quitan el acceso en los ~2 s hasta el envío, el push
  lleva el título actual. Ventana mínima.
- **Importación completa de Orbit** (`orbit_import/tasks.rs::ensure_teamspace`): casa por nombre
  con todos los teamspaces, ocultos incluidos; si casa con un privado oculto las páginas fallan con
  «Orbit refused the page». Solo modo Full (permiso `workspace.export`).
- **Relaciones sincronizadas entre bases** (`relations.rs::create_synced`, `delete_synced`,
  `unpair`): la propiedad sincronizada de la base destino lleva el título de la base origen y su
  id en la config; si la origen es privada, quien ve la destino ve ese título. Y editar la
  propiedad de la base que se ve modifica el esquema del par en la privada (integridad, no
  lectura). Es el modelo de datos de upstream; cambiarlo es rediseñar el par.
- **Nombres de carpeta en la exportación** (`page_export.rs::load_workspace`): reserva los nombres
  de todos los teamspaces para desambiguar carpetas, así que un teamspace visible con el mismo
  nombre que uno privado sale como «X (2)».
- **Rollups** (`rollups.rs::check`): un 422 puede confirmar un `target_property_id` adivinado de
  una base privada. UUID, en la práctica inútil.

## Bloqueos

(ninguno por ahora)
