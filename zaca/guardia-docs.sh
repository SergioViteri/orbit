#!/usr/bin/env bash
# Guardia estática del parche «teamspaces privados» (ZACA-CHANGES.md, sección «Guardia»).
#
# Qué hace: recorre apps/server/src y, por función de Rust, apunta cada lectura SQL de una tabla
# de docs (FROM/JOIN sobre pages, page_*, database_*, teamspaces). Una función que lee esas tablas
# tiene que (a) usar el filtro de visibilidad del parche o (b) estar en la lista blanca
# zaca/guardia-docs.lista con su motivo. Una función nueva que lee docs sin filtro y no está en la
# lista = falla (salida 1). Así una ruta nueva de upstream que lea docs por su cuenta se ve ANTES
# de compilar; el test de fugas (apps/server/tests/zaca_teamspaces.rs) es el complemento dinámico.
#
# Uso:  zaca/guardia-docs.sh [--listar|--volcar] [raíz del repo]
#   (sin opción)  comprueba; salida 0 todo en la lista, 1 hay lecturas nuevas, 2 error de uso.
#   --listar      imprime todas las lecturas (filtradas y no) con su estado.
#   --volcar      imprime la lista blanca en su formato con las lecturas actuales: las que ya
#                 estaban conservan su motivo, las nuevas salen con «REVISAR:» para rellenar.
#
# Granularidad: fichero::función. Una función que usa el filtro en alguna consulta se da por
# filtrada entera (el test de fugas cubre lo que esto no distingue). Los módulos #[cfg(test)]
# no cuentan. Solo bash+awk, para poder correrlo sobre un upstream recién bajado.

set -u
modo=comprobar
raiz=.
for arg in "$@"; do
    case "$arg" in
        --listar) modo=listar ;;
        --volcar) modo=volcar ;;
        -h|--help) sed -n '2,20p' "$0"; exit 0 ;;
        -*) echo "opción desconocida: $arg" >&2; exit 2 ;;
        *) raiz=$arg ;;
    esac
done
fuente=$raiz/apps/server/src
lista=$raiz/zaca/guardia-docs.lista
[ -d "$fuente" ] || { echo "no encuentro $fuente" >&2; exit 2; }

# Tablas que guardan docs o su pertenencia a un teamspace.
tablas='(pages|page_[a-z_]+|database_[a-z_]+|teamspaces)'
# Marcas de que la consulta pasa por el filtro del parche (o por su copia local en relations.rs).
filtro='visible[(]|visible_pages_sql|sees_teamspace_sql|teamspace_usable|require_visible|user_sees_page|retain_visible|readable[(]|page_in_open_place_sql'

# Una línea por función que lee docs: «fichero::fn<TAB>filtrada|sin_filtro<TAB>líneas».
escanear() {
    find "$fuente" -name '*.rs' | sort | while read -r fichero; do
        awk -v fichero="${fichero#"$raiz"/}" -v tablas="$tablas" -v filtro="$filtro" '
            function volcar() {
                if (lee) printf "%s::%s\t%s\t%s\n", fichero, fn, (filtrada ? "filtrada" : "sin_filtro"), lineas
                lee = 0; filtrada = 0; lineas = ""
            }
            /^[[:space:]]*#\[cfg\(test\)\]/ { volcar(); en_test = 1 }
            en_test { next }
            match($0, /^[[:space:]]*(pub(\([a-z]+\))?[[:space:]]+)?(async[[:space:]]+)?(unsafe[[:space:]]+)?fn[[:space:]]+[A-Za-z0-9_]+/) {
                volcar()
                fn = substr($0, RSTART, RLENGTH); sub(/.*fn[[:space:]]+/, "", fn)
            }
            /^[[:space:]]*\/\// { next }
            $0 ~ ("(FROM|JOIN)[[:space:]]+" tablas "([^a-z_]|$)") { lee++; lineas = lineas (lineas == "" ? "" : ",") NR }
            $0 ~ filtro { filtrada = 1 }
            END { volcar() }
        ' "$fichero"
    done
}

escaneo=$(escanear)
case "$modo" in
    listar)
        printf '%s\n' "$escaneo" | awk -F'\t' '{ printf "%-11s %s (líneas %s)\n", $2, $1, $3 }'
        exit 0 ;;
    volcar)
        printf '%s\n' "$escaneo" | awk -F'\t' -v lista="$lista" '
            BEGIN { while ((getline linea < lista) > 0) { if (linea ~ /^#/ || linea == "") continue; split(linea, p, "\t"); motivo[p[1]] = p[2] } }
            $2 == "sin_filtro" { printf "%s\t%s\n", $1, ($1 in motivo ? motivo[$1] : "REVISAR: ") }'
        exit 0 ;;
esac

[ -f "$lista" ] || { echo "falta la lista blanca $lista (créala con --volcar)" >&2; exit 2; }
resultado=$(printf '%s\n' "$escaneo" | awk -F'\t' -v lista="$lista" '
    BEGIN { while ((getline linea < lista) > 0) { if (linea ~ /^#/ || linea == "") continue; split(linea, p, "\t"); permitida[p[1]] = 1 } }
    $2 == "sin_filtro" { vista[$1] = 1; if (!($1 in permitida)) { nuevas++; print "NUEVA\t" $1 "\t(líneas " $3 ")" } }
    END {
        for (f in permitida) if (!(f in vista)) print "OBSOLETA\t" f
        exit nuevas > 0 ? 1 : 0
    }')
estado=$?
total=$(printf '%s\n' "$escaneo" | grep -c .)
sin=$(printf '%s\n' "$escaneo" | grep -c $'\tsin_filtro\t')
echo "guardia-docs: $total funciones leen tablas de docs; $sin sin filtro, en la lista blanca."
if [ -n "$resultado" ]; then
    printf '%s\n' "$resultado" | sort | awk -F'\t' '
        $1 == "NUEVA" { print "  FUGA POSIBLE: " $2 " lee docs sin el filtro y no está en zaca/guardia-docs.lista " $3 }
        $1 == "OBSOLETA" { print "  aviso: " $2 " está en la lista pero ya no lee docs (upstream la cambió o quitó); bórrala" }'
fi
if [ "$estado" -ne 0 ]; then
    echo "guardia-docs: FALLA. Revisa cada función nueva: si no fuga (o filtra de otra forma), añádela a la lista con su motivo (--volcar la imprime)."
    exit 1
fi
echo "guardia-docs: OK."
