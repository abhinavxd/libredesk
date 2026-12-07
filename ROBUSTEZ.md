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

## Fase 3: varias instancias (escalado horizontal)

Varias instancias pueden compartir la misma base de datos y el mismo Redis detrás de un balanceador, **sin sesiones pegajosas**. Se activa en la configuración:

```toml
[app.cluster]
enabled = true
mode = "all"   # all | web | worker
```

Sin `[app.cluster]` (o con `enabled = false`) todo funciona como antes, en una sola instancia.

### Qué se comparte entre instancias

- **Websockets de agentes:** los eventos (mensajes nuevos, cambios de conversación, escritura, disponibilidad, expulsión de sesión) viajan por Redis Pub/Sub a todas las instancias, y cada una decide qué agentes **conectados a ella** pueden verlos. Así no se envía a nadie una conversación a la que no tiene acceso.
- **Widget de chat en vivo:** la respuesta de un agente llega al cliente aunque su widget esté conectado a otra instancia.
- **Presencia:** un agente con la app abierta en otra instancia no se marca como desconectado al cerrar una pestaña.
- **Cachés en memoria:** al cambiar ajustes, plantillas, proveedores de inicio de sesión, inboxes, reglas de automatización o agentes (permisos, roles, equipos, desactivación), el resto de instancias recarga su copia al momento. Antes, un agente desactivado podía seguir operando hasta 10 minutos en otra instancia.

### Qué se reparte para no hacerlo dos veces

- **Jobs programados** (autoasignación, SLA y sus avisos, quitar el posponer, correos de continuidad, limpiezas, monitor de disponibilidad, sincronización de plantillas de WhatsApp, embeddings): cada uno corre en **una sola instancia** que mantiene una concesión en Redis. Si esa instancia se para o pierde Redis, otra lo retoma en unos 10-30 segundos. Los disparadores horarios de automatizaciones se ejecutan una vez por hora en todo el clúster.
- **Buzones IMAP y bots de Telegram por polling:** cada uno lo lee una sola instancia, con el mismo mecanismo de concesión.
- **Cola de mensajes salientes:** cada instancia **reclama** en la base de datos (`FOR UPDATE SKIP LOCKED`) solo los mensajes que puede enviar ya, durante 5 minutos. Dos instancias nunca reclaman el mismo mensaje, se mantiene el orden dentro de cada conversación, y si una instancia muere a mitad de envío otra lo retoma cuando caduca el reclamo.
- Los webhooks ya eran seguros con varias instancias desde la fase 1, y WhatsApp entrante usa Redis Streams con grupo de consumidores.

### Modos

- `all` (por defecto): sirve la web y hace trabajo de fondo. Lo normal es tener N instancias iguales.
- `web`: solo la web (API, websockets, webhooks de canales) y el procesado de lo que recibe. No ejecuta jobs, no lee buzones y no envía la cola saliente.
- `worker`: jobs, lectura de buzones y envío de la cola saliente, sin servir la web. Con `[app.metrics]` activado, `GET /health` en esa dirección responde `ok` mientras la base de datos y Redis respondan.

Hace falta al menos una instancia `all` o `worker`, o no se enviarán mensajes ni correrán los jobs.

### Actualizar

La migración `v2.10.0-rc.3.3` añade `send_locked_until` a `conversation_messages` (sin reescribir la tabla). Se aplica con `libredesk --upgrade`.

### Verificado

Además de los tests (dos hubs y dos inboxes de chat en vivo sobre un Redis simulado, reclamo concurrente de 8 instancias sobre Postgres, traspaso de jobs y de buzones), se probó con dos binarios reales: un agente con el websocket en la instancia B recibió los cambios de disponibilidad hechos en la A; al parar la A, los 12 jobs pasaron a la B; y una instancia `worker` no abrió el puerto web pero sí respondió en `/health`.

## Fase 4: funcionalidad

### Telegram

- **Respuestas con formato:** negrita, cursiva, subrayado, tachado, enlaces, código, citas y listas se envían con el formato HTML de Telegram. Si la respuesta no cabe en un solo mensaje (4096 caracteres) o Telegram rechaza el formato, se envía como texto plano, troceada como antes.
- **Mensajes editados:** cuando el cliente edita un mensaje en Telegram, el mensaje se actualiza en la conversación, se marca como "editado" y el texto original queda visible al pasar el ratón.

### Verificación en dos pasos (2FA)

Cada agente puede activarla en **Cuenta > Perfil**: escanea un QR con una app de autenticación (Google Authenticator, 1Password, Authy...) y confirma un código. Recibe **10 códigos de recuperación** de un solo uso, que solo se muestran una vez (se pueden copiar o descargar y regenerar más tarde).

- Al entrar con contraseña, se pide el código de la app o un código de recuperación. El paso intermedio caduca a los 5 minutos o tras 5 códigos erróneos.
- Cada código de la app solo vale una vez, aunque lleguen varias peticiones a la vez.
- El secreto se guarda cifrado con `app.encryption_key`; los códigos de recuperación, como hash SHA-256.
- Desactivarla pide contraseña y código. Un administrador (permiso `users:manage`) puede restablecerla desde la ficha del agente si este pierde el móvil y los códigos.
- El inicio de sesión con OIDC no pide 2FA: eso lo gestiona el proveedor de identidad. Las API keys tampoco, porque son una credencial aparte.
- Migración `v2.10.0-rc.3.4` (tablas `user_two_factor` y `user_recovery_codes`).

### Fusión de contactos

En la ficha de un contacto, **menú (⋮) > Fusionar con otro contacto** (o desde la paleta de comandos): se busca el duplicado por nombre, correo o teléfono y se fusiona en el contacto abierto, que es el que se conserva.

- Pasan al contacto conservado las conversaciones, los mensajes que envió, sus notas, sus identidades de canal (Telegram, WhatsApp...) y los envíos de campañas del widget.
- Los datos que falten en el conservado (apellido, teléfono, país, avatar, ID externo, atributos personalizados) se copian del duplicado; si ambos tienen un valor, se queda el del conservado. El correo solo se copia si ninguno de los dos está ligado a un ID externo.
- Todo ocurre en una transacción, con los dos contactos bloqueados, y el duplicado se elimina. Queda una nota en el contacto con el nombre y el número del duplicado.
- Requiere los permisos `contacts:write` y `contacts:delete`. Funciona también con visitantes del chat en vivo: si uno de los dos era contacto, el resultado es contacto.
- `POST /api/v1/contacts/{id}/merge` con `{"merge_contact_id": N}`.

### Bots externos (webhook)

Además de los asistentes de IA, en **Admin > IA > Asistentes** se puede crear un asistente de tipo **Bot externo (webhook)**: un servicio propio (un menú, un flujo de pedidos, otro motor de IA...) que atiende las conversaciones que se le asignan, igual que un asistente (por regla de automatización o a mano). Se muestra con su nombre y avatar, respeta el límite de turnos y el equipo de respaldo, y sus traspasos y resoluciones cuentan en las estadísticas del asistente.

- **Qué recibe:** por cada mensaje nuevo del cliente, un `POST` a su URL con el evento `message.incoming`: datos de la conversación, del contacto, el mensaje (texto y adjuntos) y los últimos 20 mensajes públicos, cada uno marcado como `contact`, `participant`, `agent` o `bot`. Va firmado en `X-Libredesk-Signature` (`sha256=` + HMAC-SHA256 del cuerpo con el secreto del bot), como los webhooks.
- **Cómo responde:** en la propia respuesta HTTP, con `{"reply": "...", "action": "handoff" | "resolve", "reason": "..."}` (todo opcional; la respuesta admite Markdown), o más tarde con su token: `POST /api/v1/bot/conversations/{uuid}/actions` y `Authorization: Bearer <token>`, con el mismo cuerpo.
- **Si falla:** se reintenta ante errores de red, 408, 429 y 5xx (3 intentos, 15 s cada uno, configurable con `ai_agent.bot_timeout`). Si no hay forma de contactarlo, la conversación pasa a una persona con una nota que lo explica, para que el cliente nunca se quede esperando.
- **Seguridad:** el token solo sirve en conversaciones asignadas al bot (tras un traspaso responde 409), deja de funcionar si el bot se desactiva y se puede regenerar. Secreto y token se guardan cifrados con `app.encryption_key`. Las llamadas al bot pasan por la protección SSRF y no siguen redirecciones.
- Migración `v2.10.0-rc.3.5` (tabla `ai_assistant_webhooks`).

### Canal API genérico

Un buzón de tipo **API** (Admin > Canales > Buzones > Nuevo > API) conecta cualquier sistema propio (una app móvil, un portal de clientes, otra plataforma de mensajería) sin escribir un canal nuevo:

- **Mensajes del cliente:** `POST /api/v1/channels/api/{uuid}/messages` con `Authorization: Bearer <token>` y `{"contact": {"identifier": "...", "first_name": "...", "email": "..."}, "message_id": "...", "content": "...", "attachments": [{"name": "...", "content_type": "...", "data": "<base64>"}]}`. El contacto se identifica por su `identifier` en ese buzón (y se enlaza por email si llega uno); el mensaje cae en su conversación abierta, o reabre la última según la ventana de reapertura. `message_id` hace la llamada idempotente: repetirla no duplica el mensaje.
- **Respuestas de los agentes:** si se indica una URL de webhook, cada respuesta pública se envía allí como `message.created` (conversación, identificador del contacto, contenido HTML y texto, adjuntos en base64), firmada en `X-Libredesk-Signature` con el secreto del buzón y con `X-Libredesk-Delivery-Id` para descartar duplicados. Los errores de red, 408, 429 y 5xx se reintentan como en el resto de canales (respetando `Retry-After`); el resto de 4xx marca la respuesta como fallida. Sin URL, las respuestas solo se guardan en Libredesk.
- **Seguridad:** token y secreto se generan al crear el buzón, se guardan cifrados y no aparecen en el listado; solo `inboxes:manage` puede verlos. Un buzón desactivado rechaza mensajes (409). Las entregas pasan por la protección SSRF y no siguen redirecciones.
- Migración `v2.10.0-rc.3.6` (valor `api` en el tipo `channels`).

### Facebook Messenger e Instagram

Dos canales nuevos (Admin > Canales > Buzones > Nuevo > Messenger / Instagram) sobre la plataforma de mensajería de Meta, con el mismo código para ambos:

- **Alta:** se indica el ID de la página, un token de página de larga duración (`pages_messaging`, y `instagram_manage_messages` para Instagram) y la clave secreta de la app. Al guardar se comprueba el token con Meta, se rellena el nombre de la página (o la cuenta de Instagram vinculada, que se detecta sola) y se suscribe la app a los mensajes de la página. La página de edición muestra la URL de devolución de llamada y el token de verificación que hay que pegar en la configuración de Webhooks de la app de Meta.
- **Mensajes del cliente:** llegan al webhook firmado (`X-Hub-Signature-256` con la clave de la app); una firma incorrecta se rechaza con 403. Se guardan textos, imágenes, vídeos, audios y archivos (descargados del CDN de Meta), ubicaciones como enlace a mapas, botones pulsados (postbacks) y, para lo que no se puede descargar, el enlace. Cada mensaje se guarda una sola vez aunque Meta lo reenvíe, se ignoran los ecos de la propia página y el nombre del contacto se pide a Meta la primera vez. Si algo falla se responde 503 para que Meta lo reintente. Una misma app de Meta envía los eventos de todas sus páginas a la misma URL: cada evento se dirige al buzón de su página, solo entre buzones de la misma app.
- **Respuestas:** texto (troceado a 2000 caracteres en Messenger y 1000 bytes en Instagram) y adjuntos (subidos en Messenger; en Instagram, por URL firmada temporal, porque Meta solo los acepta así). Los límites de uso y errores temporales de Meta se reintentan como en el resto de canales; un token caducado marca el buzón con error de credenciales. Por defecto solo se puede responder en las 24 horas siguientes al último mensaje del cliente; con la opción **Responder hasta 7 días después** se usa la etiqueta `HUMAN_AGENT` (requiere que Meta apruebe el permiso).
- Los adjuntos solo se descargan de los CDN de Meta (`fbsbx.com`, `fbcdn.net`, `cdninstagram.com`...) y nunca de direcciones privadas, aunque alguien consiguiera firmar un webhook falso; si la URL no es de Meta se guarda solo el enlace.
- Token y clave secreta se guardan cifrados y no se devuelven en la API. `meta.api_url` en la configuración permite apuntar a otro servidor (solo para pruebas).
- Migración `v2.10.0-rc.3.7` (valores `messenger` e `instagram` en el tipo `channels`).

### Proveedor de IA DeepSeek

- En **Administración > IA**, el preset **DeepSeek** rellena `https://api.deepseek.com` y el modelo `deepseek-flash` (los nombres antiguos `deepseek-chat` y `deepseek-reasoner` se retiraron en julio de 2026). Usa el mismo cliente compatible con OpenAI que el resto de proveedores, con reintentos y límites de uso incluidos.
- `deepseek-flash` lee imágenes con el mismo formato que OpenAI, así que el preset deja activada la opción **El modelo soporta entrada de imagen**; `deepseek-v4-pro` no lee imágenes y hay que desactivarla.
- El **esfuerzo de razonamiento** se envía como `reasoning_effort`: `none` desactiva el modo de razonamiento (el preset lo deja así por rapidez) y `low`, `high` o `max` lo activan.
- Con herramientas, DeepSeek exige que se le reenvíe el razonamiento de todos los turnos anteriores. Dentro de una misma ejecución del asistente se reenvía. Si en el historial hay respuestas sin razonamiento guardado (por ejemplo, conversaciones anteriores del copiloto), esa petición se hace sin modo de razonamiento para que DeepSeek no la rechace. Con otros proveedores el razonamiento no se guarda ni se envía.
- DeepSeek no tiene modelo de embeddings: se rechaza para ese tipo, y la base de conocimiento necesita otro proveedor (OpenAI, Ollama...).

### Mapas de calor en Informes

- **Informes > Resumen** muestra dos mapas de calor (día × hora): **Tráfico de conversaciones** (conversaciones creadas) y **Resoluciones** (conversaciones resueltas). Cada uno tiene su propio periodo (7, 14 o 30 días), filtro por buzón y descarga en CSV con todas las horas, incluidas las vacías.
- Los días y las horas se calculan en la zona horaria del espacio de trabajo, no en la del navegador. La intensidad de cada casilla es relativa a la hora con más actividad del periodo mostrado; al pasar el ratón se ve el número exacto.
- Las tarjetas de conversaciones abiertas y estado de los agentes, y los mapas de calor, llevan la etiqueta **En vivo**: reflejan el estado actual y se actualizan solas cada 5 minutos, sin depender del rango de fechas de arriba.
- Endpoint `GET /api/v1/reports/overview/heatmap?metric=conversations|resolutions&days=7&inbox_id=0` (permiso `reports:manage`).

## Fase 5: riesgos de producción

### Migraciones seguras con varias instancias

- `--install` y `--upgrade` toman un *advisory lock* de Postgres (`pg_advisory_lock`) antes de tocar el esquema. Si arrancan varias instancias a la vez (el `docker-compose` ejecuta `--install --idempotent-install` y `--upgrade` en cada arranque), una migra y las demás esperan; al obtener el bloqueo vuelven a mirar qué falta y encuentran la base de datos al día. El bloqueo vive en una conexión dedicada: si el proceso muere, Postgres lo libera solo.
- Las migraciones nuevas pueden declararse con `txFn`: se ejecutan en una transacción junto con el registro de la versión, así que un fallo no deja la migración a medias ni la marca como aplicada. Las antiguas siguen con `fn` (son idempotentes, y alguna usa `CREATE INDEX CONCURRENTLY`, que no admite transacción).

### Cola duradera para Messenger, Instagram y Telegram

- Los webhooks de Messenger, Instagram y Telegram (modo webhook) ya no procesan el mensaje mientras el proveedor espera. Se comprueba la firma o el token secreto, se guarda la entrega en un stream de Redis (`libredesk:inbound`) y se responde 200; unos workers en segundo plano la procesan. Es el mismo mecanismo que ya usaba WhatsApp: entrega al menos una vez, reintento de lo que falla, reparto entre instancias por grupo de consumidores y `libredesk:inbound:dead` para las entregas que fallan 50 veces.
- Una base de datos lenta o una descarga de adjuntos larga ya no provoca que Meta o Telegram den el webhook por fallido, y un reinicio no pierde entregas aceptadas pero aún no procesadas. Los mensajes siguen guardándose una sola vez por su id.
- Si Redis no está disponible al guardar la entrega, se procesa en el momento, como antes; si eso también falla se responde 503 para que el proveedor reintente.
- El canal API sigue siendo síncrono: es el cliente quien llama, necesita el `conversation_uuid` en la respuesta y ya reintenta con `message_id` idempotente.
- Los `docker-compose*.yml` arrancan Redis con `appendonly yes` para que las colas sobrevivan a un reinicio de Redis.

### Bloqueo de cuenta y límite por API key

- **Bloqueo de cuenta:** 10 intentos fallidos en 15 minutos (contraseña o código de verificación en dos pasos) bloquean la cuenta hasta que pasan esos 15 minutos, vengan de la IP que vengan. Mientras dura, el login responde 429 con los minutos que faltan, aunque la contraseña sea correcta. Los códigos 2FA erróneos cuentan por usuario aunque se pidan desafíos nuevos. Un inicio de sesión correcto o un restablecimiento de contraseña borran el contador. Los contadores están en Redis, compartidos por todas las instancias; si Redis no responde, no se bloquea a nadie. Se configura en `[rate_limit.login_lockout]` (`max_attempts = 0` lo desactiva).
- **Límite por API key:** las peticiones autenticadas con API key tienen un límite propio de 600 por minuto por clave (`[rate_limit.api]`), independiente de la IP. Al superarlo se responde 429 con `Retry-After`. En Redis se guarda un hash de la clave, no la clave.

### Copias de seguridad

- Guía en [BACKUPS.md](BACKUPS.md): qué guardar (incluida la clave de cifrado de `config.toml`), copia diaria con `scripts/backup.sh`, copia fuera del servidor, versionado en S3, restauración con `scripts/restore.sh`, prueba mensual de restauración y recuperación a un momento concreto con pgBackRest o WAL-G.
- `scripts/backup.sh` vuelca la base de datos (`pg_dump -Fc`, dentro del contenedor si existe), archiva los adjuntos, copia `config.toml`, comprueba que el volcado se puede leer, genera sumas SHA-256 y rota las copias antiguas. `scripts/restore.sh` verifica las sumas, recrea la base de datos y restaura volcado y adjuntos.

## Fase 6: operación

### Alertas y panel de Grafana

- `deploy/monitoring/alerts.yml`: 15 reglas de alerta de Prometheus, con descripciones en español. Cubren instancia caída o reiniciándose en bucle, más del 5% de respuestas 5xx, latencia p95 por encima de 2 s, pánicos, picos de errores en el log, envíos salientes fallidos por canal, colas atascadas (en memoria, webhooks en Redis, webhooks salientes), webhooks descartados tras 50 intentos, pool de conexiones agotado, ataques de fuerza bruta al login y memoria alta.
- `deploy/monitoring/alerts_test.yml` comprueba con `promtool test rules` que las alertas principales saltan con series de ejemplo; el CI lo ejecuta en el job `monitoring` del flujo Go.
- `deploy/monitoring/grafana-dashboard.json`: panel importable con estado, HTTP (peticiones y latencias p50/p95/p99), mensajes por canal, tiempos de envío, colas, webhooks, base de datos, memoria, websockets, inicios de sesión fallidos, errores por componente y tareas periódicas. Tiene un selector de instancia.
- `deploy/monitoring/prometheus.yml`: ejemplo de scrape con el token de `[app.metrics]`.
- Métricas nuevas: `libredesk_stream_entries` (webhooks pendientes y descartados en Redis), `libredesk_login_failures_total`, `libredesk_error_logs_total`, `libredesk_panics_total` y `libredesk_retention_deleted_total`.

### Seguimiento de errores y pánicos

- **Pánicos:** un pánico en un manejador HTTP ya no tumba el proceso. La petición recibe un 500, el pánico se registra en el log con su traza y se cuenta en `libredesk_panics_total`.
- **Errores:** cada línea de log de nivel error se cuenta por componente (`libredesk_error_logs_total`), sin configurar nada.
- **Sentry:** con `[app.error_tracking] dsn` (Sentry o un servicio compatible como GlitchTip), los errores del log y los pánicos se envían agrupados por componente, origen y mensaje, con los campos del log como contexto. No se envían cuerpos de petición, cookies ni cabeceras.
- **Trazas:** `traces_sample_rate` registra esa fracción de las peticiones HTTP como transacciones de rendimiento. Las rutas se agrupan sustituyendo ids y uuids, y se continúan las trazas que llegan con la cabecera `sentry-trace`.

### Rotación de la clave de cifrado

1. Pon la clave nueva en `app.encryption_key`.
2. Para las instancias.
3. Ejecuta `LIBREDESK_OLD_ENCRYPTION_KEY=<clave anterior> libredesk --rotate-encryption-key`.
4. Arranca las instancias con la clave nueva.

- El comando recorre las tablas que guardan secretos (buzones, OIDC, ajustes, proveedores y herramientas de IA, bots, webhooks, enlaces de contexto y 2FA), incluidos los secretos anidados en documentos JSON, y vuelve a cifrar cada valor `enc:`.
- Todo ocurre en una sola transacción y con el bloqueo de esquema: si un valor no se descifra con ninguna de las dos claves, no se cambia nada y se indica la tabla, la columna y la fila.
- Repetirlo es seguro: los valores que ya están con la clave nueva se dejan como están.

### Retención de datos

- `[retention]` en `config.toml` activa un trabajo diario, que en un clúster corre en una sola instancia. Borra:
  - conversaciones resueltas o cerradas cuyo último mensaje tenga más de `conversation_days` días, con sus mensajes;
  - contactos y visitantes que se hayan quedado sin conversaciones y no se hayan actualizado en `contact_days` días;
  - entradas del registro de actividad de agentes de más de `activity_log_days` días.
- Por defecto todo está a 0, es decir, no se borra nada.
- Las conversaciones abiertas, pospuestas o en espera nunca se borran.
- Los ficheros adjuntos los elimina después la limpieza de adjuntos huérfanos, que ya existía.
- Se borra por lotes de 500 para no bloquear el resto de la aplicación. Cada ejecución queda en el log y en las métricas `libredesk_retention_deleted_total` y `libredesk_scheduled_job_runs_total{job="retention"}`.

## Fase 7: dependencias y tests E2E

### vue-i18n 11 y zod 4

- **vue-i18n 11:** la aplicación ya usaba el modo de composición (`legacy: false`), así que no ha hecho falta cambiar código. vue-i18n 9 y 10 ya no reciben parches de seguridad.
- **zod 4:** se cambiaron los 24 esquemas de formularios a la sintaxis nueva (`{ error: ... }` en vez de `required_error` e `invalid_type_error`; `z.record` lleva el tipo de la clave).
- **Adaptador:** `@vee-validate/zod` solo funciona con zod 3, así que se ha sustituido por `shared-ui/lib/zodSchema.js`. Se comporta igual:
  - agrupa los errores por campo, también dentro de uniones y listas;
  - rellena los valores por defecto;
  - indica qué campos son obligatorios.
- **Mensaje de campo obligatorio:** zod 4 dice "Invalid input: expected string, received undefined" cuando falta un campo. Ahora se muestra "Requerido" (traducido a cada idioma) en la aplicación y en el widget, salvo que el esquema traiga su propio mensaje.
- **Auditoría de dependencias:** se añadieron overrides en `pnpm-workspace.yaml` para versiones parcheadas dentro de la misma versión mayor (postcss-selector-parser, cross-spawn, ws y joi). `pnpm audit --prod` no muestra vulnerabilidades.

### Tests E2E de las funciones nuevas

- **Messenger** (`integration/meta/messenger.cy.js`), contra el sustituto de la Graph API:
  - comprobación de la página y suscripción;
  - verificación del webhook;
  - rechazo de firmas falsas;
  - entregas duplicadas;
  - nombre del contacto;
  - respuesta del agente.
- **Canal API** (`integration/api/channel.cy.js`):
  - credenciales que no aparecen en el buzón;
  - token incorrecto;
  - mensajes idempotentes con adjunto;
  - respuesta del agente entregada al webhook con firma válida, también cuando la primera entrega falla.
- **Seguridad de la cuenta** (`api/accountSecurity.cy.js`):
  - bloqueo tras contraseñas erróneas, también para la contraseña correcta;
  - el bloqueo es por cuenta;
  - activar 2FA;
  - inicio de sesión en dos pasos;
  - bloqueo tras códigos erróneos;
  - el administrador puede desactivar el 2FA de un agente.

  Los códigos TOTP los genera la tarea `totp` de `cypress.config.js`.
- **Mapa de calor** (`api/reportsHeatmap.cy.js`):
  - rango de días;
  - conversaciones y resoluciones de un buzón;
  - tope de 31 días;
  - métrica desconocida.
- **DeepSeek** (`api/aiProviders.cy.js`):
  - se guarda para completado sin devolver la clave;
  - se rechaza para embeddings.
- **CI:** la CI usa un umbral de bloqueo de 3 intentos (`LIBREDESK_RATE_LIMIT__LOGIN_LOCKOUT__MAX_ATTEMPTS`), para que el test no choque con el límite de peticiones de inicio de sesión por dirección.

## Fase 8: funcionalidad

### Informes por agente, equipo, buzón y etiqueta

- **Página nueva** en Informes → Desglose (`/reports/breakdown`). Para cada agente, equipo, buzón o etiqueta muestra, en hoy, 7, 30 o 90 días:
  - conversaciones nuevas, resueltas y abiertas ahora;
  - respuestas enviadas por agentes;
  - tiempo medio hasta la primera respuesta y hasta la resolución;
  - valoración media de CSAT y número de valoraciones.
- **Tabla:** se puede ordenar por cualquier columna, buscar por nombre y ocultar las filas sin actividad.
- **Agentes y equipos** tienen además una fila "Sin asignar". Una conversación con varias etiquetas cuenta en cada una.
- **CSV:** el botón "Descargar CSV" (o `GET /api/v1/reports/breakdown?group_by=agent|team|inbox|tag&days=N&format=csv`) exporta las mismas filas.
  - Lleva BOM para que Excel lo abra como UTF-8.
  - Los nombres que empiezan por `=`, `+`, `-` o `@` se escapan para que una hoja de cálculo no los ejecute como fórmula.
- **Consulta:** es una sola consulta SQL, que solo recorre las conversaciones creadas o resueltas en el periodo y las abiertas.

### Antivirus para adjuntos (ClamAV)

- **Activación:** con `[upload.antivirus] enabled = true`, cada archivo se analiza con ClamAV antes de guardarse.
  - Cubre todo lo que se guarda: lo que suben los agentes, los avatares y los adjuntos que llegan por email, chat web, WhatsApp, Messenger, Instagram, Telegram o el canal API.
  - Se usa el protocolo de clamd (INSTREAM), así que no hace falta ninguna librería ni binario de ClamAV en la aplicación.
  - Las miniaturas no se vuelven a analizar, porque salen de imágenes ya analizadas.
- **Archivo con virus:**
  - si lo sube un agente, se rechaza con un 400 que nombra la firma encontrada;
  - si llega en un mensaje entrante, se descarta solo ese adjunto: el mensaje y los demás adjuntos se guardan, y queda un aviso en el log.
- **Si ClamAV no responde:** por defecto el archivo se guarda sin analizar y se registra un error. Con `fail_closed = true` se rechaza.
- **Contenedor:** el servicio `clamav` está en `docker-compose.antivirus.yml`, que se añade a cualquiera de los otros compose: `docker compose -f docker-compose.yml -f docker-compose.antivirus.yml up -d`. Después se configura `address = "clamav:3310"`.
  - Usa `clamav/clamav-debian`, que existe para amd64 y arm64; `clamav/clamav` solo existe para amd64.
  - Va en un archivo aparte porque algunas plataformas (Coolify) ignoran los perfiles y descargan todos los servicios.
- **Métrica y alertas:**
  - la métrica es `libredesk_antivirus_scans_total{result="clean|infected|error"}`;
  - `LibredeskAntivirusUnavailable` avisa si fallan los análisis durante 10 minutos;
  - `LibredeskVirusFound` avisa si se ha bloqueado algún archivo.

### Traducciones

- **Francés, portugués de Brasil y sueco**, que estaban en torno al 90%, quedan completos, igual que inglés y español.
- **Errores corregidos** que se veían en pantalla:
  - en 8 idiomas, incluido el español, botones y mensajes como "Nuevo", "Eliminar" o "No encontrado" llevaban un `{name}` que nadie rellena, y salía "Nuevo {name}" o un hueco;
  - en portugués se habían traducido los nombres de los marcadores (`{retornados}` en vez de `{returned}`);
  - una barra `|` partía un texto en formas de plural.
- **Test:** `TestLanguageFiles` comprueba en cada idioma que:
  - no hay claves que el inglés no tenga;
  - no hay marcadores que el código no pase;
  - no hay `|` donde el inglés no los tiene.
- **Idiomas incompletos:** el resto está en torno al 50%. Lo que falta se muestra en inglés, porque el servidor combina cada idioma con en-US. `scripts/i18n_coverage.py` muestra el porcentaje de cada idioma, y `scripts/i18n_coverage.py de-DE` saca las claves pendientes con su texto en inglés, listas para traducir.

### Embeddings con DeepSeek

- La API de DeepSeek no tiene endpoint de embeddings, solo de chat. Por eso:
  - el servidor rechaza DeepSeek como proveedor de embeddings con un mensaje que propone OpenAI u Ollama;
  - el formulario lo explica.
- Para la base de conocimiento con DeepSeek en el chat se puede usar Ollama en local (por ejemplo `nomic-embed-text` o `bge-m3`) como proveedor de embeddings. Así ningún texto sale del servidor para indexarse.

## Fase 9: contactos para campañas

Esta fase prepara los contactos para las campañas de WhatsApp de la fase 10. Todo está en el menú **Campañas**, que ven los roles con el permiso `campaigns:manage`.

### Importación de contactos desde CSV

- **Permiso:** `contacts:import`. El botón Importar está en la lista de contactos.
- **Columnas:** `first_name`, `last_name`, `email`, `phone`, `phone_country`, `country`, `tags`, `marketing_consent` y `attr.<clave>`. El orden no importa y las columnas que no se reconocen se ignoran. Hace falta al menos `email` o `phone`.
  - **Teléfono:** puede llevar `+`, `00`, espacios y guiones. Si no lleva prefijo de país, se usa `phone_country` de la fila o el país por defecto que se elige al importar. El número se guarda como identidad de WhatsApp (`34600112233`).
  - **País:** código ISO (`ES`, `MX`). Si falta, se usa el del teléfono, para que funcionen los segmentos por país.
  - **Etiquetas:** separadas por `;` o `|`. Las que no existen se crean.
  - **Consentimiento:** `yes`/`sí`/`si`/`true`/`1` o `no`/`false`/`0`. Vacío deja el que tenga el contacto.
  - **Atributos:** `attr.plan` escribe el atributo de contacto `plan`. Si alguna columna nombra un atributo que no existe, la importación se rechaza antes de empezar. Los atributos numéricos y de sí/no se convierten a su tipo, y una fila con un valor que no encaja da error; el resto se guarda como texto.
- **Contactos existentes:** se buscan por número de WhatsApp y después por email, y se actualizan. Un email solo se escribe si el contacto no tenía.
- **Seguimiento:** la importación corre en segundo plano, como la de agentes. El diálogo muestra filas correctas, filas con error y un registro con la línea y el motivo de cada error (hasta 200). Límite: 50.000 filas.

### Segmentos

- **Definición:** un segmento es un conjunto de reglas que se evalúan al usarlo, así que siempre está al día. Se combinan con "todas" o "alguna" (hasta 20 reglas):
  - etiqueta: la tiene o no;
  - canal: tiene identidad de WhatsApp, email, teléfono, Telegram, Messenger, Instagram, API o chat web;
  - consentimiento: aceptado, sin dar o dado de baja;
  - país;
  - atributo de contacto: igual, distinto, contiene, existe o no existe;
  - fecha de alta y de la última conversación: en los últimos N días o hace más de N días.
- **Vista previa:** el formulario muestra en directo cuántos contactos cumplen las reglas y la primera página.
- **Exportación:** CSV con nombre, email, teléfono, país, WhatsApp, etiquetas y consentimiento. Lleva BOM para que Excel lea bien los acentos, y escapa los valores que empiezan por `=`, `+`, `-` o `@`.
- **Seguridad:** las reglas se validan en el servidor y todos los valores van como parámetros SQL; una regla desconocida devuelve 400. Las consultas tienen un límite de 30 segundos.

### Consentimiento de marketing y bajas

- **Estado por contacto:** sin dar, aceptado o dado de baja. Se ve y se cambia en la ficha del contacto, en el bloque Marketing, junto con sus etiquetas.
- **Historial:** cada cambio guarda el origen (agente, importación, palabra clave o API), quién lo hizo y una nota.
- **Palabras clave:** si un contacto escribe solo una palabra de baja (por defecto `STOP`, `BAJA`, `UNSUBSCRIBE`, `CANCELAR`), queda dado de baja. Si escribe una de alta (`START`, `ALTA`, `SUBSCRIBE`), vuelve a aceptar.
  - No distingue mayúsculas, acentos ni signos: "¡Baja!" cuenta, pero "baja por favor no me escribáis más" no, para no dar de baja a quien solo menciona la palabra.
  - Funciona en todos los canales menos el email.
  - Deja una nota privada en la conversación y, si está configurada, envía una respuesta automática ("Te hemos dado de baja. Escribe ALTA para volver.").
  - Las palabras y las respuestas se configuran en Campañas → Palabras de baja.
- **Uso en la fase 10:** las campañas solo se enviarán a contactos que no estén dados de baja.

## Fase 10: campañas de WhatsApp

Campañas → Campañas de WhatsApp. Necesita el permiso `campaigns:manage`.

### Qué es una campaña

- **Contenido:** una plantilla de WhatsApp aprobada de un buzón, enviada a los contactos de un segmento (Fase 9).
- **Variables de la plantilla:** cada una se rellena con texto fijo, con datos del contacto o con ambos.
  - Datos disponibles: `{{first_name}}`, `{{last_name}}`, `{{full_name}}`, `{{email}}`, `{{phone}}`, `{{country}}` y `{{attr.<clave>}}` para los atributos de contacto.
  - **Valor de reserva:** `{{first_name|cliente}}` se usa con los contactos que no tienen el dato.
  - Un contacto que llegó sin nombre tiene su número como nombre; ese nombre se trata como vacío, así que el saludo usa el valor de reserva y no dice "Hola +34…".
  - Si una variable queda vacía para un contacto y no tiene valor de reserva, ese contacto se marca como fallido, porque Meta rechaza los parámetros vacíos.
  - Los saltos de línea y las series de espacios se limpian, porque Meta también los rechaza en los parámetros.
- **Quién la recibe:** "solo quien ha aceptado" (por defecto) o "todos menos los dados de baja". Los contactos dados de baja nunca la reciben.
- **Ritmo:** de 1 a 600 mensajes por minuto, 60 por defecto.
- **Formulario:**
  - muestra una vista previa del mensaje con un contacto de ejemplo;
  - muestra cuántos contactos del segmento tienen WhatsApp y cuántos la recibirán;
  - calcula cuánto tardará el envío.

### Envío

- **Estados:** borrador → programada → enviando → completada. Mientras se envía se puede pausar, reanudar o cancelar. Una campaña programada puede volver a borrador.
- **Audiencia:**
  - **Momento:** se toma cuando la campaña empieza, no cuando se guarda ni cuando se programa. Un contacto que entra en el segmento después no la recibe.
  - **Excluidos:** los contactos sin WhatsApp o sin consentimiento quedan como excluidos, con el motivo, para que el informe cuadre con el segmento.
  - **Comprobación antes de cada mensaje:** se vuelve a mirar el consentimiento, por si el contacto ha escrito BAJA durante el envío.
- **Dónde queda cada mensaje:**
  - si el contacto tiene una conversación abierta en el buzón, el mensaje se añade a ella;
  - si no, se crea una conversación ya resuelta, para no llenar la bandeja con miles de conversaciones abiertas.
- **Conversaciones resueltas que crea una campaña:**
  - No envían encuesta CSAT ni cuentan en los informes de resolución.
  - La respuesta del contacto la reabre aunque el buzón no reabra conversaciones resueltas: durante 7 días, la respuesta va a la conversación del mensaje de la campaña.
- **Pausa automática:** la campaña se pausa sola, con el motivo a la vista, si la plantilla deja de estar aprobada (Meta la pausa o la rechaza) o si el buzón se desactiva. Al reanudar se vuelve a comprobar la plantilla.
- **Varias instancias:** el envío corre en una sola instancia del clúster.
  - Los turnos de envío y los destinatarios se reservan en la base de datos, así que dos procesos tampoco enviarían el mismo mensaje.
  - Si una instancia se para con destinatarios a medio enviar, a los 10 minutos esos destinatarios se marcan como fallidos ("interrumpido"). No se reintentan, para no mandar un mensaje dos veces.
- **Fin de la campaña:**
  - "Completada" significa que todos los mensajes están en la cola de salida.
  - La entrega la confirma después WhatsApp. Por eso el detalle se sigue actualizando durante una hora.

### Informe

- **Embudo:** destinatarios, enviados, entregados, leídos, respondieron, fallidos y excluidos, con su porcentaje.
  - Los porcentajes de envío se calculan sobre los mensajes que salieron.
  - Leído y entregado se cuentan aunque los avisos de WhatsApp lleguen desordenados.
  - "Respondieron" es cualquier mensaje del contacto en la conversación después del envío.
- **Destinatarios:**
  - filtro por estado;
  - enlace a la conversación;
  - motivo de cada fallo: el error de Meta (por ejemplo `(#131026) Message undeliverable`) o el motivo de la exclusión.
- **CSV:** un destinatario por fila, con estado, motivo, fechas de envío, entrega y lectura, si respondió y la conversación.
- **Segmentos:** un segmento usado por una campaña no se puede borrar.

### Límites

- **Meta:** sigue aplicando sus propios límites, como los mensajes de marketing por usuario o los niveles de mensajes diarios del número. Lo que Meta rechaza aparece como fallido con su código.
  - Un ritmo bajo y enviar solo a quien ha aceptado protegen la calificación de calidad del número.
- **Contenido:** solo se envían plantillas de texto, como en las conversaciones. Las cabeceras con imagen, vídeo o documento no están soportadas todavía.

## Fase 11: mensajería

### Enviar más tarde

- **Dónde:** en la caja de respuesta, la flecha junto a "Enviar" → "Enviar más tarde".
  - Atajos: dentro de 1 hora, mañana a las 9:00 y el lunes a las 9:00, o cualquier fecha y hora.
  - Una vez elegida la hora, aparece sobre la caja ("Se envía el…") y el botón pasa a decir "Programar". La × la quita y la respuesta vuelve a salir en el momento.
- **Límites:**
  - Entre 30 segundos y 30 días por delante.
  - Solo respuestas al contacto, no notas privadas.
  - En WhatsApp, una respuesta libre necesita que la ventana de 24 horas siga abierta a la hora elegida. Si no lo estará, se rechaza al programar, no al enviar. Una plantilla se puede programar sin ventana.
- **En la conversación:**
  - La respuesta aparece en el momento en que saldrá, con "Programado para…" y los botones "Enviar ya" y "Cancelar". Puede cancelarla quien la escribió o un administrador.
  - No cambia la vista previa de la conversación en la lista hasta que sale.
  - Al salir cuenta como cualquier respuesta: tiempos de primera respuesta, SLA y automatizaciones se calculan entonces, no al programarla.
- **Cola de salida:**
  - Una respuesta programada no retiene a las demás: lo que se envía después sale en su orden.
  - "Enviar ya" la adelanta a ese momento. Cancelar la borra, siempre que no haya llegado su hora; si ya salió, el aviso lo dice.
  - Usa los mismos reintentos que el resto de mensajes.

### Botones y listas (WhatsApp)

- **Dónde:** botón "Añadir botones o lista" de la caja de respuesta, solo en conversaciones de WhatsApp.
- **Tipos:**
  - **Botones de respuesta:** de 1 a 3, de hasta 20 caracteres y con títulos distintos.
  - **Lista:** un texto de botón de hasta 20 caracteres y de 1 a 10 opciones, con título de hasta 24 caracteres y descripción opcional de hasta 72.
  - En los dos se puede añadir un pie de hasta 60 caracteres.
- **Contenido:** el texto de la respuesta es el cuerpo del mensaje, de hasta 1024 caracteres. No admite adjuntos.
- **Ventana:** como cualquier mensaje libre, solo dentro de la ventana de 24 horas.
- **Respuesta del contacto:** el botón o la opción que pulsa llega como un mensaje de texto con su título.
- **En la conversación:** el mensaje muestra las opciones que se ofrecieron.
- **API:** `whatsapp_interactive` en el envío de mensajes, con `type` (`button` o `list`), `buttons` o `list_button` y `rows`, y `footer`.

### Reacciones

- **Del contacto:** las reacciones que pone en WhatsApp aparecen bajo el mensaje y se actualizan en directo, también cuando la cambia o la quita.
  - Una reacción no es un mensaje: no crea filas en la conversación, no la reabre y no alarga la ventana de 24 horas.
- **Del agente:** al pasar el ratón por un mensaje de WhatsApp, el icono de la cara abre seis reacciones rápidas.
  - Se envían a WhatsApp en el momento y se pueden quitar.
  - WhatsApp guarda una reacción por mensaje para la empresa, así que la de un agente sustituye a la de otro.
  - Solo en mensajes que pasaron por WhatsApp y con la ventana de 24 horas abierta.
- **API:** `PUT /api/v1/conversations/{uuid}/messages/{uuid}/reaction` con `{"emoji": "👍"}`, o con `""` para quitarla. Las reacciones van en el campo `reactions` de cada mensaje.

### Indicador de "escribiendo" (WhatsApp)

- Mientras un agente escribe una respuesta, el contacto ve "escribiendo…" en WhatsApp. Con las notas privadas no.
- **Ritmo:** se envía como mucho una vez cada 20 segundos por conversación, porque Meta lo muestra hasta 25 segundos o hasta que llega la respuesta.
- **Efecto secundario:** Meta marca a la vez como leído el último mensaje del contacto. LibreDesk ya lo marca como leído cuando un agente abre la conversación.
- Funciona también con las respuestas del asistente de IA.

### Ubicación

- Las ubicaciones que envía el contacto ya llegaban como texto con el nombre del sitio y un enlace a Google Maps. Enviar ubicaciones desde LibreDesk no está incluido en esta fase.

### Base de datos

- Migración `v2.10.0-rc.3.10`:
  - añade `scheduled_at` a `conversation_messages`, con un índice parcial para las respuestas pendientes;
  - crea la tabla `message_reactions`: una reacción por persona y mensaje.

## Fase 12: integraciones

La guía para integradores, con ejemplos de llamadas y de configuración de asistentes, está en [INTEGRACIONES.md](INTEGRACIONES.md).

### Envío directo de WhatsApp por API

- **Endpoint:** `POST /api/v1/whatsapp/messages`, con clave de API (`Authorization: token clave:secreto`) o con sesión. Necesita el permiso `messages:write`, y `contacts:write` si el destinatario se da por teléfono.
- **Destinatario:** un `contact_id` o un `phone_number` con su país (`phone_number_country_code`). Un número nuevo crea el contacto.
- **Contenido:** texto libre (`message`), una plantilla aprobada (`whatsapp_template_id` y `whatsapp_template_params`), adjuntos ya subidos, botones o lista (`whatsapp_interactive`) y `scheduled_at` para enviarlo más tarde.
- **Conversación:**
  - Usa la conversación abierta del contacto en esa bandeja, o crea una.
  - Si el envío falla, una conversación recién creada se borra.
  - La respuesta indica `conversation_uuid`, `conversation_created`, `contact_id` y el mensaje.
- **Mismas reglas que un agente:**
  - Ventana de 24 horas para el texto libre y validación de plantillas.
  - Contactos bloqueados rechazados.
  - Si la conversación abierta es de un equipo al que el dueño de la clave no tiene acceso, se rechaza.

### Idempotencia

- **Cabecera:** `Idempotency-Key`, de hasta 255 caracteres. Vale en el envío directo, en `POST /api/v1/conversations` y en `POST /api/v1/conversations/{uuid}/messages`.
- **Reintento con la misma clave y la misma petición:** devuelve la primera respuesta, con la cabecera `Idempotent-Replayed: true`, y no envía nada.
- **Misma clave con otra petición:** 422.
- **Mientras la primera sigue en curso:** 409.
- **Errores:** un 5xx o un 429 libera la clave para que el reintento se ejecute. Cualquier otra respuesta, también un 4xx, queda guardada.
- **Ámbito y retención:**
  - Las claves son por usuario y se guardan 24 horas.
  - Una petición que muere a medias deja de bloquear su clave a los 5 minutos.
  - Un trabajo horario borra las caducadas.

### Enlace y código QR para chatear

- **Dónde:** al editar una bandeja de WhatsApp, la tarjeta "Enlace y código QR para chatear".
- **Número:** se pide a Meta (el número visible y el nombre verificado) y se guarda una hora en memoria. Si cambia la configuración de la bandeja, se vuelve a pedir.
- **Mensaje inicial:** opcional. Va en el enlace `wa.me` como `?text=`.
- **Acciones:** copiar el enlace, abrirlo y descargar el QR en PNG de 512 px, listo para imprimir.
- **API:** `GET /api/v1/inboxes/{id}/whatsapp/chat-link` (permiso `inboxes:manage`).

### Informe de costes de Meta

- **Origen de los datos:**
  - Los avisos de estado de Meta (enviado, entregado) traen el bloque `pricing`: categoría, si se factura, modelo y tipo de precio.
  - Se guarda uno por mensaje saliente en `whatsapp_message_pricing`, con la fecha del primer aviso.
  - Un aviso posterior actualiza la categoría, y un mensaje facturable no deja de serlo.
  - No guardar un precio nunca hace que Meta reenvíe el aviso.
- **Página:** Informes → "Costes de WhatsApp".
  - Por bandeja o todas, y por hoy, 7, 30 o 90 días.
  - Totales de mensajes, facturables y coste estimado.
  - Desglose por categoría, por día y por bandeja.
  - Exportación CSV.
- **Tarifas:**
  - El botón "Tarifas" fija la moneda y el precio por mensaje facturable de marketing, utilidad, autenticación y servicio, con valores de 0 a 100.
  - Las variantes (`marketing_lite`, `authentication_international`) usan la tarifa de su categoría base. Las categorías desconocidas cuentan como gratuitas.
  - Se guardan en el ajuste `whatsapp.rates`.
- **Límite:** es una estimación con una tarifa por categoría. Meta cobra según el país del destinatario, y la cifra definitiva es la de su factura.
- **API:**
  - `GET /api/v1/reports/whatsapp-costs?days=30&inbox_id=0&format=csv`
  - `GET` y `PUT /api/v1/reports/whatsapp-costs/rates`
  - Permiso `reports:manage`.

### Servidor MCP

- **Qué es:** un endpoint del Model Context Protocol para que asistentes de IA (Claude, ChatGPT, Cursor…) lean y respondan conversaciones.
- **Activación:** está desactivado salvo con `[mcp] enabled = true` en `config.toml`. Queda en `POST /api/v1/mcp`.
- **Transporte:** HTTP "streamable". Cada petición JSON-RPC recibe una respuesta JSON; no hay flujo SSE ni sesiones.
  - Versiones de protocolo: 2025-06-18, 2025-03-26 y 2024-11-05.
  - Sin lotes.
  - Las notificaciones reciben 202.
- **Seguridad:**
  - Solo acepta claves de API. Con cookies de sesión responde 401.
  - Rechaza cualquier cabecera `Origin` que no sea la de la propia instalación, como protección contra DNS rebinding.
  - Aplica el límite por clave de `[rate_limit.api]`.
- **Herramientas:**
  - `list_inboxes`
  - `search_conversations`: por número de referencia o email del contacto.
  - `search_messages`: por texto.
  - `get_conversation`: estado, contacto y los últimos mensajes en orden.
  - `send_reply`
  - `add_private_note`
  - `send_whatsapp_message`: el mismo envío directo.
- **Permisos:**
  - Cada herramienta exige el permiso del agente que corresponde, y `tools/list` solo muestra las que el dueño de la clave puede usar.
  - El acceso a cada conversación se comprueba igual que en la interfaz.
- **Errores:**
  - Un error de una herramienta vuelve como resultado con `isError`, con el mensaje que vería un agente, para que el asistente pueda corregirse.
  - Los argumentos desconocidos se rechazan nombrando el campo.
- **Probado** con el cliente oficial del SDK de MCP para Python (versión 2.3).

### Base de datos

- Migración `v2.10.0-rc.3.11`:
  - crea `api_idempotency_keys` (clave única por usuario, con índice por fecha) y `whatsapp_message_pricing`;
  - añade el ajuste `whatsapp.rates`.

## Fase 13: marca centralizada

La guía completa está en [brand/README.md](brand/README.md). Todo se cambia en el código, al compilar; no hay pantalla de administración nueva.

### Un solo archivo: `brand/brand.json`

- **Color:** `color.primary` en hex, `hsl()` o triplete.
  - El resto sale de él si no se da: el primario del modo oscuro, los anillos de foco, el texto sobre el primario y los grises tintados del modo oscuro.
  - `dark_neutrals: "neutral"` deja esos grises sin tinte.
- **Fuente:** `font.family` y sus archivos en `static/public/static/fonts/`. Sin archivos, usa una fuente del sistema como `system-ui`.
- **Valores por defecto:** reproducen exactamente el verde y la fuente Geist de antes.

### Cómo llega a cada sitio

- **Colores de la app y del widget:**
  - `frontend/brand-theme.cjs` calcula las variables.
  - `tailwind.config.cjs` las expone como `theme('brand.light.…')` y `theme('brand.dark.…')`, y `main.scss` las lee en el mismo sitio y orden que antes.
  - Así no cambia la precedencia entre `:root` y `.dark`.
- **Fuente de la app:** `fontFamily.sans` de Tailwind.
- **Barra del navegador y PWA:** un plugin de Vite rellena el `theme-color` y la precarga de la fuente en `index.html`, y el `theme_color` del manifest, en desarrollo y al compilar.
- **Fuente en el servidor:**
  - El paquete Go `brand` incrusta `brand.json` y sirve `/static/public/static/fonts.css` generado: la variable `--font-brand` y los `@font-face`.
  - Las plantillas web precargan el archivo con `BrandFontPreload`.
  - Los correos usan `BrandFont`.
  - Las hojas del centro de ayuda y de las páginas públicas usan `var(--font-brand, system-ui)`.
- **Iconos:** `make brand-icons` genera el favicon (16, 32 y 48 px), los iconos PWA de 192 y 512 px y el logo de los correos desde `brand/icon.png` y `brand/logo.png`. Rechaza iconos que no sean cuadrados o tengan menos de 512 px.

### Validación

- **Contraste:** el build avisa si el texto sobre el primario no llega a 4,5:1.
- **Nombres y archivos:** el nombre de la fuente, los archivos, los pesos y los estilos se validan en JS y en Go. Un `brand.json` roto para el build o el arranque con el campo culpable.
- **Nombre sin comillas:** se escribe así en todo el CSS. Entre comillas, `system-ui` sería una familia llamada así y no la fuente del sistema.

### Verificación

- **Tests:**
  - La marca por defecto da las 33 variables, el `theme-color`, la precarga y el manifest de antes.
  - Los archivos de fuente existen.
  - Las plantillas web y de correo usan la fuente de la marca.
- **Capturas de antes y después con la marca por defecto:** la app (acceso, bandeja, conversación, informes, administración) y el centro de ayuda, en claro y oscuro.
  - Variables, fuente, `theme-color` y manifest idénticos.
  - Los píxeles solo cambian en las horas relativas.
- **Marca alternativa:** azul, fuente del sistema y grises neutros.
  - Todo lo que era de marca pasa a azul y a la fuente del sistema.
  - Solo siguen verdes los estados de éxito (entregado, "En vivo"), que no son de marca.

## Versión

- **Número actual:** `v2.10.0-rc.3.13`.
  - La base es la versión del proyecto original de la que parte este código (`v2.10.0-rc.3`).
  - El último número es la fase, igual que las migraciones propias (`v2.10.0-rc.3.1` a `v2.10.0-rc.3.11`).
  - Queda por debajo de `v2.10.0-rc.4` y de `v2.10.0`, así que la app sigue avisando cuando el proyecto original publica una versión nueva.
- **Dónde está:** `DEFAULT_VERSION` en el `Makefile`, que `make build` usa cuando no hay etiqueta de git (antes daba `v0.0.0`). `Dockerfile.build` y `TELEGRAM.md` repiten el número.
- **Etiquetas de git:** crear una `v*` lanza el flujo de publicación, que sube imágenes a Docker Hub y a ghcr.io; no se crea ninguna sin decidirlo.

## Revisión en móvil de las pantallas nuevas

Revisadas a 390×844, táctil, con capturas y con una comprobación automática de elementos que se salen de la pantalla. También se comprobó que el escritorio sigue igual.

- **Botones-enlace invisibles (también en escritorio):** con `as-child`, `Button` envolvía el contenido en un `<span>` que se quedaba los estilos, y el enlace salía en blanco sin fondo. Afectaba a "Nueva campaña", "Nuevo segmento", los "Cancelar" de los formularios de campaña y segmento, y el buscador de la barra lateral. Ahora el hijo recibe los estilos; lo cubre un test.
- **Costes de WhatsApp:** las tarjetas por categoría y por día se salían por la derecha. Ahora la tabla se desplaza dentro de su tarjeta, y el selector de bandeja ocupa todo el ancho.
- **Contactos:** la búsqueda se quedaba en dos letras al lado de "Importar". En móvil ocupa su propia fila.
- **Diálogo de importar:** el ejemplo CSV ensanchaba el diálogo más allá de la pantalla. Ahora se desplaza dentro de su caja.
- **Mapa de calor:** las horas se pisaban. Con columnas estrechas se muestra una de cada dos.
- **Listas de campañas y segmentos:** en móvil se ocultan las columnas secundarias (segmento, plantilla, fecha, descripción). La lista de campañas muestra nombre, estado y progreso.
- **Entregas de webhooks:** en móvil el evento va bajo la fecha y se ocultan los intentos, así el estado se ve sin desplazar.
- **Condiciones de segmento:** en móvil cada condición es una caja con campos a todo el ancho.
- **Detalles menores:**
  - Selector de consentimiento a todo el ancho.
  - Botones de la verificación en dos pasos que ya no se salen de la tarjeta.
  - Separadores sueltos ocultos en informes.

Las demás tablas anchas se desplazan en horizontal, como las del resto de la aplicación.

## Correos en el idioma de la aplicación

Los correos llegaban en inglés aunque la aplicación estuviera en español ("A new conversation has been assigned to you:"). Ahora sus textos salen de los archivos de idioma (`i18n/*.json`, claves `email.*`) y siguen el idioma configurado en Ajustes.

- **Plantillas de notificación** (asignación, respuestas, reapertura, SLA, menciones, encuesta CSAT): el cuerpo y el asunto usan `{{ L.T "clave" }}` y `{{ L.Ts "clave" "nombre" valor }}` en lugar de texto fijo. La firma usa el nombre del sitio y, si está vacío, "Libredesk".
- **Instalaciones existentes:** la migración `v2.10.0-rc.3.12` sustituye solo las plantillas que siguen como venían. Las compara, sin espacios, con todas las versiones en inglés que ha traído Libredesk. Un cuerpo o un asunto cambiado por un administrador se queda como está; el botón de restaurar el contenido por defecto lleva a la versión traducida.
- **Correos de bienvenida y de restablecer contraseña:** textos, asunto, el pie "Powered by" y el atributo `lang` del correo.
- **SLA:** el nombre de la métrica ("Primera respuesta") y el plazo ("2 horas 5 minutos") se traducen. Estos dos usan el idioma con el que arrancó la aplicación: tras cambiarlo en Ajustes, hace falta reiniciar, igual que con los avisos dentro de la aplicación.
- **Plantilla de correo saliente de ejemplo** (Administración → Plantillas): el saludo y la despedida también usan las claves de idioma.
- En español, la valoración más baja de la encuesta pasa de "Pobre" a "Malo".

### Verificación

- En inglés, cada plantilla traducida produce el mismo correo que la original (test).
- En español no queda texto en inglés en ninguna plantilla (tests en Go y en el frontend).
- La migración traduce las plantillas sin tocar, respeta las cambiadas y se puede repetir (test con base de datos).
- Prueba real con la aplicación en español y un servidor SMTP de pruebas: bienvenida ("Te damos la bienvenida…"), asignación ("Hola, Ana: Se te ha asignado una conversación nueva") y restablecer contraseña llegan en español.

## SLA incumplido: avisos que siempre llegan y escalado con automatizaciones

Antes, al incumplirse un SLA, la conversación se marcaba en rojo y se avisaba a los destinatarios configurados, pero nada más. Además, si el destinatario era "usuario asignado" y la conversación no tenía agente, el aviso se descartaba sin que nadie se enterara.

- **Avisos al equipo:** si la conversación no tiene agente, el aviso para el "usuario asignado" va a los miembros del equipo asignado. Hay un destinatario nuevo, "Equipo asignado", para avisar siempre a todo el equipo. Cada agente recibe un solo aviso aunque varias entradas lo incluyan. Si no hay agente ni equipo, queda un aviso en el registro.
- **Validación:** los destinatarios solo pueden ser "usuario asignado", "equipo asignado" o el ID de un agente.
- **Eventos de automatización:** "SLA incumplido: primera respuesta", "SLA incumplido: siguiente respuesta" y "SLA incumplido: resolución", en las reglas de tipo "Actualización de conversación". Con ellas se puede escalar: subir la prioridad, asignar a un responsable o a otro equipo, añadir etiquetas, dejar una nota privada o llamar a un webhook. El evento se dispara una vez por incumplimiento y solo si la conversación sigue esperando: una respuesta tardía cuenta como incumplimiento en los informes, pero no dispara el escalado.
- **Una sola vez:** marcar un incumplimiento solo surte efecto si aún no estaba marcado. Así, una evaluación repetida (o dos instancias a la vez) no programa avisos dobles ni dispara la regla dos veces.
- Al cambiar una conversación de política de SLA, el incumplimiento que se registra como historial de la política anterior no dispara el evento.

### Verificación

- Tests: destinatarios (agente asignado, equipo cuando no hay agente, nadie, equipo asignado, sin duplicados), validación, evento una sola vez para primera respuesta, resolución y siguiente respuesta, y nada ante una respuesta tardía.
- Prueba real: política de SLA con aviso de incumplimiento al "usuario asignado", equipo con dos agentes y una regla sobre "SLA incumplido: primera respuesta". En una conversación sin agente con el plazo vencido, los dos miembros del equipo reciben el aviso en la aplicación y por correo (en español). La regla sube la prioridad a Alta y deja la nota privada.

## Notificaciones: conversaciones sin asignar, respuestas en el navegador y prueba de envío

Un mensaje en una conversación sin agente no avisaba a nadie, y el primer mensaje de una conversación nueva tampoco llegaba a los avisos de respuesta. Además, "Nueva respuesta" estaba desactivada en todos los canales por defecto, y no había forma de saber por qué un navegador no recibía notificaciones.

- **Nuevo tipo "Nuevo mensaje en una conversación sin asignar":** cuando un contacto escribe en una conversación que nadie ha tomado, se avisa a los miembros de su equipo o, si no tiene equipo, a todos los agentes que pueden verla. Se excluyen los agentes desactivados, los asistentes de IA y quien ya participa en la conversación, que recibe su propio aviso. Por defecto está activado en la aplicación y en el navegador, y desactivado por correo (hay plantilla traducida, "New message on unassigned conversation", por si se activa).
  - Para una conversación nueva, el aviso espera 3 segundos y vuelve a leer la conversación, para que las reglas de conversación nueva puedan asignarla antes. Como las demás respuestas, el aviso push espera 5 segundos y se descarta si la conversación ya tiene agente o el agente ya la ha visto.
  - Al pulsar el aviso se abre la conversación en "No asignado".
  - La migración `v2.10.0-rc.3.13` añade el tipo y la plantilla.
- **"Nueva respuesta" en el navegador por defecto:** las respuestas en conversaciones asignadas a mí, o en las que participo, están activadas por defecto en la columna Navegador. Siguen desactivadas en la aplicación y por correo. Las preferencias guardadas por cada agente no cambian.
- **Botón "Enviar notificación de prueba"** (Cuenta → Notificaciones):
  - Primero comprueba el navegador: conexión https, soporte de push (en iPhone/iPad explica que hay que instalar la app en la pantalla de inicio), permiso y suscripción de este dispositivo.
  - Después el servidor envía la prueba al momento a todos los dispositivos del agente, sin preferencias ni esperas. Devuelve lo que respondió cada servicio push: aceptada, suscripción caducada (se borra), claves rechazadas (HTTP 401/403, típico tras cambiar las claves VAPID), otro rechazo con su código HTTP, o que el servidor no pudo conectar, con el error.
  - Si el servicio push acepta la notificación pero no se ve, el mensaje lleva a los ajustes de notificaciones del sistema y a los modos de concentración.
- **Claves VAPID cambiadas:** si el navegador tiene una suscripción hecha con otras claves, al abrir la aplicación se vuelve a suscribir con las actuales y se borra la antigua del servidor.
- Los títulos de los avisos de SLA salen traducidos ("Aviso de SLA: …" / "SLA incumplido: …"); antes quedaba "breach" o "warning" en inglés.

### Verificación

- Tests:
  - valores por defecto por canal;
  - destinatarios sin asignar: sin equipo, con equipo, sin el remitente ni los participantes, nada si ya hay agente;
  - comprobación al entregar: asignada, equipo, participante, ya vista;
  - envío de prueba: aceptada, caducada, claves rechazadas, sin conexión y saturado;
  - migración repetible;
  - plantilla en español;
  - ruta del aviso;
  - resuscripción con claves nuevas;
  - mensajes del botón.
- Prueba real, con la aplicación en español y la base E2E:
  - Un cliente escribe por el canal API: 6 agentes reciben "Nuevo mensaje sin asignar en #373". No lo reciben System ni el agente con un rol sin permiso de lectura.
  - Tras asignarla a Ana, el siguiente mensaje no genera más avisos de "sin asignar".
  - La matriz de Ana muestra los nuevos valores por defecto.
  - El botón de prueba avisa primero de que el dispositivo no está suscrito. Tras activarlo, muestra el error real de cada dispositivo.
- Hallazgo de la prueba: si el servidor sale a internet por un proxy (`HTTPS_PROXY`) con una IP privada, la protección SSRF bloquea la conexión al proxy y ningún push sale. El botón lo muestra ("ssrf: connection to reserved address … is blocked").
