#!/usr/bin/env bash
# Restaura una copia hecha con scripts/backup.sh.
#
# Uso:
#   scripts/restore.sh <directorio_de_la_copia>
#
# Detén Libredesk antes (docker compose stop app). La base de datos de destino se
# vacía y se recrea desde la copia. Usa las mismas variables que backup.sh.
# Después arranca la misma versión de Libredesk o una más nueva: --upgrade aplica
# las migraciones que falten.
set -euo pipefail

src="${1:?indica el directorio de la copia}"
DB_CONTAINER="${DB_CONTAINER:-libredesk_db}"
UPLOADS_DIR="${UPLOADS_DIR-./uploads}"
PGUSER="${PGUSER:-libredesk}"
PGDATABASE="${PGDATABASE:-libredesk}"
export PGUSER PGDATABASE

log() { printf '%s %s\n' "$(date -u +%FT%TZ)" "$*" >&2; }

[[ -f "$src/db.dump" ]] || { log "no hay db.dump en $src"; exit 1; }
log "comprobando las sumas SHA-256"
(cd "$src" && sha256sum -c --quiet SHA256SUMS)

if [[ "${YES:-}" != "1" ]]; then
	read -r -p "Se borrará el contenido actual de la base de datos '$PGDATABASE'. ¿Continuar? (escribe si) " ok
	[[ "$ok" == "si" ]] || { log "cancelado"; exit 1; }
fi

in_container=0
if command -v docker >/dev/null 2>&1 && docker inspect "$DB_CONTAINER" >/dev/null 2>&1; then
	in_container=1
fi
psql_() {
	if ((in_container)); then docker exec -i "$DB_CONTAINER" psql -v ON_ERROR_STOP=1 -U "$PGUSER" "$@"; else psql -v ON_ERROR_STOP=1 "$@"; fi
}
restore_() {
	if ((in_container)); then docker exec -i "$DB_CONTAINER" pg_restore -U "$PGUSER" "$@"; else pg_restore "$@"; fi
}

log "recreando la base de datos $PGDATABASE"
psql_ -d postgres -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '$PGDATABASE' AND pid <> pg_backend_pid();" >/dev/null
psql_ -d postgres -c "DROP DATABASE IF EXISTS \"$PGDATABASE\";"
psql_ -d postgres -c "CREATE DATABASE \"$PGDATABASE\" OWNER \"$PGUSER\";"

log "restaurando el volcado"
restore_ -d "$PGDATABASE" --no-owner --exit-on-error <"$src/db.dump"

if [[ -f "$src/uploads.tar.gz" && -n "$UPLOADS_DIR" ]]; then
	if [[ -d "$UPLOADS_DIR" ]]; then
		old="$UPLOADS_DIR.antes-de-restaurar-$(date +%Y%m%d-%H%M%S)"
		log "moviendo los adjuntos actuales a $old"
		mv "$UPLOADS_DIR" "$old"
	fi
	log "restaurando adjuntos en $UPLOADS_DIR"
	tar -xzf "$src/uploads.tar.gz" -C "$(dirname "$UPLOADS_DIR")"
fi

if [[ -f "$src/config.toml" ]]; then
	log "la copia incluye config.toml: comprueba que app.encryption_key coincide con la de la configuración actual"
fi
log "restauración terminada; arranca Libredesk con --upgrade si la versión es más nueva que la de la copia"
