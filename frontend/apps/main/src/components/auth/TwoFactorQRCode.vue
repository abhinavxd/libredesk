<template>
  <div class="space-y-5">
    <p :id="hintId" class="text-sm text-muted-foreground">{{ t('twoFactor.scanHint') }}</p>
    <img :src="setup.qr_code" :alt="t('twoFactor.qrAlt')" width="256" height="256" />
    <details class="text-sm">
      <summary class="cursor-pointer">{{ t('twoFactor.manualSetup') }}</summary>
      <p class="mt-2 text-muted-foreground">{{ t('twoFactor.manualHint') }}</p>
      <code class="mt-2 block break-all select-all">{{ setup.secret }}</code>
    </details>
  </div>
</template>

<script setup>
import { useI18n } from 'vue-i18n'

defineProps({
  setup: { type: Object, required: true },
  hintId: { type: String, default: 'setup-hint' }
})
const { t } = useI18n()
</script>
