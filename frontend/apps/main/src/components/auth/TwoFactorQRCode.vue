<template>
  <div class="space-y-5">
    <p :id="hintId" class="ui-description">{{ t('twoFactor.scanHint') }}</p>
    <div class="mx-auto w-fit rounded-md border border-border bg-white p-2">
      <img :src="setup.qr_code" :alt="t('twoFactor.qrAlt')" width="176" height="176" />
    </div>
    <details class="group text-sm">
      <summary
        class="flex w-fit cursor-pointer list-none items-center gap-1.5 text-muted-foreground can-hover:hover:text-foreground [&::-webkit-details-marker]:hidden"
      >
        <ChevronRight
          class="size-3.5 transition-transform duration-150 ease-out group-open:rotate-90 motion-reduce:transition-none"
          aria-hidden="true"
        />
        {{ t('twoFactor.manualSetup') }}
      </summary>
      <div class="mt-3 space-y-2 pl-5">
        <p class="ui-description">{{ t('twoFactor.manualHint') }}</p>
        <code
          class="block w-fit max-w-full break-all select-all rounded-md bg-muted px-3 py-2 font-mono text-sm tracking-wider"
          >{{ setup.secret }}</code
        >
      </div>
    </details>
  </div>
</template>

<script setup>
import { useI18n } from 'vue-i18n'
import { ChevronRight } from 'lucide-vue-next'

defineProps({
  setup: { type: Object, required: true },
  hintId: { type: String, default: 'setup-hint' }
})
const { t } = useI18n()
</script>
