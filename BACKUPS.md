# Copias de seguridad y restauración

## Qué hay que guardar

| Qué | Dónde | Por qué |
| --- | --- | --- |
| Base de datos Postgres | volumen `postgres-data` | Todo: conversaciones, contactos, configuración, usuarios. |
| Adjuntos | `./uploads` (con `upload.provider = "fs"`) o el bucket S3 | Ficheros enviados y recibidos, avatares, logos. |
| `config.toml` | junto al `docker-compose.yml` | Contiene `app.encryption_key`. **Sin esa clave no se pueden descifrar** las contraseñas de buzones, los tokens de canales ni los secretos de 2FA guardados en la base de datos. Guárdala también en un gestor de secretos. Si se filtra, cámbiala con `--rotate-encryption-key` (ver ROBUSTEZ.md); las copias anteriores siguen necesitando la clave antigua. |
| Redis (opcional) | volumen `redis-data` | Sesiones abiertas y webhooks recibidos pendientes de procesar. Perderlo cierra las sesiones y, como mucho, pierde las entregas que estaban en cola; no es imprescindible copiarlo. |

Los `docker-compose*.yml` arrancan Redis con `--appendonly yes`, así que un reinicio de Redis no
pierde las colas de entrada (WhatsApp, Messenger, Instagram, Telegram) más allá del último segundo.

## Copia con el script

```sh
# Desde el directorio del docker-compose.yml
scripts/backup.sh /ruta/a/backups
```

Genera `libredesk-AAAAMMDD-HHMMSS/` con `db.dump` (formato custom de `pg_dump`), `uploads.tar.gz`,
`config.toml` y `SHA256SUMS`. Si existe el contenedor `libredesk_db`, `pg_dump` se ejecuta dentro
de él; si no, usa el `pg_dump` local con las variables `PGHOST`, `PGUSER`, `PGPASSWORD`, `PGDATABASE`.
Comprueba que el volcado se puede leer y borra las copias de más de `KEEP_DAYS` días (14 por defecto).

Programación diaria con cron, a las 03:17:

```cron
17 3 * * * cd /opt/libredesk && scripts/backup.sh /var/backups/libredesk >>/var/log/libredesk-backup.log 2>&1
```

`pg_dump` hace una copia consistente sin parar Libredesk.

### Fuera del servidor

Una copia en el mismo disco no sirve si se pierde el servidor. Envía el directorio a otro sitio,
por ejemplo con `rclone copy /var/backups/libredesk remoto:libredesk-backups` o `restic backup`.
Las copias contienen datos personales y la clave de cifrado: cífralas en destino (restic lo hace
siempre) y restringe quién puede leerlas.

### Adjuntos en S3

Con `upload.provider = "s3"` el script no copia adjuntos. Activa el **versionado** del bucket y
una regla de ciclo de vida que borre versiones antiguas pasado un tiempo, o replica el bucket a
otra región. Así un borrado accidental se puede deshacer.

## Restaurar

```sh
docker compose stop app
scripts/restore.sh /ruta/a/backups/libredesk-20261205-031700
docker compose start app
```

El script comprueba las sumas, pide confirmación (o `YES=1`), recrea la base de datos, restaura el
volcado y los adjuntos (los actuales se mueven a `uploads.antes-de-restaurar-*`). Después:

1. Comprueba que `app.encryption_key` en `config.toml` es la misma que tenía la instalación copiada.
2. Arranca la misma versión de Libredesk o una más nueva. Si es más nueva, el `--upgrade` del
   docker-compose aplica las migraciones que falten; las migraciones toman un bloqueo en Postgres,
   así que da igual cuántas instancias arranquen a la vez.
3. Los agentes tendrán que iniciar sesión otra vez si Redis también se ha perdido.

## Probar las copias

Una copia que nunca se ha restaurado no está probada. Una vez al mes, restaura la última copia en
una base de datos aparte y comprueba que tiene datos recientes:

```sh
YES=1 PGDATABASE=libredesk_prueba DB_CONTAINER=libredesk_db UPLOADS_DIR= scripts/restore.sh /var/backups/libredesk/libredesk-...
docker exec libredesk_db psql -U libredesk -d libredesk_prueba -c "SELECT max(created_at) FROM conversations"
docker exec libredesk_db psql -U libredesk -d postgres -c "DROP DATABASE libredesk_prueba"
```

## Recuperación a un momento concreto

`pg_dump` diario puede perder hasta un día de datos. Si eso es demasiado, archiva el WAL de Postgres
con [pgBackRest](https://pgbackrest.org) o [WAL-G](https://github.com/wal-g/wal-g): permiten restaurar
a cualquier segundo y hacer copias incrementales. Con Postgres gestionado (RDS, Cloud SQL, etc.),
la recuperación a un momento concreto suele venir incluida; actívala y fija la retención.
