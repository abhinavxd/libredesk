# Integraciones

Esta guía explica cómo conectar otros sistemas a LibreDesk: el envío de WhatsApp desde una aplicación, los reintentos seguros, el enlace para chatear, el informe de costes y los asistentes de IA por MCP.

## Claves de API

Las integraciones se autentican con la clave de un agente.

1. En Administración → Agentes, abre el agente y genera una clave de API. Conviene un agente dedicado a la integración.
2. Copia la clave y el secreto, que solo se muestran una vez.
3. Envía la cabecera `Authorization: token CLAVE:SECRETO` en cada petición.

La integración puede hacer lo mismo que ese agente: sus roles y sus equipos deciden qué ve y qué puede enviar. Cada clave tiene su propio límite de peticiones por minuto (`[rate_limit.api]` en `config.toml`).

## Enviar un WhatsApp

`POST /api/v1/whatsapp/messages` envía un mensaje desde una bandeja de WhatsApp a un número o a un contacto.

- **Conversación:** si el contacto tiene una abierta en esa bandeja, el mensaje va ahí; si no, se crea una.
- **Permisos:** `messages:write`, y además `contacts:write` para enviar a un número que aún no es contacto.

Plantilla aprobada a un número nuevo:

```sh
curl -X POST https://soporte.example.com/api/v1/whatsapp/messages \
  -H "Authorization: token CLAVE:SECRETO" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: pedido-48213-confirmacion" \
  -d '{
    "inbox_id": 3,
    "phone_number": "600111222",
    "phone_number_country_code": "ES",
    "first_name": "Lucía",
    "whatsapp_template_id": 12,
    "whatsapp_template_params": {"body:1": "Lucía", "body:2": "48213"}
  }'
```

Respuesta:

```json
{
  "status": "success",
  "data": {
    "conversation_uuid": "0b0efb74-9c54-42d9-ad6a-8d7d024059df",
    "conversation_created": true,
    "contact_id": 131,
    "message": { "uuid": "…", "status": "pending" }
  }
}
```

Campos:

| Campo | Uso |
| --- | --- |
| `inbox_id` | Bandeja de WhatsApp desde la que se envía. Obligatorio. |
| `contact_id` | Contacto existente. En su lugar se puede dar el teléfono. |
| `phone_number`, `phone_number_country_code` | Número, con o sin prefijo, y país en dos letras (`ES`, `MX`…). |
| `first_name`, `last_name` | Nombre para un contacto nuevo. Si falta, se usa el número. |
| `message` | Texto libre. |
| `whatsapp_template_id`, `whatsapp_template_params` | Plantilla aprobada y sus valores. |
| `attachments` | IDs de archivos subidos antes con `POST /api/v1/media`. |
| `whatsapp_interactive` | Botones o lista, con el texto de `message`. |
| `scheduled_at` | Fecha ISO 8601 para enviarlo más tarde, entre 30 segundos y 30 días. |

Reglas:

- **Ventana de 24 horas:** el texto libre solo llega si el contacto escribió en las últimas 24 horas. Fuera de esa ventana hay que usar una plantilla. Si se rechaza, la respuesta lo dice y no queda ninguna conversación creada.
- **Estado del mensaje:** el mensaje sale por la cola de envío. Su estado posterior (enviado, entregado, leído, fallido) llega con los webhooks de LibreDesk (`message.updated`) o consultando la conversación.

## Reintentos seguros: Idempotency-Key

Si una petición se corta, no sabes si el mensaje salió. Con la cabecera `Idempotency-Key` puedes repetirla sin riesgo de enviarlo dos veces.

- Usa un valor único por operación, por ejemplo el ID del pedido más el tipo de aviso. Admite hasta 255 caracteres.
- **Misma clave y misma petición:** LibreDesk devuelve la respuesta de la primera vez, con la cabecera `Idempotent-Replayed: true`, y no envía nada.
- **Misma clave con otros datos:** responde 422. Es una clave reutilizada por error.
- **Mientras la primera petición sigue en curso:** responde 409. Reintenta al cabo de un momento.
- **Errores 5xx y 429:** liberan la clave, así que el reintento se ejecuta de nuevo. Cualquier otra respuesta queda guardada, también un 4xx.
- **Ámbito y retención:** las claves son de cada usuario y se guardan 24 horas.

También funciona en `POST /api/v1/conversations` y en `POST /api/v1/conversations/{uuid}/messages`.

## Enlace y código QR para chatear

Al editar una bandeja de WhatsApp, la tarjeta "Enlace y código QR para chatear" muestra el enlace `wa.me` del número de la bandeja.

- **Mensaje inicial:** opcional. Es el texto con el que se abre el chat, por ejemplo "Hola, quiero información del plan Pro". Sirve para saber de qué anuncio o cartel viene el cliente.
- **Acciones:** copiar el enlace, abrirlo y descargar el QR en PNG para imprimirlo.

Los mensajes que llegan por el enlace entran en esa bandeja como cualquier otro.

## Informe de costes de WhatsApp

En Informes → "Costes de WhatsApp" se ve lo que Meta cobra por los mensajes enviados.

- **Datos:** Meta indica en cada aviso de entrega la categoría del mensaje (marketing, utilidad, autenticación, servicio) y si se factura.
- **Tarifas:** con el botón "Tarifas" se introduce el precio por mensaje facturable de cada categoría, tomado de la lista de precios de Meta para el país al que más envías.
- **Contenido:** totales, desglose por categoría, por día y por bandeja, y exportación CSV.

Es una estimación: Meta cobra según el país de cada destinatario, y la cifra definitiva está en su factura.

## Asistentes de IA (MCP)

LibreDesk incluye un servidor del Model Context Protocol para que asistentes como Claude, ChatGPT o Cursor lean conversaciones y respondan con tus permisos.

### Activarlo

Está desactivado por defecto. En `config.toml`:

```toml
[mcp]
enabled = true
```

Reinicia LibreDesk. El endpoint es `https://soporte.example.com/api/v1/mcp` y solo acepta claves de API.

### Conectar un asistente

Claude Code:

```sh
claude mcp add --transport http libredesk https://soporte.example.com/api/v1/mcp \
  --header "Authorization: token CLAVE:SECRETO"
```

Clientes que se configuran con JSON, como Cursor:

```json
{
  "mcpServers": {
    "libredesk": {
      "url": "https://soporte.example.com/api/v1/mcp",
      "headers": { "Authorization": "token CLAVE:SECRETO" }
    }
  }
}
```

### Herramientas

| Herramienta | Qué hace | Permiso |
| --- | --- | --- |
| `list_inboxes` | Lista las bandejas | ninguno |
| `search_conversations` | Busca por número de referencia o email del contacto | `conversations:read` |
| `search_messages` | Busca mensajes por texto | `messages:read` |
| `get_conversation` | Estado, contacto y últimos mensajes de una conversación | `messages:read` |
| `send_reply` | Responde al contacto | `messages:write` |
| `add_private_note` | Añade una nota privada | `messages:write_private` |
| `send_whatsapp_message` | Envía un WhatsApp a un número o contacto | `messages:write` |

El asistente solo ve las herramientas que el agente de la clave puede usar, y solo las conversaciones a las que ese agente tiene acceso.

- **Solo lectura:** da a la clave un rol con permisos de lectura, y no verá las herramientas que envían.
- **Confirmación:** las respuestas y los WhatsApp llegan a clientes reales. La mayoría de asistentes piden confirmación antes de usar una herramienta que no es de solo lectura; conviene dejarlo así.
