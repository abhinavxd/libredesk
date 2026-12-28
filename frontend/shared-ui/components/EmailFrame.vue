<template>
  <div ref="box" class="min-w-full max-w-full overflow-hidden [contain:strict]">
    <iframe
      v-if="built"
      ref="frame"
      sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"
      class="block border-0"
      :title="$t('globals.terms.message')"
      @load="refill"
    />
  </div>
</template>

<script setup>
import { inject, nextTick, onActivated, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { allowedCssProperties, sanitize } from 'lettersanitizer'
import frameCss from '@shared-ui/assets/styles/email-frame.css?inline'

// Shows one incoming email in a frame that cannot run scripts or reach the page around it.
// The sandbox enforces that in the browser. The sanitizer only cleans the HTML.
const props = defineProps({
  html: { type: String, default: '' },
  // Replaces the sanitizer's own check of link schemes.
  rewriteLink: { type: Function, default: undefined },
  hideQuotes: Boolean,
  zoomableImages: Boolean,
  dark: Boolean
})
// ready fires after the email or its colors change. canClick is false in Safari, which drops events from such a frame.
const emit = defineEmits(['ready', 'resize', 'click'])

const SANITIZER_OPTIONS = {
  noWrapper: true,
  allowedSchemas: ['cid', 'https', 'http', 'mailto'],
  allowedCssProperties: [...allowedCssProperties, 'transform', 'transform-origin']
}
// The email is added after this is parsed, so nothing in it can come before the policy.
const SHELL = `<!doctype html><html><head>
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src http: https:; style-src 'unsafe-inline'; form-action 'none'">
<base href="${window.location.origin}/" target="_blank">
<style>${frameCss}</style>
</head><body></body></html>`
const THEME_COLORS = ['--border', '--foreground', '--link', '--muted-foreground']
// Page listeners such as shortcuts, open menus and idle detection need these, and events stop at the edge of a frame.
const FORWARDED_EVENTS = {
  click: MouseEvent,
  keydown: KeyboardEvent,
  mousemove: MouseEvent,
  pointerdown: PointerEvent
}
// The height is read with the frame at this height, so an email sized by the viewport gives the same answer each time.
const MEASURE_HEIGHT_PX = 600
// Wider than any bubble, so the box shows how wide the bubble can get.
const OVERSIZE_PX = 99999
// Height of the box before its frame is built, kept below the height at which the bubble collapses an email.
const PLACEHOLDER_HEIGHT_PX = 300
// The frame is built once its box is this close to the visible part of the list.
const BUILD_MARGIN = '300px 0px'

// Each frame is a new document that blocks the page while it is built, so a scrolling list that provides its scroll element, holdPosition and isLazy gets the frames of its lazy emails built only near its visible part.
const lazy = inject('emailFrameLazy', null)
const built = ref(!lazy?.isLazy())
let nearObserver = null

const box = ref(null)
const frame = ref(null)
let row = null
let root = null
let canClick = true
let rowWidth = 0
let minWidth = 0
let maxWidth = 0
let settledSize = ''
let pendingMeasure = 0

const contentSize = () => {
  const { width, height } = root.getBoundingClientRect()
  return `${width}x${height}`
}

// Measuring waits for the next animation frame, because resizing the box here would raise an error event for the thread's own observer.
const observer = new ResizeObserver(() => {
  cancelAnimationFrame(pendingMeasure)
  pendingMeasure = requestAnimationFrame(() => {
    if (row.clientWidth !== rowWidth || contentSize() !== settledSize) measure()
  })
})

const clean = (html) => {
  const options = { ...SANITIZER_OPTIONS, rewriteExternalLinks: props.rewriteLink }
  try {
    return sanitize(html, '', options)
  } catch {
    // The sanitizer throws on a style tag the browser did not parse as CSS. Such an email is shown without its styles.
    const doc = new DOMParser().parseFromString(html, 'text/html')
    doc.querySelectorAll('style').forEach((style) => style.remove())
    try {
      return sanitize(doc.body.innerHTML, '', options)
    } catch {
      // Still not readable as HTML, so only its text is shown.
      return sanitize('', doc.body.textContent, options)
    }
  }
}

const applyTheme = () => {
  const style = getComputedStyle(box.value)
  root.style.setProperty('--email-color', style.color)
  root.style.setProperty('--email-font-family', style.fontFamily)
  root.style.setProperty('--email-font-size', style.fontSize)
  root.style.setProperty('--email-line-height', parseFloat(style.lineHeight) / parseFloat(style.fontSize))
  for (const name of THEME_COLORS) root.style.setProperty(name, style.getPropertyValue(name))
  // Browsers paint a white page behind a frame whose color scheme differs from the page around it.
  root.style.colorScheme = style.colorScheme
}

// Gives the box the size of the email. The frame keeps the full width of the column, so the email's own width rules apply to that.
const measure = () => {
  // A hidden row has no width. The observer measures again once it is shown.
  if (!row.clientWidth) return
  const boxStyle = box.value.style
  const frameStyle = frame.value.style
  if (row.clientWidth !== rowWidth) {
    rowWidth = row.clientWidth
    boxStyle.width = '0'
    minWidth = box.value.clientWidth
    boxStyle.width = `${OVERSIZE_PX}px`
    maxWidth = box.value.clientWidth
    frameStyle.width = `${maxWidth}px`
  }
  frameStyle.height = `${MEASURE_HEIGHT_PX}px`
  root.style.overflowY = ''
  root.style.setProperty('min-width', `${minWidth}px`, 'important')
  const scrollbarHeight = frame.value.contentWindow.innerHeight - root.clientHeight
  let height = Math.ceil(root.getBoundingClientRect().height) + scrollbarHeight
  frameStyle.height = `${height}px`
  // Content that sticks out below the last line is not part of the element's own height.
  height += root.scrollHeight - root.clientHeight
  frameStyle.height = boxStyle.height = `${height}px`

  const scrollsDown = root.scrollHeight > root.clientHeight
  if (scrollsDown) root.style.overflowY = 'auto'
  const scrolls = scrollsDown || root.scrollWidth > root.clientWidth
  boxStyle.width = `${scrolls ? maxWidth : Math.ceil(root.getBoundingClientRect().width)}px`
  settledSize = contentSize()
  emit('resize')
}

const listen = (doc) => {
  // The answer is known before the first click, because the listener runs during dispatchEvent.
  canClick = false
  doc.addEventListener('probe', () => { canClick = true })
  doc.dispatchEvent(new Event('probe'))

  doc.addEventListener('click', (event) => emit('click', event))
  for (const [type, EventClass] of Object.entries(FORWARDED_EVENTS)) {
    doc.addEventListener(type, (event) => {
      if (!box.value.dispatchEvent(new EventClass(type, event))) event.preventDefault()
    })
  }
}

const fill = () => {
  const doc = frame.value.contentDocument
  // A frame outside the page has no document. It is filled when it returns to the page.
  if (!doc) return
  doc.open()
  doc.write(SHELL)
  doc.close()
  root = doc.documentElement
  for (const font of fonts) doc.fonts.add(font)
  listen(doc)
  root.toggleAttribute('data-hide-quotes', props.hideQuotes)
  root.toggleAttribute('data-zoomable-images', props.zoomableImages && canClick)
  applyTheme()
  render()
  // The panels around a new thread get their width later in the same update, so the email is measured again before the browser paints.
  nextTick(() => {
    if (row.clientWidth !== rowWidth) measure()
  })
  observer.disconnect()
  cancelAnimationFrame(pendingMeasure)
  // The email can be added while the page is still handling a size change, and watching the frame at that moment raises an error event.
  pendingMeasure = requestAnimationFrame(() => {
    observer.observe(row)
    observer.observe(root)
  })
}

const render = () => {
  root.ownerDocument.body.innerHTML = clean(props.html)
  measure()
  emit('ready', { root, canClick })
}

// The browser drops the document of a frame that leaves the page, for example while keep-alive holds the conversation.
const refill = () => {
  if (row && frame.value?.contentDocument !== root?.ownerDocument) fill()
}

// The list keeps the first visible message in place, so an email built above it does not move what the agent is reading.
const build = async () => {
  const restorePosition = lazy.holdPosition()
  built.value = true
  await nextTick()
  // The frame's load event can fill it first, when the browser fires it while the frame is added.
  refill()
  // The bubble collapses a long email after the resize event, and the position is restored once that is applied.
  await nextTick()
  restorePosition()
}

onMounted(() => {
  row = box.value.closest('[data-message-uuid]')
  if (built.value) {
    fill()
    return
  }
  box.value.style.height = `${PLACEHOLDER_HEIGHT_PX}px`
  nearObserver = new IntersectionObserver(
    (entries) => {
      if (!entries.some((entry) => entry.isIntersecting)) return
      nearObserver.disconnect()
      build()
    },
    { root: lazy.root.value, rootMargin: BUILD_MARGIN }
  )
  nearObserver.observe(box.value)
})
onActivated(refill)
onBeforeUnmount(() => {
  nearObserver?.disconnect()
  observer.disconnect()
  cancelAnimationFrame(pendingMeasure)
})

watch(() => props.html, () => root && render(), { flush: 'post' })
watch(
  () => props.hideQuotes,
  (hide) => {
    if (!root) return
    root.toggleAttribute('data-hide-quotes', hide)
    measure()
  },
  { flush: 'post' }
)
watch(
  () => props.dark,
  () => {
    if (!root) return
    applyTheme()
    emit('ready', { root, canClick })
  },
  { flush: 'post' }
)
</script>

<script>
// Loaded once by the page and lent to every frame, so the policy inside a frame needs no font access.
const fonts = [
  ['Geist-Variable.woff2', 'normal'],
  ['Geist-Italic-Variable.woff2', 'italic']
].map(
  ([file, style]) =>
    new FontFace('Geist', `url(/static/public/static/fonts/${file}) format('woff2')`, {
      style,
      weight: '100 900',
      display: 'swap'
    })
)
fonts[0].load().catch(() => {})
</script>
