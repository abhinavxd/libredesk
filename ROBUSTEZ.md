# Robustez: cambios respecto a libredesk original

Esta copia de libredesk incorpora mejoras de fiabilidad y escalado inspiradas en cómo está construido Chatwoot. Este documento resume qué cambia y cómo se configura, fase a fase.

## Fase 1: fiabilidad de una instancia

### Webhooks persistentes

Antes, las entregas de webhooks y sus reintentos vivían en memoria y se perdían al reiniciar. Ahora:

- Cada evento se guarda en la tabla `webhook_deliveries` **antes** de enviarse, una fila por webhook suscrito.
- Un despachador reclama las entregas pendientes con `FOR UPDATE SKIP LOCKED`, así que varias instancias pueden enviar sin duplicar.
- Los errores de red y las respuestas 408, 425, 429 y 5xx se reintentan con espera creciente (5 s, 10 s, 20 s…, máximo 10 min). Los demás códigos marcan la entrega como fallida.
- Un reintento conserva el cuerpo, la firma y `X-Libredesk-Delivery-Id`; `X-Libredesk-Delivery-Attempt` indica el número de intento.
- Si se edita el webhook después de un intento, los reintentos pendientes se cancelan (comportamiento anterior).
- Si una instancia cae con una entrega reclamada, el bloqueo caduca y otra la reintenta.
- **Registro de entregas** en Admin → Integraciones → Webhooks → editar: estado, intentos, último código HTTP y botón para reintentar a mano las fallidas o canceladas.
- API: `GET /api/v1/webhooks/{id}/deliveries?status=&page=&page_size=` y `POST /api/v1/webhooks/{id}/deliveries/{delivery_id}/retry` (permiso `webhooks:manage`).

Configuración (`[webhook]`):

| Clave | Por defecto | Qué hace |
|---|---|---|
| `max_retries` | 3 | Reintentos tras el primer intento. |
| `retry_backoff` | 5s | Primera espera; se duplica en cada reintento. |
| `poll_interval` | 1s | Cada cuánto se buscan entregas programadas o creadas por otras instancias. |
| `delivery_retention` | 168h | Cuánto se conservan las entregas terminadas en el registro. |

### Reintento automático de mensajes salientes

Antes, un fallo al enviar dejaba el mensaje como `failed` y había que reintentarlo a mano. Ahora, si el error es **transitorio**, el mensaje sigue `pending` y se reintenta solo:

- Transitorios: errores de red y timeouts, 429 y 5xx de Telegram y WhatsApp (respetando `retry_after`), respuestas SMTP 4xx.
- Permanentes (se marcan `failed` al momento): datos inválidos, destinatario rechazado, SMTP 5xx, 4xx de las APIs.
- El orden se mantiene: mientras el mensaje más antiguo de una conversación espera su reintento, los siguientes de esa conversación también esperan.
- El reintento manual desde la interfaz reinicia el contador.

Configuración (`[message]`):

| Clave | Por defecto | Qué hace |
|---|---|---|
| `send_max_retries` | 5 | Reintentos antes de marcar `failed`. 0 los desactiva. |
| `send_retry_backoff` | 30s | Primera espera; se duplica (30 s, 1 min, 2 min…), máximo 30 min. |

Si el proveedor aceptó el mensaje pero la respuesta se perdió (timeout), el reintento puede duplicarlo; es el mismo compromiso "al menos una vez" de Chatwoot/Sidekiq.

### `/health` comprueba Redis

`GET /health` responde 503 si no contesta Postgres **o** Redis (sesiones, caché y colas dependen de él).

### Métricas Prometheus

Endpoint `/metrics` en un puerto aparte, para no exponerlo junto a la aplicación:

```toml
[app.metrics]
enabled = true
address = "127.0.0.1:9100"
token = ""   # opcional: Prometheus envía Authorization: Bearer <token>
```

Métricas principales:

- `libredesk_outgoing_messages_total{channel,result}` (sent, retry, failed) y `libredesk_outgoing_message_send_seconds`.
- `libredesk_webhook_deliveries_total{result}` y `libredesk_webhook_deliveries{status}` (pendientes y fallidas en 24 h).
- `libredesk_message_queue_depth{queue}`, `libredesk_websocket_clients`, `libredesk_db_connections{state}`.
- `libredesk_http_requests_total{method,status}` y `libredesk_http_request_seconds`.
- Memoria, goroutines y tiempo en marcha del proceso.

### Qué ya era fiable y no cambia

- **Correo entrante:** el IMAP vuelve a leer los correos recientes y descarta los ya guardados por `Message-ID`, así que un reinicio no pierde correos.
- **WhatsApp entrante:** ya usaba una cola duradera en Redis Streams.
- **Notificaciones por correo:** ya se guardaban en la base de datos.

### Actualizar

La migración `v2.10.0-rc.3.2` crea `webhook_deliveries` y añade `send_attempts` y `next_send_at` a `conversation_messages` (sin reescribir la tabla). Se aplica con `libredesk --upgrade`, como siempre.

## Fase 2: calidad en CI

- **Tests con detector de carreras:** el workflow de Go ejecuta `make test GO_TEST_FLAGS=-race`. Todo el suite pasa con `-race`.
- **Lint:** `.golangci.yml` (golangci-lint v2: errcheck, govet, ineffassign, staticcheck, unused, bodyclose, misspell y gofmt). El CI solo falla por avisos **nuevos** respecto a la base del cambio; los ~68 que ya traía el código original no bloquean. En local: `make lint`. golangci-lint debe compilarse con Go 1.27 (`go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0`), porque los binarios publicados están hechos con una versión anterior y no cargan el módulo.
- **Seguridad** (`.github/workflows/security.yml`, en cada push/PR a `main` y cada lunes):
  - `govulncheck`: vulnerabilidades conocidas en dependencias Go que el código llega a usar.
  - CodeQL para Go y JavaScript/TypeScript.
  - `pnpm audit` del frontend, de momento **informativo**: las alertas abiertas (vue-i18n, zod) solo se corrigen subiendo de versión mayor (vue-i18n 9 a 11, zod 3 a 4), lo que requiere migrar código.
- **Dependabot** (`.github/dependabot.yml`): actualizaciones semanales agrupadas de Go y npm, y mensuales de las GitHub Actions.
