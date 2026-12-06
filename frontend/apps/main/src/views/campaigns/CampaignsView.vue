<template>
  <div class="overflow-y-auto">
    <div class="p-4 md:p-6 w-full md:w-[calc(100%-3rem)] space-y-4">
      <div class="flex items-center justify-between gap-2">
        <p class="text-sm text-muted-foreground">{{ $t('campaign.list.intro') }}</p>
        <Button as-child>
          <router-link :to="{ name: 'campaign-new' }" data-testid="campaign-new">{{ $t('campaign.form.new') }}</router-link>
        </Button>
      </div>
      <div class="rounded-md border" :class="{ 'opacity-50': loading }">
        <Table>
          <!-- On a phone only name, status and progress show; the detail page has the rest. -->
          <TableHeader>
            <TableRow>
              <TableHead>{{ $t('globals.terms.name') }}</TableHead>
              <TableHead>{{ $t('globals.terms.status') }}</TableHead>
              <TableHead class="hidden md:table-cell">{{ $t('campaign.form.segment') }}</TableHead>
              <TableHead class="hidden md:table-cell">{{ $t('campaign.form.template') }}</TableHead>
              <TableHead>{{ $t('campaign.list.progress') }}</TableHead>
              <TableHead class="hidden md:table-cell">{{ $t('campaign.list.date') }}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-for="c in campaigns" :key="c.id" :data-campaign-id="c.id">
              <TableCell class="font-medium">
                <router-link :to="{ name: 'campaign-detail', params: { id: c.id } }" class="hover:underline">
                  {{ c.name }}
                </router-link>
                <div class="text-xs text-muted-foreground">{{ c.inbox_name }}</div>
              </TableCell>
              <TableCell><CampaignStatusBadge :status="c.status" /></TableCell>
              <TableCell class="hidden md:table-cell text-muted-foreground">{{ c.segment_name || '–' }}</TableCell>
              <TableCell class="hidden md:table-cell text-muted-foreground">{{ c.template_name || '–' }}</TableCell>
              <TableCell class="w-32 md:w-48">
                <template v-if="c.audience_ready">
                  <div class="flex items-center gap-2">
                    <div class="h-1.5 flex-1 rounded-full bg-muted overflow-hidden">
                      <div class="h-full bg-primary" :style="{ width: percent(c.processed, c.recipients) + '%' }" />
                    </div>
                    <span class="text-xs tabular-nums text-muted-foreground">{{ c.processed }}/{{ c.recipients }}</span>
                  </div>
                </template>
                <span v-else class="text-muted-foreground">–</span>
              </TableCell>
              <TableCell class="hidden md:table-cell text-muted-foreground text-sm">{{ when(c) }}</TableCell>
            </TableRow>
            <TableEmpty v-if="!loading && !campaigns.length" :colspan="6">
              {{ $t('campaign.list.empty') }}
            </TableEmpty>
          </TableBody>
        </Table>
      </div>
    </div>
  </div>
</template>

<script setup>
import { onMounted, onUnmounted, ref } from 'vue'
import { format } from 'date-fns'
import { Button } from '@shared-ui/components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableEmpty,
  TableHead,
  TableHeader,
  TableRow
} from '@shared-ui/components/ui/table'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import CampaignStatusBadge from '@/features/campaigns/CampaignStatusBadge.vue'
import { isActive, percent } from '@/features/campaigns/campaign.js'
import api from '@main/api'

const emitter = useEmitter()
const campaigns = ref([])
const loading = ref(false)
let timer = null

const when = (c) => {
  const ts = c.finished_at || c.started_at || c.scheduled_at || c.created_at
  return ts ? format(new Date(ts), 'd MMM yyyy, HH:mm') : '–'
}

const load = async (quiet = false) => {
  if (!quiet) loading.value = true
  try {
    const { data } = await api.getCampaigns()
    campaigns.value = data.data || []
  } catch (error) {
    if (!quiet) emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { variant: 'destructive', description: handleHTTPError(error).message })
  } finally {
    loading.value = false
  }
  clearTimeout(timer)
  if (campaigns.value.some((c) => isActive(c.status))) timer = setTimeout(() => load(true), 5000)
}

onMounted(load)
onUnmounted(() => clearTimeout(timer))
</script>
