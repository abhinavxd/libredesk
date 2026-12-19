<template>
  <div class="space-y-4">
    <h3 class="ui-subheading outline-none" tabindex="-1" id="recovery-heading">
      {{ t('twoFactor.saveCodes') }}
    </h3>
    <p class="ui-description">{{ t('twoFactor.saveCodesHint') }}</p>
    <ul
      class="grid overflow-x-auto gap-x-6 gap-y-1.5 rounded-md bg-muted px-4 py-3 font-mono text-xs tabular-nums select-all grid-cols-[repeat(auto-fit,minmax(min(19rem,100%),1fr))] sm:text-sm"
    >
      <li v-for="code in codes" :key="code" class="whitespace-nowrap">{{ code }}</li>
    </ul>
    <div class="flex flex-wrap gap-2">
      <Button type="button" variant="outline" @click="downloadCodes">{{
        t('globals.terms.download')
      }}</Button>
      <Button
        type="button"
        class="h-auto min-h-9 whitespace-normal"
        :isLoading="leaving"
        @click="finish"
        >{{ t('twoFactor.codesSaved') }}</Button
      >
    </div>
  </div>
</template>

<script setup>
import { nextTick, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { downloadBlobResponse } from '@shared-ui/utils/file'
import { Button } from '@shared-ui/components/ui/button'

const props = defineProps({
  codes: { type: Array, required: true }
})
const emit = defineEmits(['done'])
const { t } = useI18n()
const leaving = ref(false)

onMounted(async () => {
  await nextTick()
  document.getElementById('recovery-heading')?.focus()
})

// Keeps the button busy while the parent moves on, which can be a route change after sign-in.
const finish = () => {
  leaving.value = true
  emit('done')
}

const downloadCodes = () => {
  const blob = new Blob([props.codes.join('\n') + '\n'], { type: 'text/plain' })
  downloadBlobResponse({ data: blob }, 'libredesk-recovery-codes.txt')
}
</script>
