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

## Bloqueos

(ninguno por ahora)
