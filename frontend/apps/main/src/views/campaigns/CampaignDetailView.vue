<template>
  <div class="overflow-y-auto">
    <div v-if="campaign" class="p-4 md:p-6 w-full md:w-[calc(100%-3rem)] max-w-6xl space-y-6">
      <!-- Header -->
      <div class="flex flex-wrap items-start justify-between gap-4">
        <div class="space-y-1">
          <div class="flex items-center gap-2">
            <h2 class="text-xl font-semibold" data-testid="campaign-title">{{ campaign.name }}</h2>
            <CampaignStatusBadge :status="campaign.status" />
          </div>
          <p class="text-sm text-muted-foreground">
            {{ campaign.inbox_name }} · {{ campaign.template_name || '–' }} · {{ campaign.segment_name || '–' }} ·
            {{ $t('campaign.detail.rate', { rate: campaign.rate_per_minute }) }}
          </p>
          <p class="text-xs text-muted-foreground">{{ timeline }}</p>
        </div>
        <div class="flex flex-wrap gap-2">
          <template v-if="campaign.status === 'draft'">
            <Button variant="outline" as-child>
              <router-link :to="{ name: 'campaign-edit', params: { id: campaign.id } }">{{ $t('globals.messages.edit') }}</router-link>
            </Button>
            <Button variant="outline" data-testid="campaign-schedule-open" @click="scheduleOpen = true">
              <CalendarClock class="h-4 w-4 mr-1" />{{ $t('campaign.detail.schedule') }}
            </Button>
            <Button data-testid="campaign-send-now" @click="confirmSend = true">
              <Send class="h-4 w-4 mr-1" />{{ $t('campaign.detail.sendNow') }}
            </Button>
          </template>
          <Button v-if="campaign.status === 'scheduled'" variant="outline" @click="act('unschedule')">
            {{ $t('campaign.detail.unschedule') }}
          </Button>
          <Button v-if="campaign.status === 'running'" variant="outline" data-testid="campaign-pause" @click="act('pause')">
            <Pause class="h-4 w-4 mr-1" />{{ $t('campaign.detail.pause') }}
          </Button>
          <Button v-if="campaign.status === 'paused'" data-testid="campaign-resume" @click="act('resume')">
            <Play class="h-4 w-4 mr-1" />{{ $t('campaign.detail.resume') }}
          </Button>
          <Button v-if="canCancel(campaign.status)" variant="outline" data-testid="campaign-cancel" @click="confirmCancel = true">
            {{ $t('campaign.detail.cancel') }}
          </Button>
          <Button v-if="campaign.audience_ready" variant="outline" as="a" :href="`/api/v1/campaigns/${campaign.id}/export`">
            <Download class="h-4 w-4 mr-1" />CSV
          </Button>
          <Button v-if="canDelete(campaign.status)" variant="ghost" @click="confirmDelete = true">
            <Trash2 class="h-4 w-4" /><span class="sr-only">{{ $t('globals.messages.delete') }}</span>
          </Button>
        </div>
      </div>

      <div v-if="campaign.last_error" class="rounded-md border border-destructive/50 bg-destructive/5 p-3 text-sm" data-testid="campaign-error">
        {{ $t('campaign.detail.pausedBecause') }} {{ campaign.last_error }}
      </div>

      <!-- Funnel -->
      <div v-if="campaign.audience_ready" class="grid gap-3 grid-cols-2 md:grid-cols-4 lg:grid-cols-7" data-testid="campaign-stats">
        <div v-for="card in cards" :key="card.key" class="rounded-md border p-3" :data-stat="card.key">
          <div class="text-xs text-muted-foreground">{{ $t(`campaign.stat.${card.key}`) }}</div>
          <div class="text-2xl font-semibold tabular-nums">{{ card.value }}</div>
          <div v-if="card.of !== undefined" class="text-xs text-muted-foreground tabular-nums">{{ percent(card.value, card.of) }}%</div>
        </div>
      </div>
      <p v-else-if="['running', 'paused'].includes(campaign.status)" class="text-sm text-muted-foreground">
        {{ $t('campaign.detail.buildingAudience') }}
      </p>

      <!-- Recipients -->
      <div v-if="campaign.audience_ready" class="space-y-3">
        <div class="flex flex-wrap gap-1">
          <Button
            v-for="f in filters"
            :key="f || 'all'"
            size="sm"
            :variant="state === f ? 'secondary' : 'ghost'"
            :data-filter="f || 'all'"
            @click="setState(f)"
          >
            {{ f ? $t(`campaign.state.${f}`) : $t('campaign.detail.all') }}
          </Button>
        </div>
        <div class="rounded-md border" :class="{ 'opacity-50': loadingRecipients }">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{{ $t('globals.terms.contact') }}</TableHead>
                <TableHead>WhatsApp</TableHead>
                <TableHead>{{ $t('globals.terms.status') }}</TableHead>
                <TableHead>{{ $t('campaign.detail.sentAt') }}</TableHead>
                <TableHead>{{ $t('campaign.detail.detail') }}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="r in recipients" :key="r.id" :data-state="r.state">
                <TableCell>
                  <router-link :to="{ name: 'contact-detail', params: { id: r.contact_id } }" class="hover:underline">
                    {{ [r.first_name, r.last_name].filter(Boolean).join(' ') }}
                  </router-link>
                </TableCell>
                <TableCell class="tabular-nums">{{ r.wa_id ? '+' + r.wa_id : '–' }}</TableCell>
                <TableCell>
                  <span class="text-sm">{{ $t(`campaign.state.${r.state}`) }}</span>
                  <Badge v-if="r.replied" variant="secondary" class="ml-1">{{ $t('campaign.stat.replied') }}</Badge>
                </TableCell>
                <TableCell class="text-sm text-muted-foreground">{{ r.sent_at ? fmt(r.sent_at) : '–' }}</TableCell>
                <TableCell class="text-sm">
                  <router-link
                    v-if="r.conversation_uuid"
                    :to="{ name: 'inbox-conversation', params: { type: 'all', uuid: r.conversation_uuid } }"
                    class="text-primary hover:underline mr-2"
                  >{{ $t('campaign.detail.openConversation') }}</router-link>
                  <span class="text-muted-foreground">{{ reasonText(r.reason, t) }}</span>
                </TableCell>
              </TableRow>
              <TableEmpty v-if="!loadingRecipients && !recipients.length" :colspan="5">
                {{ $t('campaign.detail.noRecipients') }}
              </TableEmpty>
            </TableBody>
          </Table>
        </div>
        <div v-if="totalPages > 1" class="flex items-center justify-end gap-2 text-sm">
          <Button size="sm" variant="outline" :disabled="page <= 1" @click="goPage(page - 1)">‹</Button>
          <span class="tabular-nums">{{ page }} / {{ totalPages }}</span>
          <Button size="sm" variant="outline" :disabled="page >= totalPages" @click="goPage(page + 1)">›</Button>
        </div>
      </div>
    </div>

    <!-- Send now -->
    <AlertDialog :open="confirmSend" @update:open="(v) => (confirmSend = v)">
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{{ $t('campaign.detail.sendNowTitle') }}</AlertDialogTitle>
          <AlertDialogDescription>{{ $t('campaign.detail.sendNowConfirm') }}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{{ $t('globals.messages.cancel') }}</AlertDialogCancel>
          <AlertDialogAction data-testid="campaign-send-confirm" @click="schedule(null)">{{ $t('campaign.detail.sendNow') }}</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>

    <!-- Schedule -->
    <Dialog :open="scheduleOpen" @update:open="(v) => (scheduleOpen = v)">
      <DialogContent class="max-w-sm">
        <DialogHeader>
          <DialogTitle>{{ $t('campaign.detail.schedule') }}</DialogTitle>
          <DialogDescription>{{ $t('campaign.detail.scheduleHint') }}</DialogDescription>
        </DialogHeader>
        <Input v-model="scheduleAt" type="datetime-local" :min="minSchedule" data-testid="campaign-schedule-at" />
        <DialogFooter>
          <Button :disabled="!scheduleAt" data-testid="campaign-schedule-confirm" @click="schedule(scheduleAt)">
            {{ $t('campaign.detail.schedule') }}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>

    <!-- Cancel -->
    <AlertDialog :open="confirmCancel" @update:open="(v) => (confirmCancel = v)">
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{{ $t('campaign.detail.cancelTitle') }}</AlertDialogTitle>
          <AlertDialogDescription>{{ $t('campaign.detail.cancelConfirm') }}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{{ $t('globals.messages.close') }}</AlertDialogCancel>
          <AlertDialogAction variant="destructive" data-testid="campaign-cancel-confirm" @click="act('cancel')">
            {{ $t('campaign.detail.cancel') }}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>

    <!-- Delete -->
    <AlertDialog :open="confirmDelete" @update:open="(v) => (confirmDelete = v)">
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{{ $t('campaign.detail.deleteTitle') }}</AlertDialogTitle>
          <AlertDialogDescription>{{ $t('campaign.detail.deleteConfirm', { name: campaign?.name }) }}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{{ $t('globals.messages.cancel') }}</AlertDialogCancel>
          <AlertDialogAction variant="destructive" @click="remove">{{ $t('globals.messages.delete') }}</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  </div>
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { format } from 'date-fns'
import { CalendarClock, Download, Pause, Play, Send, Trash2 } from 'lucide-vue-next'
import { Badge } from '@shared-ui/components/ui/badge'
import { Button } from '@shared-ui/components/ui/button'
import { Input } from '@shared-ui/components/ui/input'
import {
  Table,
  TableBody,
  TableCell,
  TableEmpty,
  TableHead,
  TableHeader,
  TableRow
} from '@shared-ui/components/ui/table'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle
} from '@shared-ui/components/ui/alert-dialog'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle
} from '@shared-ui/components/ui/dialog'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import CampaignStatusBadge from '@/features/campaigns/CampaignStatusBadge.vue'
import { STATES, canCancel, canDelete, isActive, percent, reasonText } from '@/features/campaigns/campaign.js'
import api from '@main/api'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const emitter = useEmitter()

const id = computed(() => Number(route.params.id))
const campaign = ref(null)
const recipients = ref([])
const loadingRecipients = ref(false)
const state = ref('')
const page = ref(1)
const totalPages = ref(1)
const confirmSend = ref(false)
const confirmCancel = ref(false)
const confirmDelete = ref(false)
const scheduleOpen = ref(false)
const scheduleAt = ref('')
let timer = null

const filters = ['', ...STATES, 'replied']

const toast = (error) =>
  emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { variant: 'destructive', description: handleHTTPError(error).message })

const fmt = (ts) => format(new Date(ts), 'd MMM yyyy, HH:mm')

const minSchedule = computed(() => format(new Date(), "yyyy-MM-dd'T'HH:mm"))

const timeline = computed(() => {
  const c = campaign.value
  const parts = []
  if (c.scheduled_at && c.status === 'scheduled') parts.push(t('campaign.detail.scheduledFor', { date: fmt(c.scheduled_at) }))
  if (c.started_at) parts.push(t('campaign.detail.startedAt', { date: fmt(c.started_at) }))
  if (c.finished_at) parts.push(t('campaign.detail.finishedAt', { date: fmt(c.finished_at) }))
  if (c.created_by_name) parts.push(t('campaign.detail.createdBy', { name: c.created_by_name }))
  return parts.join(' · ')
})

// Sent, delivered and read are shares of the messages sent out; the rest are shares of all.
const cards = computed(() => {
  const s = campaign.value.stats
  const out = s.total - s.skipped
  return [
    { key: 'total', value: s.total },
    { key: 'sent', value: s.sent, of: out },
    { key: 'delivered', value: s.delivered, of: out },
    { key: 'read', value: s.read, of: out },
    { key: 'replied', value: s.replied, of: out },
    { key: 'failed', value: s.failed, of: out },
    { key: 'skipped', value: s.skipped, of: s.total }
  ]
})

const loadRecipients = async () => {
  loadingRecipients.value = true
  try {
    const { data } = await api.getCampaignRecipients(id.value, { state: state.value, page: page.value, page_size: 50 })
    recipients.value = data.data.results || []
    totalPages.value = data.data.total_pages || 1
  } catch (error) {
    toast(error)
  } finally {
    loadingRecipients.value = false
  }
}

const load = async (quiet = false) => {
  try {
    const { data } = await api.getCampaign(id.value)
    campaign.value = data.data
    if (campaign.value.audience_ready) await loadRecipients()
  } catch (error) {
    if (!quiet) toast(error)
  }
  clearTimeout(timer)
  // Statuses keep arriving from WhatsApp after a campaign ends, so a recent one keeps refreshing.
  const recent = campaign.value?.finished_at && Date.now() - new Date(campaign.value.finished_at) < 3600e3
  if (campaign.value && (isActive(campaign.value.status) || campaign.value.status === 'paused' || recent)) {
    timer = setTimeout(() => load(true), 5000)
  }
}

const setState = (s) => {
  state.value = s
  page.value = 1
  loadRecipients()
}

const goPage = (p) => {
  page.value = p
  loadRecipients()
}

const schedule = async (at) => {
  scheduleOpen.value = false
  confirmSend.value = false
  try {
    const { data } = await api.scheduleCampaign(id.value, at ? { scheduled_at: new Date(at).toISOString() } : {})
    campaign.value = data.data
    load(true)
  } catch (error) {
    toast(error)
  }
}

const act = async (action) => {
  confirmCancel.value = false
  try {
    const { data } = await api.campaignAction(id.value, action)
    campaign.value = data.data
    load(true)
  } catch (error) {
    toast(error)
  }
}

const remove = async () => {
  confirmDelete.value = false
  try {
    await api.deleteCampaign(id.value)
    router.push({ name: 'campaign-list' })
  } catch (error) {
    toast(error)
  }
}

watch(id, () => load())
onMounted(load)
onUnmounted(() => clearTimeout(timer))
</script>
