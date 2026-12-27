<template>
  <div v-if="report.error.value" class="flex flex-1 flex-col items-center justify-center gap-3 text-center" :class="height" role="alert">
    <p class="text-sm text-muted-foreground">{{ report.error.value }}</p>
    <Button type="button" variant="outline" size="sm" @click="report.reload">{{ $t('globals.terms.tryAgain') }}</Button>
  </div>
  <Skeleton v-else-if="!report.data.value" class="w-full flex-1" :class="height" />
  <div v-else-if="empty" class="flex flex-1 items-center justify-center text-sm text-muted-foreground" :class="height">
    {{ $t('globals.messages.noResultsFound') }}
  </div>
  <!-- The delay keeps quick answers from flashing. Old rows cannot be opened, as the filters have already changed. -->
  <div v-else class="min-w-0 flex-1 transition-opacity duration-150" :class="{ 'pointer-events-none opacity-50 delay-150': report.loading.value }" :aria-busy="report.loading.value">
    <slot />
  </div>
</template>

<script setup>
import { Button } from '@shared-ui/components/ui/button'
import { Skeleton } from '@shared-ui/components/ui/skeleton'

defineProps({
  report: { type: Object, required: true },
  empty: { type: Boolean, default: false },
  // Keeps the space of the content while there is none, so the page does not jump.
  height: { type: String, default: 'min-h-40' }
})
</script>
