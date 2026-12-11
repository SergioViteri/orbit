# Porte de los parches de Zacatrus al servidor en Go

Ficha: Notion «Orbit: upstream ha reescrito el servidor en Go; hay que rehacer en Go 5 de nuestros
parches antes de poder actualizar». Upstream (coollabsio/orbit) reescribió el servidor de Rust a Go el
6-dic-2026 (ef3cbaa, PR #205); la v0.5.1 es la última en Rust. Este fichero es el estado del porte y
las decisiones tomadas; lo lee la sesión siguiente antes de tocar nada.

## Dónde está cada cosa

- **Rama base: `zaca-go`** (fork SergioViteri/orbit) = `upstream/main` en Go (051fba0f, 10-dic-2026, fusionado el 11-dic; antes b1d05f4f)
  + este fichero. Árbol de trabajo en fleet: `/home/ag-dev/webs/orbit-go` (worktree del repo
  `/home/ag-dev/webs/orbit`, que sigue en Rust para consultar los parches viejos).
- **Un PR de UN commit por parche, contra `zaca-go`**, desde ramas `dev/go-000N-<slug>`. Cuando el
  Orquestador ponga `zaca` encima del main de upstream en Go, los PR se reapuntan a `zaca`
  (`gh pr edit N --base zaca`) o se exportan tal cual a `sistemas/orbit-parches/*.patch`
  (`git format-patch -1 <commit>`): el commit de cada PR ES el parche.
- `zaca` (lo que corre) NO se toca: sigue siendo v0.5.1 + 6 parches en Rust hasta que se despliegue Go.

## Decisiones

### D1. Formato de `Zaca-Prueba` en Go (para adaptar orbit-ctl)

    Zaca-Prueba: go <paquete, ruta desde la raíz del repo> <NombreDelTest>

se ejecuta como `go test <paquete> -run '^<NombreDelTest>$'`; el modo «entero» es `go test <paquete>`
(todo el paquete, como antes todo el fichero de tests). «Sin el arreglo» = upstream + SOLO los
ficheros `*_test.go` del parche (y su `testdata/`): tienen que compilar ahí y FALLAR. En Go eso es
natural: un `zaca_*_test.go` en el mismo directorio y mismo `package xxx_test` que los tests de
upstream reutiliza sus ayudantes (`setup`, `run`, `client`…) sin tocarlos, y solo puede llamar a
símbolos que ya existan en upstream. Un parche de la web sigue con `Zaca-Prueba: web …`.

Regla derivada: **TODOS los `*_test.go` del parche compilan sobre upstream**, no solo el que nombra
`Zaca-Prueba`. Go compila juntos todos los `_test.go` de un paquete: uno que use un símbolo del
parche rompe la compilación del paquete entero y el veredicto «sin el arreglo» sale «no compila»
(2) en vez de «falla» (1). Por eso el test del rspamd falso (0005) apunta el controlador con
`t.Setenv` en vez de tocar un campo del Store, y el 0005 no lleva test unitario del parser de
cabeceras: sus casos van en el test de ingest, entregando mensajes.

### D2. `Zaca-Marca` en Go

Go pliega en compilación las concatenaciones de literales constantes (`"a" + "b"` acaba como `ab`
en el binario) y conserva las de literales con variables como literales separados. La marca tiene
que ser una subcadena contigua de UN literal (o del resultado plegado). Comprobación:
`go build -o /tmp/orbit ./server/cmd/orbit && grep -cF -- '<marca>' /tmp/orbit` (≥ 1).

### D3. 0003 (aviso falso «Orbit is unavailable») ya lo arregló upstream

Upstream 743fc2ef (7-dic-2026, «fix(web): do not count hidden time toward the unavailable overlay»,
cierra #190) hace lo mismo que nuestro 0003 con otro código: el parche ya no aplica (ni al revés) y su
`Zaca-Quitar` se cumple. **Quitar `0003-aviso-falso-segundo-plano.patch` al pasar a Go.** No se porta.

### D5. El controlador de rspamd (0005) se lee del entorno en cada movimiento

En Rust era un campo del repositorio, construido una vez desde el entorno. En Go, `zacaRspamdFromEnv()`
lee `ZACA_RSPAMD_CONTROLLER_URL` y `ZACA_RSPAMD_PASSWORD` en cada `UpdateThreads` con lección (un
`os.Getenv`, nada). Motivo: la regla derivada de D1 (el test con el rspamd falso solo puede usar
`t.Setenv`). Coste de cambiar: un campo en `Store` y un hunk en `NewStore`.

### D4. 0004 y 0006 siguen siendo dos parches

Son la misma función (dominios solo de envío: tabla `zaca_mail_send_only`) y podrían ser uno, pero la
ficha los lista por separado y el Orquestador los sigue por número: 0006 va encima de 0004 (su PR
tiene como base la rama del 0004). Fusionarlos es juntar dos ficheros de 20 líneas si algún día se quiere.

## Estado por parche

| Parche | Estado | PR | Notas |
|---|---|---|---|
| 0001 buscador-titulo-primero | **hecho** (8-dic) | [#5](https://github.com/SergioViteri/orbit/pull/5) | dos hunks en el ORDER BY de `pages/search.go` |
| 0002 teamspaces-privados | **hecho** (8-dic), **rehecho sobre 051fba0f** (11-dic) | [#9](https://github.com/SergioViteri/orbit/pull/9) cerrado → [#10](https://github.com/SergioViteri/orbit/pull/10) | filtro, tablas, rutas, web, test de fugas (rutas, MCP, socket) y guardia; lo del 11-dic abajo |
| 0003 aviso-falso-segundo-plano | **QUITAR** (D3) | | ya en upstream 743fc2ef |
| 0004 remitente-solo-envio | **hecho** (8-dic) | [#6](https://github.com/SergioViteri/orbit/pull/6) | `mailstore/zaca_send_only.go`, 1 hunk en SendReadiness |
| 0005 spam-del-relay | **hecho** (8-dic) | [#8](https://github.com/SergioViteri/orbit/pull/8) | `mailstore/zaca_relay_spam.go`, `zaca_rspamd.go`; el controlador se lee del entorno en cada movimiento (D5) |
| 0006 send-only-no-local | **hecho** (8-dic) | [#7](https://github.com/SergioViteri/orbit/pull/7) | encima del 0004: su PR tiene como base `dev/go-0004-remitente-solo-envio` |

Orden de fusión: 0001, 0004, 0006 (tras el 0004, reapuntar su PR a la base), 0005, 0002.

Pendientes del porte: ninguno por parte del dev. Queda lo del Orquestador: adaptar orbit-ctl a Go (D1), poner
`zaca` sobre el main en Go, reapuntar los PR y quitar el 0003 (D3).

## Rehecho del 0002 sobre upstream 051fba0f (PR #211 y #212 de upstream) — 11-dic

Ficha: Notion «Orbit: upstream ha cambiado las bases de datos de docs y el parche de teamspaces privados (0002) no
entra; hay que rehacerlo para poder actualizar». PR [#10](https://github.com/SergioViteri/orbit/pull/10) (rama
`dev/go-0002-teamspaces-privados-2`, UN commit sobre 051fba0f; a `zaca-go` se le fusionó upstream/main para que el
PR muestre solo ese commit). El PR #9 queda cerrado. El `.patch` de `/usr/local/share/orbit-parches` lo repone el
Orquestador con `git format-patch -1` del commit del PR (sha256 nuevo dbeb0f5f…: la línea de `rehacer` deja de contar).

Qué cambió upstream: las vistas se calculan en SQL (`databases/sql_query.go`, `planner.go`, `view_query.go`), filas
paginadas (`POST …/query`, `GET …/rows/{row_id}`), un almacén de valores precalculados de rollups y fórmulas
(`computed_store.go`, tablas `page_computed_*`, job `docs.computed_values`), claves de orden (`cells.go`, job
`docs.cell_keys`), posiciones (`positions.go`) y copia por lotes de las filas de una base grande al duplicar
(`pages/copy_rows.go`, job `docs.copy_rows`). El choque en sí era una línea (imports de `relations.go`: se quedan
`slices` y `access`). La guardia encontró 47 funciones nuevas que leen tablas de docs sin el filtro; revisadas una a
una (tres subagentes de lectura con comprobación de llamadores): 44 van a la lista blanca con su motivo (bloque
fechado al final de `zaca/guardia-docs.lista`) y tres eran fugas de verdad:

### D9. `links()` vuelve a `readable()`: upstream copió a mano el predicado viejo

En #212 `relations.go::links()` pasó a consultar por lotes con `db.SqlBuilder` y escribió el predicado de upstream
(`teamspace_id IS NOT NULL OR owner_id = actor`) dentro de la consulta, en vez de llamar a `readable()`. Con eso toda
fila de teamspace privado contaba como legible: título e icono en `related_pages` de GET fila, POST query, MCP y API
pública; rollups y fórmulas calculados sobre ellas; `templateValues` copiando enlaces privados. Arreglo: el actor es
el bind `$1` y la consulta dice `CASE WHEN pages.owner_id = $1 OR readable(1)` (dos líneas; el `owner_id = $1`
redundante es donde el builder escribe el bind, porque `PushBind` solo sabe escribir `$n` en el sitio). Regla para
cada subida de upstream: `grep -rn 'teamspace_id IS NOT NULL' server/internal` sin `_test.go`; solo deben salir
`pages/trash.go` (ya con `ZacaSeesTeamspaceSQL`), `pageexport/load.go:132` (solo privadas personales) y
`positions.go` (`IS NULL`, espacio personal del actor). La guardia lo avisa también (`relations.go::links`).

### D10. Una base de teamspace privado no es «abierta» para los valores precalculados (`ZacaTeamspaceOpenSQL`)

Upstream guarda rollups y fórmulas calculados UNA vez (actor = id de la base) y los sirve a todo lector de la base;
solo lo hace si la base destino de la relación es «abierta» (`computedTargets`: `open = teamspace_id IS NOT NULL`,
o sea cualquier teamspace; una base privada personal nunca). Con teamspaces privados eso guardaba títulos de filas
privadas en `page_computed_values`, `readStored` se los daba a cualquiera y el motor SQL filtraba, ordenaba y
buscaba sobre ellos (oráculo). Arreglo: `access.ZacaTeamspaceOpenSQL(teamspaceSQL)` (nuevo: «el teamspace no está
en zaca_teamspace_private»; `ZacaSeesTeamspaceSQL` se construye sobre él) y en `computedTargets`
`open = space.Valid && open`. Efecto: esos rollups se calculan en directo, por lector, igual que upstream con las
bases privadas personales (mismo `blocker.Reason` «related pages that some readers cannot read»), y lo guardado
antes de poner privado un teamspace deja de servirse en el acto porque `storages()` ya no da la propiedad por
almacenable (su huella no casa). Coste: una base grande con rollups hacia una base privada pierde el motor SQL en
las vistas que ordenan o filtran por ellos (vuelven al motor en memoria, con el tope de upstream). Descartado:
guardar valores por lector (reescribir el almacén de upstream).

### D11. El job de copia de filas exige que el origen siga visible para quien duplicó

`copyRowsBatch` corre en segundo plano (concurrencia 1 en el clúster) con `job.ActorID`, pero no volvía a mirar el
origen: si alguien movía la base origen a un teamspace privado a medias, el job seguía vertiendo sus filas (también
las nuevas) en la copia, que vive en el espacio de partida. Un hunk: la consulta de «origen vivo» lleva
`AND ZacaVisiblePagesSQL("$3")` con el actor; si deja de verlo, el job termina en silencio (como cuando el origen se
borra) y la copia queda incompleta. Upstream tiene la misma carrera con las páginas privadas personales; no se toca.

Sigue aceptado (como en el Rust): `hidden_links` cuenta los enlaces a filas que el lector no ve (un número, sin
título); `requireLink` no comprueba la página que aloja la vista enlazada (la base sí se abre con el actor).

Tests: la Zaca-Prueba (`TestZacaPrivateTeamspaceHidesEverythingFromANonMember`) termina en
`zacaRelationHidesPrivateRows`: base «Pedidos» en General con relación a «ZACAMARK tabla» en Ofi y un rollup
`show_original` del título; Bob no ve «ZACAMARK secreto fila» ni en GET fila ni en POST query, en directo y tras
`databases.NewStore(db).RunComputedValuesJob` (así se corre el job dentro del test, sin worker); Alice sí. Y
`databases/zaca_computed_test.go` (`TestZacaARollupOverAPrivateTeamspaceIsNotStored`, paquete interno como los de
upstream) copia el test de upstream de la base privada personal para un teamspace privado: motor en memoria, motivo
exacto, 0 valores guardados. Sobre upstream limpio + solo los `_test.go` los dos compilan y fallan (la escena de la
relación falla por sí sola, en las dos fases). Validación completa en el mensaje del commit del PR #10. Ensayo de los
cinco parches en orden sobre 051fba0f (`git am -3`): entran, compila, guardia OK.

## Estado del 0002 (teamspaces privados) tras el PR #9 — 8-dic

Hecho tal como dice el plan de abajo (que sigue valiendo como índice de dónde está cada pieza), con estas
diferencias y decisiones:

### D6. El test de fugas en Go enumera `Router.Routes()` (no el OpenAPI), las 87 herramientas MCP y el socket

`TestZacaNoRouteLeaksAPrivateTeamspaceToANonMember` (`app/zaca_teamspaces_test.go`) llama como Bob (miembro
del workspace, no del teamspace) a TODAS las rutas registradas (1073 llamadas: GET/DELETE sin cuerpo;
POST/PUT/PATCH con `{}` y con un cuerpo rico en ids y la marca) con los ids reales de la página privada, la
base de datos y la página en papelera, y falla nombrando la ruta si vuelve la marca `ZACAMARK`. Excluye las
rutas cuya ruta casa `auth|session|logout|leave|password|credential`: una de ellas cierra la sesión de Bob y
todo lo que viene después sería un 401 sin sondear (pasó: 584 × 401). Sube los topes del limitador de
peticiones en la config del test (si no, 429 a partir de la 60.ª llamada). Cada petición lleva un contexto de
3 s por si una ruta espera o emite en streaming. Después sondea MCP: `tools/list` y un `tools/call` por
herramienta (87) con los ids reales como argumentos, como Bob, con un API token insertado a mano en
`api_tokens` (un miembro no puede emitirse tokens: `api_tokens.manage` es de owner/admin; el hash es el
mismo sha256 del store) y con `Host` = `PublicOrigin` (el MCP lo exige); el control es `list_docs {}` sin
error. Y el socket de coedición (`httptest.NewServer` + gorilla `Dial` con `Authorization: Bearer <sesión>`,
`?v=1&epoch=<collab_epoch>`): Alice entra (control) y Bob tiene que ser rechazado. El detector es la marca
seguida del resto del título (`ZACAMARK secreto|tabla|papelera`), para que el eco de un argumento de búsqueda
no cuente. Sobre upstream el test cae por las rutas Y por MCP (`list_docs`, `get_doc`, `get_database`,
`list_doc_trash`, `search_docs`); con el parche, nada.

### D7. La lista blanca de la guardia hereda motivos del Rust por nombre de función

`zaca/guardia-docs.sh` es el mismo bash+awk adaptado a Go (`server/internal`, `*.go` sin `_test.go`, funciones
`^func (recv)? Nombre`, método = su nombre sin receptor). 154 funciones leen tablas de docs; 35 pasan por el
filtro. La lista (`zaca/guardia-docs.lista`, 119 entradas) se generó con `--volcar` y un postproceso: si una
función del mismo nombre (sin guiones, minúsculas) estaba en la lista revisada del Rust (2-dic) con un único
motivo, hereda ese motivo marcado «(del Rust)»; las 40 restantes se revisaron una a una el mismo 8-dic
(subagente de lectura + comprobación de llamadores): ninguna fuga; dos son código muerto de upstream
(`databases/templates.go::IsTemplate`, `teamspaces/store.go::Exists`, que se dejan para no añadir hunks) y
`pages/versions.go::Versions` era un falso positivo (filtra con `requireVisiblePage(`, marcador añadido a la
guardia). Lista final: 118 entradas, 0 «REVISAR». Tres oráculos menores aceptados, como en el Rust: el total
de páginas del trial (billing) cuenta las privadas; el 409 `project_has_teamspace` y el 422
`teamspace_default_private` revelan que existe un teamspace (quizá privado) sin decir nada de sus páginas.

### D8. Rutas nuevas como `HandleUndocumented`, errores en `teamspaces/routes.go`

Las cuatro rutas (`GET|PUT …/teamspaces/{id}/access`, `POST …/members`, `DELETE …/members/{user_id}`) van en
`teamspaces/zaca_routes.go` con un mount propio; el único hunk en `routes.go` es el `case ErrPrivateDefault`
de `problem()`, porque Move y Delete de upstream también pueden dejar privado el por defecto (422
`teamspace_default_private`). `ErrInvalidMember` → 422 `validation` sobre `user_id`, como el Rust.

Cómo se validó (fleet, SQLite): los dos tests pasan con el parche; sobre un worktree limpio de `zaca-go` +
solo el `_test.go` compilan y FALLAN. `go test` de los 16 paquetes tocados en verde; `go vet`/`gofmt` limpios;
web `bun test src/features/docs/zaca` 11 pass y `tsc --noEmit` limpio; marca 5 veces en el binario.

## Plan del 0002 (teamspaces privados) en Go — mapa hecho el 8-dic (el código sigue este mapa)

Rama a crear: `dev/go-0002-teamspaces-privados` desde `zaca-go`. El parche en Rust (73c8dac6 en `zaca`,
`/usr/local/share/orbit-parches/0002-*.patch`) es la referencia: mismas decisiones (PROPUESTA.md D1-D10
de `zaca`), mismo SQL. Lo que cambia es dónde vive cada cosa en Go:

1. **Tablas** (`server/internal/platform/db/zaca_schema.go`, nuevo): `ZacaSchemaSQL(backend) string` con el
   DDL del Rust (`crates/platform/src/db/zaca_schema.rs`: zaca_teamspace_private y zaca_teamspace_members,
   INTEGER en SQLite / BIGINT en Postgres) y `ZacaEnsureSchema(ctx, d)`. Hunk de UNA línea al final de
   `Runner.Run` (`platform/db/migrate.go:143`, cambiar `return nil` por `return ZacaEnsureSchema(ctx, d)`):
   lo ejecutan el servidor, la CLI y `testdb` (todos pasan por `Run`). Y la restauración Postgres
   (`platform/backup/postgres.go:309-316`) NO pasa por `Run` y compara tablas con el catálogo: tras el
   bucle que reaplica migraciones, `exec(db.ZacaSchemaSQL(db.Postgres))` (3 líneas).
2. **Predicado único** en la capa 3, `server/internal/access/zaca_teamspaces.go` (nuevo): `pages` importa
   `databases`, `pagefiles` y `collab`, así que no puede vivir en `pages`. Portar de
   `apps/server/src/repositories/zaca_teamspaces.rs`: `ZacaSeesTeamspaceSQL(teamspaceSQL, workspaceSQL,
   userSQL)`, `ZacaVisiblePagesSQL(userSQL)` (nunca NULL, ver D8), `ZacaPageInOpenPlaceSQL(alias, userSQL)`,
   `ZacaTeamspaceUsable(ctx, q db.Querier, ws, ts, user) (bool, error)`, `ZacaUserSeesPage(ctx, q, page, user)`.
   Estilo: como `access.UserSeesProjectSQL` (`access/access.go:253`). Los parámetros van como texto SQL
   (`"$3"` o una columna), así sirve también para `notifications.recipient_user_id`.
3. **Sustituir las copias del predicado** `(pages.teamspace_id IS NOT NULL OR pages.owner_id = $n)`:
   - `pages/model.go:55` `Visible(param)` → cuerpo `access.ZacaVisiblePagesSQL(fmt.Sprintf("$%d", param))`
     (añadir import `access`; lo usan 22 consultas de pages, pagecomments:356 y pageexport).
   - `pagefiles/pagefiles.go:83` `visible()` y `databases/relations.go:27` `readable()` (sin import `access`:
     añadirlo); `databases/databases.go:257` `pageInTx` (inline, $3; es la puerta de TODA base y fila).
   - `notion/import.go:790` y `obsidian/import.go:768` (raíces de la importación, $3).
   - `tasks/social_notifications.go:58` (columna `notifications.recipient_user_id`, no un $).
   - `collab/socket.go:463` `checkAccess`, escrito al revés: `WHEN teamspace_id IS NULL AND owner_id IS
     DISTINCT FROM $2 THEN 1` → `WHEN NOT <ZacaVisiblePagesSQL("$2")> THEN 1` (el predicado nunca es NULL).
   - `pages/trash.go:135` `emptyTrashRoots` y `:220` `checkPurgeable`: `($3 = 1 AND teamspace_id IS NOT NULL)`
     → añadir `AND ZacaSeesTeamspaceSQL("pages.teamspace_id","pages.workspace_id","$2")` (D9: el permiso de
     purgar no basta para ver lo privado).
   - En Go, no en SQL: `pages/mentions.go:126-139` (`if ownerID != nil && *ownerID != recipient` → además
     `ZacaUserSeesPage`), `pagecomments/store.go:409-428` `canSee`, `orbitimport/tasks.go:190` (casa
     teamspace por nombre: oráculo aceptado en Rust), `workspacestorage/store.go:81` (nombres de ficheros,
     D9), `workspaceexport/archive.go:476` (lista todos los teamspaces: filtrar, D9).
   - `pageexport/load.go:132` es «solo páginas privadas»: no cambia. `push/inbox.go:30` confía en el filtro
     de creación: no cambia.
4. **Teamspaces** (`teamspaces/store.go`): campo `Private bool json:"private"` en `Teamspace` (:29), columna
   `(SELECT COUNT(*) FROM zaca_teamspace_private zp WHERE zp.teamspace_id = teamspaces.id)` en `columns`
   (:26) y en `scan` (:394); `ordered` (:329, llamado en :87 Teamspaces y :232 Move) recibe el usuario y
   filtra con `ZacaSeesTeamspaceSQL("teamspaces.id","teamspaces.workspace_id",…)`; `is_default` sigue
   siendo la primera fila (D4: el por defecto nunca es privado, así que la primera es visible para todos).
   `Update/Move/Delete` (:142/:205/:268) exigen verlo (404). `resolveSpace` (`pages/helpers.go:109`)
   usa `teamspaces.Exists`: cambiar por `ZacaTeamspaceUsable`. D4 (`refuse_private_default`) en poner
   privado, mover y borrar.
5. **Rutas nuevas**: `teamspaces/zaca_store.go` + `teamspaces/zaca_routes.go` (access GET|PUT, members
   POST|DELETE, mismos cuerpos que el Rust) registradas con `r.HandleUndocumented(...)` (así no las pide
   `TestRoutesMatchOpenAPI`, `app/openapi_test.go:25`) desde un mount propio `app/mount_zaca_teamspaces.go`
   (cero hunks en el router de upstream). Patrón de handler: `server/PORTING.md`.
6. **Tests**: `server/internal/app/zaca_teamspaces_test.go` (package app): `Build(ctx, testConfig(t),
   Options{Version:"0.0.0-test", Frontend: fstest.MapFS{}})` + `server.Handler()` + `testdb.User/Workspace/
   Member/Session(t, server.Database(), …)` (testConfig está en `app/lifecycle_test.go:73`; solo SQLite).
   El test del `Zaca-Prueba`, `TestZacaPrivateTeamspaceHidesEverythingFromANonMember`, pone el teamspace en
   privado con SQL (`CREATE TABLE IF NOT EXISTS zaca_teamspace_private …; INSERT …`) y no con las rutas
   nuevas, para que compile sobre upstream y falle ahí (la página se ve). El test de fugas recorre
   `Router.Routes()` + `mcp/tools.json` + el socket (`collab/socket_test.go:257` como modelo), como el Rust.
   `testdb.Workspace` NO crea teamspace por defecto (ver `pages/pages_test.go:67-100`).
7. **Web**: la parte web del parche en Rust aplica limpia sobre zaca-go
   (`git apply --include='apps/web/*' /usr/local/share/orbit-parches/0002-teamspaces-privados.patch`).
   Comprobar con bun (el worktree no tiene node_modules: `bun install --frozen-lockfile` o enlazar los de
   `/home/ag-dev/webs/orbit`).
8. **Guardia** `zaca/guardia-docs.sh`: reescribir el awk para Go (funciones `^func `, ficheros `*.go` de
   `server/internal`, sin `_test.go`), marcas nuevas (`Visible(`, `ZacaVisiblePagesSQL`, `ZacaSeesTeamspaceSQL`,
   `ZacaTeamspaceUsable`, `ZacaUserSeesPage`, `readable(`, `visible(`), y regenerar la lista blanca con
   `--volcar` revisando una a una. PROPUESTA.md y ZACA-CHANGES.md: actualizar rutas y nombres.

## Cómo se prueba aquí (fleet, sin Docker)

- Go 1.26.8 en `/usr/bin/go`; `go build ./server/...` tarda ~1 min la primera vez.
- Tests por paquete: `go test ./server/internal/pages/ -run '^TestZaca'`. Solo SQLite: en fleet no hay
  Postgres, así que la rama Postgres de cada parche queda compilada pero sin ejecutar (se dice en el PR).
- `gofmt -l server` tiene que salir vacío; `go vet ./server/...` tras cambiar firmas.

## Trampas encontradas

- Los tests de `mailstore` son del paquete interno (`package mailstore`): ven todo; los de `pages` son
  `package pages_test` y solo ven lo exportado más sus propios ayudantes (`setup`, `run`, `client`,
  `paragraph`, `items`, `ids`; `ids()` imprime `título@posición`, no los ids).
- Un test que crea la tabla `zaca_*` con `CREATE TABLE IF NOT EXISTS` desde el test vale en SQLite y
  en Postgres (cada test tiene su base).
- `pages` importa `databases`, `pagefiles`, `collab` y `teamspaces`: un predicado compartido para el
  0002 no puede vivir en `pages`; va en la capa 3 (`access`), junto a `access.UserSeesProjectSQL`.
- `TestRoutesMatchOpenAPI` (`app/openapi_test.go`) exige que toda ruta esté en
  `packages/api/src/generated/openapi.json` salvo las registradas con `HandleUndocumented`: las rutas
  del 0002 van con eso.

## Bloqueos

(ninguno por ahora)
