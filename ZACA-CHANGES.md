# ZACA-CHANGES: teamspaces privados (parche Zacatrus sobre upstream)

Estado al final del documento. Decisiones y motivos en PROPUESTA.md.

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
- `apps/server/tests/zaca_teamspaces.rs`: la prueba del parche (`private_teamspace_hides_everything_from_a_non_member`,
  el `Zaca-Prueba`), los casos (miembros, defecto, mover, colab, menciones, rol personalizado) y el
  test de fugas por enumeración (`no_route_leaks_a_private_teamspace_to_a_non_member`).
- `apps/web/src/features/docs/zaca/*`: hooks, diálogo de acceso, interruptor Workspace/Privado.
- `zaca/guardia-docs.sh` y `zaca/guardia-docs.lista`: la guardia estática y su lista blanca.

Hunks pequeños en upstream (21 ficheros): `pages::visible()` y sus copias
(`relations.rs`, `collab/socket.rs`, `tasks.rs` notificaciones), menciones (`page_mentions.rs`,
`page_comments.rs`), `resolve_space`, `teamspaces.rs` (campo `private`, filtrado de la lista,
`require_visible` en update/move/delete, `refuse_private_default`, variante `PrivateDefault`),
`teamspace_routes.rs` y `token_api/doc_actions.rs` (mapeo del error), `router.rs`, `lib.rs`,
`repositories/mod.rs`, `db/mod.rs`, `db/migrate.rs`, `backup/postgres.rs`, `tests/it.rs`, y en la web
`DocTree.tsx` (candado, menú «Access…», diálogo) y `DocEditor.tsx` (candado en migas y «Move to»).
Además, donde upstream enseña «todo el workspace» por PERMISO y no por rol (un rol personalizado
puede tenerlo sin ser admin; PROPUESTA D9): `pages.rs` (vaciar papelera y su comprobación),
`workspaces.rs` (ficheros más grandes del panel de almacenamiento, la constante pasa a función),
`workspace_export/archive.rs` (teamspaces del export completo), `notion/import.rs` y
`obsidian/import.rs` (raíces de la importación, llevaban una copia a mano del predicado viejo).

## Las dos guardias contra fugas

1. **Dinámica**, `cargo test -p orbit-server --test it zaca_teamspaces::no_route_leaks`: arranca la
   app entera, crea un teamspace privado con la marca `ZACAMARK` en nombre, título, cuerpo, versión,
   comentario, fichero, base, fila y papelera, y como miembro que NO está en él llama a TODAS las
   operaciones del documento OpenAPI (web y API pública, con los ids reales en ruta y cuerpo), todas
   las herramientas MCP y el socket de coedición. Falla y dice qué ruta si la marca aparece. Una
   ruta nueva de upstream queda cubierta sin tocar el test. Fue la que encontró el fallo del NULL
   en el socket (PROPUESTA D8).
2. **Estática**, `zaca/guardia-docs.sh` (bash+awk, sin compilar): por función de `apps/server/src`,
   cada `FROM|JOIN` sobre `pages`, `page_*`, `database_*`, `teamspaces` sin una marca del filtro tiene
   que estar en `zaca/guardia-docs.lista` con su motivo. Nuevo = salida 1 y lo nombra; obsoleto =
   aviso. `--listar` enseña todo, `--volcar` imprime la lista con las nuevas marcadas `REVISAR:`.
   Para `orbit-ctl construye`: correrla sobre el upstream nuevo con el parche aplicado; si falla,
   revisar la función (¿llama a algo filtrado antes? ¿es de sistema?) y, si fuga, arreglar el parche;
   si no, añadirla a la lista con el motivo. No se añade nada sin leerlo.

Oráculos menores que se aceptan (todos exigen un UUID v7 y no devuelven contenido): PROPUESTA.md,
sección «Aceptados».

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

## Estado (2-dic-2026, noche 1, sesión 2)

Hecho:
- Esquema, filtro, API, web. `cargo build -p orbit-server` sin avisos; `bun run build` ok;
  `bun test src/features/docs/zaca` 11/11.
- `cargo test -p orbit-server --test it zaca_teamspaces::` 8/8 (incluido el test de fugas: cientos de
  operaciones del OpenAPI + todas las herramientas MCP + socket).
- Guardia estática en verde (151 funciones leen docs; 115 sin filtro, todas revisadas y en la lista).
- Cuatro fugas arregladas a raíz de la revisión (D9) y una del test dinámico (D8).

Falta (ver el último comentario de la ficha):
- Resultado de la suite completa de upstream y comparación de sus fallos con `zaca` limpio.
- Prueba con navegador contra el binario arrancado en local.
- Aplastar en UN commit sobre `zaca` con `Zaca-Marca: zaca_teamspace_members` y
  `Zaca-Prueba: zaca_teamspaces private_teamspace_hides_everything_from_a_non_member`; PR contra `zaca`.
- Postgres: compila; no hay servidor aquí para probarlo.
