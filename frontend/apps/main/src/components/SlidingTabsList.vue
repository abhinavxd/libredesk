<template>
  <TabsList ref="list" class="relative" @pointerdown.capture="slides = true" @keydown.capture="slides = false">
    <span class="pointer-events-none absolute inset-0 drop-shadow-sm" aria-hidden="true">
      <span
        class="absolute inset-0 bg-background motion-reduce:transition-none"
        :class="slides && 'transition-[clip-path] duration-200 ease-[cubic-bezier(0.23,1,0.32,1)]'"
        :style="{ clipPath }"
      ></span>
    </span>
    <slot />
  </TabsList>
</template>

<script setup>
import { nextTick, ref, watch } from 'vue'
import { useResizeObserver } from '@vueuse/core'
import { TabsList } from '@shared-ui/components/ui/tabs'

const props = defineProps({ value: { type: String, required: true } })
const list = ref(null)
const clipPath = ref('inset(0 100% 0 0)')
// Pointer clicks slide the highlight. Arrow keys move it at once.
const slides = ref(false)

const measure = () => {
  const el = list.value?.$el
  const active = el?.querySelector('[data-state=active]')
  if (!active) return
  const right = el.clientWidth - active.offsetLeft - active.offsetWidth
  const bottom = el.clientHeight - active.offsetTop - active.offsetHeight
  clipPath.value = `inset(${active.offsetTop}px ${right}px ${bottom}px ${active.offsetLeft}px round calc(var(--radius) - 2px))`
}

watch(() => props.value, () => nextTick(measure))
useResizeObserver(() => list.value?.$el, measure)
</script>
