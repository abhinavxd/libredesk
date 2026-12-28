<template>
  <!-- The list is shifted left and clipped, so a divider never starts a wrapped line. -->
  <div class="overflow-hidden">
    <ul class="-ml-3 flex flex-wrap gap-y-1">
      <li
        v-for="item in items"
        :key="item.label + item.text"
        class="relative flex min-w-0 items-center gap-1.5 px-3 before:absolute before:left-0 before:top-1/2 before:h-3.5 before:w-px before:-translate-y-1/2 before:bg-muted-foreground/40"
        :title="item.label"
      >
        <component :is="item.icon" class="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
        <span class="sr-only">{{ item.label }}:</span>
        <span class="min-w-0 [overflow-wrap:anywhere]">{{ item.text }}</span>
      </li>
    </ul>
  </div>
</template>

<script setup>
defineProps({ items: { type: Array, required: true } })
</script>
