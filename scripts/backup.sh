#!/usr/bin/env bash
# Copia de seguridad de Libredesk: base de datos, adjuntos y configuración.
#
# Uso:
#   scripts/backup.sh [directorio_destino]
#
# Variables (con sus valores por defecto para docker-compose.yml):
#   PGHOST=127.0.0.1 PGPORT=5432 PGUSER=libredesk PGDATABASE=libredesk PGPASSWORD=...
#   DB_CONTAINER=libredesk_db   Si existe ese contenedor, pg_dump se ejecuta dentro de él
#                               y no hace falta tener pg_dump instalado en el host.
#   UPLOADS_DIR=./uploads       Adjuntos con upload.provider = "fs". Vacío para omitirlos (S3).
#   CONFIG_FILE=./config.toml   Contiene la clave de cifrado: sin ella no se pueden
#                               descifrar los secretos guardados (contraseñas de buzones, tokens).
#   KEEP_DAYS=14                Las copias más antiguas se borran del destino.
#
# El resultado es un directorio libredesk-AAAAMMDD-HHMMSS con:
#   db.dump        pg_dump en formato custom (pg_restore)
#   uploads.tar.gz adjuntos
#   config.toml    copia de la configuración (permisos 600)
#   SHA256SUMS     sumas para comprobar la copia antes de restaurarla
set -euo pipefail

DEST_ROOT="${1:-./backups}"
DB_CONTAINER="${DB_CONTAINER:-libredesk_db}"
UPLOADS_DIR="${UPLOADS_DIR-./uploads}"
CONFIG_FILE="${CONFIG_FILE:-./config.toml}"
KEEP_DAYS="${KEEP_DAYS:-14}"
PGUSER="${PGUSER:-libredesk}"
PGDATABASE="${PGDATABASE:-libredesk}"
export PGUSER PGDATABASE

stamp="$(date +%Y%m%d-%H%M%S)"
dest="$DEST_ROOT/libredesk-$stamp"
umask 077
mkdir -p "$dest"

log() { printf '%s %s\n' "$(date -u +%FT%TZ)" "$*" >&2; }

# Base de datos. El formato custom comprime y permite restaurar tablas sueltas.
if command -v docker >/dev/null 2>&1 && docker inspect "$DB_CONTAINER" >/dev/null 2>&1; then
	log "volcando la base de datos desde el contenedor $DB_CONTAINER"
	docker exec "$DB_CONTAINER" pg_dump -U "$PGUSER" -d "$PGDATABASE" -Fc --no-owner >"$dest/db.dump"
else
	log "volcando la base de datos con el pg_dump local"
	pg_dump -Fc --no-owner >"$dest/db.dump"
fi
# Un volcado vacío o cortado no sirve: pg_restore debe poder leer su índice.
if command -v docker >/dev/null 2>&1 && docker inspect "$DB_CONTAINER" >/dev/null 2>&1; then
	docker exec -i "$DB_CONTAINER" pg_restore --list >/dev/null <"$dest/db.dump"
else
	pg_restore --list "$dest/db.dump" >/dev/null
fi

if [[ -n "$UPLOADS_DIR" && -d "$UPLOADS_DIR" ]]; then
	log "archivando adjuntos de $UPLOADS_DIR"
	tar -czf "$dest/uploads.tar.gz" -C "$(dirname "$UPLOADS_DIR")" "$(basename "$UPLOADS_DIR")"
else
	log "sin adjuntos locales (UPLOADS_DIR vacío o inexistente); con S3 activa el versionado del bucket"
fi

if [[ -f "$CONFIG_FILE" ]]; then
	cp "$CONFIG_FILE" "$dest/config.toml"
	chmod 600 "$dest/config.toml"
else
	log "AVISO: no se encontró $CONFIG_FILE; guarda app.encryption_key por otra vía"
fi

(cd "$dest" && sha256sum -- * >SHA256SUMS)
log "copia completa en $dest ($(du -sh "$dest" | cut -f1))"

# Rotación: borra solo directorios con el nombre que genera este script.
if [[ "$KEEP_DAYS" =~ ^[0-9]+$ && "$KEEP_DAYS" -gt 0 ]]; then
	find "$DEST_ROOT" -maxdepth 1 -type d -name 'libredesk-*' -mtime +"$KEEP_DAYS" -print -exec rm -rf {} + >&2
fi
