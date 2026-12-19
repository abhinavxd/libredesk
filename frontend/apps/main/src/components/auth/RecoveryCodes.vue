<template>
  <div class="space-y-4">
    <h3 class="font-medium" tabindex="-1" id="recovery-heading">
      {{ t('twoFactor.saveCodes') }}
    </h3>
    <p class="text-sm text-muted-foreground">{{ t('twoFactor.saveCodesHint') }}</p>
    <pre class="rounded-md border p-4 text-sm overflow-x-auto select-all">{{ codes.join('\n') }}</pre>
    <div class="flex flex-wrap gap-3">
      <Button type="button" variant="outline" @click="downloadCodes">{{
        t('globals.terms.download')
      }}</Button>
      <Button type="button" @click="emit('done')">{{ t('twoFactor.codesSaved') }}</Button>
    </div>
  </div>
</template>

<script setup>
import { nextTick, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { downloadBlobResponse } from '@shared-ui/utils/file'
import { Button } from '@shared-ui/components/ui/button'

const props = defineProps({
  codes: { type: Array, required: true }
})
const emit = defineEmits(['done'])
const { t } = useI18n()

onMounted(async () => {
  await nextTick()
  document.getElementById('recovery-heading')?.focus()
})

const downloadCodes = () => {
  const blob = new Blob([props.codes.join('\n') + '\n'], { type: 'text/plain' })
  downloadBlobResponse({ data: blob }, 'libredesk-recovery-codes.txt')
}
</script>
