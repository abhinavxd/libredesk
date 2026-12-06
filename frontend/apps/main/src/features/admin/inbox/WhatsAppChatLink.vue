<template>
  <section class="box p-4 space-y-4" data-testid="whatsapp-chat-link">
    <div>
      <h3 class="font-medium">{{ $t('inbox.whatsapp.chatLink.title') }}</h3>
      <p class="text-sm text-muted-foreground">{{ $t('inbox.whatsapp.chatLink.description') }}</p>
    </div>

    <div v-if="loading" class="text-sm text-muted-foreground">{{ $t('globals.terms.loading') }}</div>
    <div v-else-if="error" class="flex items-center gap-3 text-sm">
      <span class="text-destructive" role="alert">{{ error }}</span>
      <Button size="sm" variant="outline" type="button" @click="load">{{ $t('inbox.whatsapp.chatLink.retry') }}</Button>
    </div>
    <div v-else class="grid gap-4 md:grid-cols-[1fr_auto]">
      <div class="space-y-3 min-w-0">
        <p class="text-sm">
          <span class="text-muted-foreground">{{ $t('inbox.whatsapp.chatLink.number') }}</span>
          <span class="font-medium ml-1" data-testid="chat-link-number">{{ info.display_phone_number }}</span>
          <span v-if="info.verified_name" class="text-muted-foreground"> · {{ info.verified_name }}</span>
        </p>
        <div class="space-y-1.5">
          <Label :for="textId">{{ $t('inbox.whatsapp.chatLink.text') }}</Label>
          <Textarea
            :id="textId"
            v-model="text"
            rows="2"
            maxlength="500"
            :placeholder="$t('inbox.whatsapp.chatLink.textPlaceholder')"
            data-testid="chat-link-text"
          />
        </div>
        <div class="flex items-center gap-2 rounded-md border bg-muted/40 px-3 py-2">
          <code class="text-xs break-all flex-1" data-testid="chat-link-url">{{ url }}</code>
          <CopyButton :text="url" />
        </div>
        <div class="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" as="a" :href="url" target="_blank" rel="noopener noreferrer">
            <ExternalLink class="h-4 w-4 mr-1" />
            {{ $t('inbox.whatsapp.chatLink.open') }}
          </Button>
          <Button
            size="sm"
            variant="outline"
            as="a"
            :href="qr"
            :download="`whatsapp-${info.phone_number}.png`"
            :disabled="!qr"
            data-testid="chat-link-download"
          >
            <Download class="h-4 w-4 mr-1" />
            {{ $t('inbox.whatsapp.chatLink.downloadQR') }}
          </Button>
        </div>
      </div>
      <img
        v-if="qr"
        :src="qr"
        :alt="$t('inbox.whatsapp.chatLink.qrAlt')"
        class="h-44 w-44 rounded-md border bg-white p-1 justify-self-center"
        data-testid="chat-link-qr"
      />
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, ref, useId, watch } from 'vue'
import QRCode from 'qrcode'
import { Download, ExternalLink } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Label } from '@shared-ui/components/ui/label'
import { Textarea } from '@shared-ui/components/ui/textarea'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import CopyButton from '@/components/button/CopyButton.vue'
import api from '@main/api'
import { chatLinkURL } from '@/features/reports/whatsappCosts.js'

const props = defineProps({
  inboxId: { type: Number, required: true }
})

const textId = useId()
const info = ref({ phone_number: '', display_phone_number: '', verified_name: '' })
const text = ref('')
const qr = ref('')
const loading = ref(true)
const error = ref('')

const url = computed(() => chatLinkURL(info.value.phone_number, text.value))

const load = async () => {
  loading.value = true
  error.value = ''
  try {
    const { data } = await api.getWhatsAppChatLink(props.inboxId)
    info.value = data.data
  } catch (e) {
    error.value = handleHTTPError(e).message
  } finally {
    loading.value = false
  }
}

let seq = 0
watch(
  url,
  async (value) => {
    const mine = ++seq
    if (!value) {
      qr.value = ''
      return
    }
    // A print-ready size: the image is scaled down on screen.
    const data = await QRCode.toDataURL(value, { margin: 2, width: 512, errorCorrectionLevel: 'M' })
    if (mine === seq) qr.value = data
  },
  { immediate: true }
)

onMounted(load)
</script>
