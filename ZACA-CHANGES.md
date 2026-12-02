# ZACA-CHANGES: teamspaces privados (parche Zacatrus sobre upstream)

**BORRADOR en curso (noche 1, 2-dic-2026).** Lo que ya está hecho y lo que falta, al final.

## Qué hace

Un teamspace es «Workspace» (como siempre) o «Privado»: solo lo ven, con sus páginas, la gente de
su lista, más owners y admins del workspace. Es lo que pide la issue de upstream
coollabsio/orbit#136; es un parche nuestro hasta que upstream lo haga.

## Qué toca (resumen; detalle y motivos en PROPUESTA.md)

Ficheros NUEVOS (toda la lógica):
- `crates/platform/src/db/zaca_schema.rs`: tablas `zaca_teamspace_private` y
  `zaca_teamspace_members`, creadas con `CREATE TABLE IF NOT EXISTS` al final de cada ejecución del
  runner de migraciones (fuera de `schema_migrations`, nombres propios).
- `apps/server/src/repositories/zaca_teamspaces.rs`: el predicado SQL único (`sees_teamspace_sql`,
  `visible_pages_sql`), las comprobaciones (`require_visible`, `teamspace_usable`, `user_sees_page`,
  `retain_visible`, `refuse_private_default`) y el repositorio de acceso y miembros.
- `apps/server/src/zaca_teamspace_routes.rs`: `GET|PUT …/teamspaces/{id}/access`,
  `POST …/teamspaces/{id}/members`, `DELETE …/teamspaces/{id}/members/{user_id}`. No están en OpenAPI
  a propósito (ver PROPUESTA D6).
- `apps/server/tests/zaca_teamspaces.rs`: la prueba del parche y el test de fugas por enumeración.
- `apps/web/src/features/docs/zaca/*`: hooks, diálogo de acceso, interruptor Workspace/Privado.

Hunks de una línea en upstream (15 ficheros, ~33 líneas): `pages::visible()` y sus copias
(`relations.rs`, `collab/socket.rs`, `tasks.rs` notificaciones), menciones (`page_mentions.rs`,
`page_comments.rs`), `resolve_space`, `teamspaces.rs` (campo `private`, filtrado de la lista,
`require_visible` en update/move/delete, `refuse_private_default`, variante `PrivateDefault`),
`teamspace_routes.rs` y `token_api/doc_actions.rs` (mapeo del error), `router.rs`, `lib.rs`,
`repositories/mod.rs`, `db/mod.rs`, `db/migrate.rs`, `backup/postgres.rs`, `tests/it.rs`, y en la web
`DocTree.tsx` (candado, menú «Access…», diálogo) y `DocEditor.tsx` (candado en migas y «Move to»).

## Plan de migración a lo de upstream (cuando cierren la #136)

1. Quitar el parche (`sistemas/orbit-parches/0002-*.patch`). El binario sin él arranca: nada en
   `schema_migrations` lo referencia; las tablas `zaca_*` quedan huérfanas.
2. Pasar los datos al esquema de upstream, una vez (SQL a mano o un script en orbit-ctl):
   `UPDATE teamspaces SET private = 1 WHERE id IN (SELECT teamspace_id FROM zaca_teamspace_private)` y
   `INSERT INTO teamspace_members (…) SELECT … FROM zaca_teamspace_members` (ajustar columnas a lo que
   saque upstream).
3. `DROP TABLE zaca_teamspace_members; DROP TABLE zaca_teamspace_private;` (en Postgres, además,
   para que `backup restore` no vea tablas desconocidas).
4. Cambiar la web de Zacatrus si upstream trae su propia UI: borrar `apps/web/src/features/docs/zaca/`.

## Estado

Hecho y compilando (`cargo build -p orbit-server --lib` sin avisos): esquema, filtro, API, web
(`tsc`, `bun test src/features/docs/zaca` 11/11, `bun run lint` ok).

Falta (por este orden):
1. Compilar y pasar `cargo test -p orbit-server --test it zaca_teamspaces::` (el fichero está escrito,
   SIN compilar aún; `apps/web/dist` ya existe). Arreglar lo que salga.
2. La guardia estática `zaca/guardia-docs.sh` + lista blanca versionada (grep/awk sobre
   `apps/server/src`: cada `FROM|JOIN pages|teamspaces|page_*` → `fichero::fn`; nuevo = falla).
3. Suite completa de upstream (`cargo test -p orbit-server --test it`, ~8 núcleos) y
   `cargo build -p orbit-server` (binario). Postgres: no hay servidor aquí; al menos que compile.
4. Arrancar el binario con base vacía y mirar con `navegador` que un no miembro no ve el teamspace.
5. Aplastar la rama en UN commit sobre `zaca` con `Zaca-Marca: zaca_teamspace_members` y
   `Zaca-Prueba: zaca_teamspaces private_teamspace`; PR contra `zaca`; comentario y PR en la ficha.
