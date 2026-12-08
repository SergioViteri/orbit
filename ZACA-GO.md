# Porte de los parches de Zacatrus al servidor en Go

Ficha: Notion «Orbit: upstream ha reescrito el servidor en Go; hay que rehacer en Go 5 de nuestros
parches antes de poder actualizar». Upstream (coollabsio/orbit) reescribió el servidor de Rust a Go el
6-dic-2026 (ef3cbaa, PR #205); la v0.5.1 es la última en Rust. Este fichero es el estado del porte y
las decisiones tomadas; lo lee la sesión siguiente antes de tocar nada.

## Dónde está cada cosa

- **Rama base: `zaca-go`** (fork SergioViteri/orbit) = `upstream/main` en Go (b1d05f4f, 7-dic-2026)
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
| 0002 teamspaces-privados | en curso | | el grande: filtro, tablas, rutas, web, test de fugas y guardia (plan abajo) |
| 0003 aviso-falso-segundo-plano | **QUITAR** (D3) | | ya en upstream 743fc2ef |
| 0004 remitente-solo-envio | **hecho** (8-dic) | [#6](https://github.com/SergioViteri/orbit/pull/6) | `mailstore/zaca_send_only.go`, 1 hunk en SendReadiness |
| 0005 spam-del-relay | **hecho** (8-dic) | [#8](https://github.com/SergioViteri/orbit/pull/8) | `mailstore/zaca_relay_spam.go`, `zaca_rspamd.go`; el controlador se lee del entorno en cada movimiento (D5) |
| 0006 send-only-no-local | **hecho** (8-dic) | [#7](https://github.com/SergioViteri/orbit/pull/7) | encima del 0004: su PR tiene como base `dev/go-0004-remitente-solo-envio` |

Orden de fusión: 0001, 0004, 0006 (tras el 0004, reapuntar su PR a la base), 0005, 0002.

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
