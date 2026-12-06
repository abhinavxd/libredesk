# Marca

Esta carpeta decide el color, la fuente y los iconos de LibreDesk. Para cambiar la marca no hace falta tocar nada fuera de ella, salvo añadir los archivos de una fuente nueva.

| Archivo | Qué controla |
| --- | --- |
| `brand.json` | Color principal y fuente |
| `icon.png` | Favicon e iconos de la app instalable (PWA) |
| `logo.png` | Logo de la cabecera de los correos |

Los cambios se aplican al compilar (`make build`). En desarrollo, reinicia `make run-frontend` tras editar `brand.json`.

## Color

```json
"color": {
  "primary": "hsl(152 39% 30%)",
  "primary_dark": "hsl(152 58% 54%)",
  "ring": "hsl(151 41% 45%)",
  "ring_dark": "hsl(152 45% 33%)",
  "dark_neutrals": "tinted"
}
```

Basta con `primary`. Los colores se escriben como `#2563eb`, `hsl(221 83% 53%)` o `221 83% 53%`.

| Campo | Uso | Si falta |
| --- | --- | --- |
| `primary` | Botones, enlaces activos, selección, gráficos, barra del navegador y manifest | Obligatorio |
| `primary_dark` | El mismo papel en modo oscuro | Mismo tono, más saturado y claro, hasta que se lea bien sobre el fondo oscuro |
| `ring` | Anillo de foco en modo claro | `primary` 15 puntos más claro |
| `ring_dark` | Anillo de foco en modo oscuro | `primary_dark` más oscuro y apagado |
| `dark_neutrals` | Grises del modo oscuro | `"tinted"` |

Detalles:

- **Texto sobre el color principal:** se elige solo. En modo claro es blanco o casi negro; en modo oscuro, el fondo oscuro o el texto claro. Gana el que tenga más contraste.
- **Aviso de contraste:** si ninguno llega a 4,5:1, el build muestra un aviso. Cambia el tono o la luminosidad.
- **Grises del modo oscuro:**
  - Con `"tinted"` llevan un matiz muy leve del tono principal, como el verde actual.
  - Con `"neutral"` son grises puros, la opción más segura para colores que no combinan con grises tintados.
- **Lo que no cambia:** los colores con significado propio (éxito, aviso, error, enlaces, notas privadas) no dependen de la marca y se quedan como están.

## Fuente

```json
"font": {
  "family": "Geist",
  "files": [
    { "file": "Geist-Variable.woff2", "weight": "100 900", "style": "normal" },
    { "file": "Geist-Italic-Variable.woff2", "weight": "100 900", "style": "italic" }
  ]
}
```

Para usar otra fuente:

1. Copia sus archivos (`.woff2` mejor; también `.woff`, `.ttf`, `.otf`) en `static/public/static/fonts/`, junto con su licencia.
2. Pon el nombre en `family` y un elemento en `files` por archivo:
   - `weight`: un peso (`"400"`) o un rango para fuentes variables (`"100 900"`).
   - `style`: `"normal"` o `"italic"`.

Con eso cambian la app, el widget, el centro de ayuda, las páginas públicas y los correos.

Detalles:

- **Fuente del sistema:** con `"family": "system-ui"` y `"files": []` se usa la del sistema, sin descargar nada.
- **Nombre:** palabras que empiecen por letra. Con archivos propios es solo una etiqueta, así que "Source Sans 3" puede llamarse "Source Sans".
- **Correos:** casi ningún cliente de correo descarga fuentes. Si el destinatario no tiene la fuente instalada, ve la siguiente de la lista (la del sistema).

## Iconos y logo

1. Sustituye `brand/icon.png` (cuadrado, de 512 px o más) y `brand/logo.png` (horizontal; en los correos se muestra a 24 px de alto).
2. Ejecuta `make brand-icons`. Genera:
   - `frontend/public/favicon.ico` (16, 32 y 48 px)
   - `frontend/public/images/pwa-icon-192.png` y `pwa-icon-512.png`
   - `frontend/public/images/logo.png`
3. Compila y sube los archivos generados junto con los de `brand/`.

Lo que se configura desde Administración → General (logo, favicon y nombre del sitio) tiene prioridad en esas pantallas. El logo y los colores del widget y del centro de ayuda se configuran en cada bandeja y en cada centro de ayuda.

## Dónde se usa

- `frontend/brand-theme.cjs` lee `brand.json`, calcula los colores y comprueba el contraste. Lo usan:
  - `tailwind.config.cjs`, para la fuente y los colores que `main.scss` lee con `theme('brand.…')`.
  - `vite.config.js`, para el `theme-color`, la precarga de la fuente y el manifest.
- `brand/brand.go` lee la fuente para el servidor. Genera `/static/public/static/fonts.css` y la precarga de las plantillas web, y pone la fuente en los correos.
- Los tests comprueban que la marca por defecto da exactamente los colores y la fuente de antes, y que los archivos de fuente existen.
