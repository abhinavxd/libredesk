<template>
  <div class="space-y-4">
    <div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between sm:gap-4">
      <div>
        <h3 class="text-lg font-semibold">{{ t('webhook.deliveries') }}</h3>
        <p class="text-sm text-muted-foreground">{{ t('webhook.deliveriesDescription') }}</p>
      </div>
      <div class="flex items-center gap-2">
        <select
          v-model="status"
          class="h-9 rounded-md border border-input bg-background px-2 text-sm"
          @change="load(1)"
        >
          <option value="">{{ t('webhook.allStatuses') }}</option>
          <option v-for="s in statuses" :key="s" :value="s">
            {{ t(`webhook.deliveryStatus.${s}`) }}
          </option>
        </select>
        <Button variant="outline" size="sm" :isLoading="loading" @click="load(page)">
          <RefreshCw class="h-4 w-4" />
        </Button>
      </div>
    </div>

    <div class="rounded-md border">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{{ t('globals.terms.createdAt') }}</TableHead>
            <TableHead class="hidden sm:table-cell">{{ t('globals.terms.event', 1) }}</TableHead>
            <TableHead>{{ t('globals.terms.status', 1) }}</TableHead>
            <TableHead class="hidden sm:table-cell">{{ t('webhook.attempts') }}</TableHead>
            <TableHead>{{ t('webhook.lastResult') }}</TableHead>
            <TableHead />
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-if="deliveries.length === 0">
            <TableCell colspan="6" class="text-center text-muted-foreground">
              {{ t('webhook.noDeliveries') }}
            </TableCell>
          </TableRow>
          <TableRow v-for="d in deliveries" :key="d.id">
            <TableCell class="whitespace-nowrap">
              {{ formatTime(d.created_at) }}
              <!-- On a phone the event goes under the date instead of in its own column. -->
              <div class="sm:hidden font-mono text-xs text-muted-foreground">{{ d.event }}</div>
            </TableCell>
            <TableCell class="hidden sm:table-cell font-mono text-xs">{{ d.event }}</TableCell>
            <TableCell>
              <Badge :variant="badgeVariant(d.status)">
                {{ t(`webhook.deliveryStatus.${d.status}`) }}
              </Badge>
              <div v-if="d.status === 'pending' && d.attempts > 0" class="mt-1 text-xs text-muted-foreground">
                {{ t('webhook.nextAttempt', { time: formatTime(d.next_attempt_at) }) }}
              </div>
            </TableCell>
            <TableCell class="hidden sm:table-cell">{{ d.attempts }}</TableCell>
            <TableCell class="max-w-xs">
              <span v-if="d.last_status_code" class="font-mono text-xs">HTTP {{ d.last_status_code }}</span>
              <div
                v-if="d.last_error && !d.last_error.startsWith('HTTP ')"
                class="truncate text-xs text-muted-foreground"
                :title="d.last_error"
              >
                {{ d.last_error }}
              </div>
            </TableCell>
            <TableCell class="text-right">
              <Button
                v-if="d.status === 'failed' || d.status === 'cancelled'"
                variant="outline"
                size="sm"
                :isLoading="retrying === d.id"
                @click="retry(d)"
              >
                {{ t('webhook.retryDelivery') }}
              </Button>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>

    <div v-if="totalPages > 1" class="flex items-center justify-end gap-2 text-sm">
      <Button variant="outline" size="sm" :disabled="page <= 1" @click="load(page - 1)">
        <ChevronLeft class="h-4 w-4" />
      </Button>
      <span>{{ page }} / {{ totalPages }}</span>
      <Button variant="outline" size="sm" :disabled="page >= totalPages" @click="load(page + 1)">
        <ChevronRight class="h-4 w-4" />
      </Button>
    </div>
  </div>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { format } from 'date-fns'
import { ChevronLeft, ChevronRight, RefreshCw } from 'lucide-vue-next'
import { Badge } from '@shared-ui/components/ui/badge'
import { Button } from '@shared-ui/components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow
} from '@shared-ui/components/ui/table'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import api from '@/api'
import { useEmitter } from '@/composables/useEmitter'
import { EMITTER_EVENTS } from '@/constants/emitterEvents.js'

const props = defineProps({
  webhookId: {
    type: [String, Number],
    required: true
  }
})

const { t } = useI18n()
const emitter = useEmitter()
const statuses = ['pending', 'delivered', 'failed', 'cancelled']
const deliveries = ref([])
const status = ref('')
const page = ref(1)
const totalPages = ref(0)
const loading = ref(false)
const retrying = ref(null)

const badgeVariant = (s) =>
  ({ delivered: 'success', failed: 'destructive', pending: 'secondary' })[s] || 'outline'

const formatTime = (value) => (value ? format(new Date(value), 'PPpp') : '')

const showError = (error) =>
  emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
    variant: 'destructive',
    description: handleHTTPError(error).message
  })

const load = async (p) => {
  loading.value = true
  try {
    const resp = await api.getWebhookDeliveries(props.webhookId, {
      page: p,
      page_size: 20,
      status: status.value
    })
    const data = resp.data.data
    deliveries.value = data.results || []
    totalPages.value = data.total_pages || 0
    page.value = p
  } catch (error) {
    showError(error)
  } finally {
    loading.value = false
  }
}

const retry = async (delivery) => {
  retrying.value = delivery.id
  try {
    await api.retryWebhookDelivery(props.webhookId, delivery.id)
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'success',
      description: t('webhook.deliveryRetried')
    })
    await load(page.value)
  } catch (error) {
    showError(error)
  } finally {
    retrying.value = null
  }
}

onMounted(() => load(1))

defineExpose({ load })
</script>
