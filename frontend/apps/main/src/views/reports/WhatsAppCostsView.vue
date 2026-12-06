<template>
  <div class="overflow-y-auto">
    <div class="p-4 md:p-6 w-full md:w-[calc(100%-3rem)] space-y-4">
      <div class="flex flex-col gap-3 md:flex-row md:items-center md:justify-between">
        <div class="flex flex-wrap items-center gap-2">
          <Select :model-value="inboxId" @update:model-value="selectInbox">
            <SelectTrigger class="w-full sm:w-56 h-8" data-testid="costs-inbox">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="0">{{ $t('report.whatsappCosts.allInboxes') }}</SelectItem>
              <SelectItem v-for="i in inboxes" :key="i.id" :value="String(i.id)">{{ i.name }}</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <div class="flex flex-wrap items-center gap-1">
          <Button
            v-for="option in rangeOptions"
            :key="option"
            size="sm"
            :variant="range === option ? 'default' : 'outline'"
            :disabled="isLoading"
            @click="selectRange(option)"
          >
            {{ option === 0 ? $t('globals.terms.today') : $t('globals.messages.nDays', { days: option }) }}
          </Button>
          <Separator orientation="vertical" class="hidden sm:block h-6 mx-1" />
          <Button size="sm" variant="outline" data-testid="costs-rates" @click="openRates">
            <Coins class="h-4 w-4 mr-1" />
            {{ $t('report.whatsappCosts.rates') }}
          </Button>
          <Button size="sm" variant="outline" as="a" :href="csvURL" data-testid="costs-csv">
            <Download class="h-4 w-4 mr-1" />
            {{ $t('report.heatmap.download') }}
          </Button>
        </div>
      </div>

      <div class="grid gap-3 sm:grid-cols-3" :class="{ 'opacity-50 transition-opacity duration-300': isLoading }">
        <div class="rounded-md border p-4" data-testid="costs-total-messages">
          <p class="text-sm text-muted-foreground">{{ $t('report.whatsappCosts.messages') }}</p>
          <p class="text-2xl font-semibold tabular-nums">{{ report.total.messages }}</p>
        </div>
        <div class="rounded-md border p-4" data-testid="costs-total-billable">
          <p class="text-sm text-muted-foreground">{{ $t('report.whatsappCosts.billable') }}</p>
          <p class="text-2xl font-semibold tabular-nums">{{ report.total.billable }}</p>
        </div>
        <div class="rounded-md border p-4" data-testid="costs-total-cost">
          <p class="text-sm text-muted-foreground">{{ $t('report.whatsappCosts.estimatedCost') }}</p>
          <p class="text-2xl font-semibold tabular-nums">{{ money(report.total.cost) }}</p>
        </div>
      </div>

      <p v-if="!ratesSet && !isLoading" class="text-sm text-muted-foreground" data-testid="costs-no-rates">
        {{ $t('report.whatsappCosts.noRates') }}
        <button type="button" class="underline underline-offset-2 hover:text-foreground" @click="openRates">
          {{ $t('report.whatsappCosts.setRates') }}
        </button>
      </p>

      <div class="grid gap-4 lg:grid-cols-2">
        <div class="min-w-0 rounded-md border" :class="{ 'opacity-50 transition-opacity duration-300': isLoading }">
          <h3 class="px-4 pt-3 text-sm font-medium">{{ $t('report.whatsappCosts.byCategory') }}</h3>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{{ $t('report.whatsappCosts.categoryLabel') }}</TableHead>
                <TableHead class="text-right">{{ $t('report.whatsappCosts.rate') }}</TableHead>
                <TableHead class="text-right">{{ $t('report.whatsappCosts.messages') }}</TableHead>
                <TableHead class="text-right">{{ $t('report.whatsappCosts.billable') }}</TableHead>
                <TableHead class="text-right">{{ $t('report.whatsappCosts.cost') }}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="row in report.categories" :key="row.category" :data-category="row.category">
                <TableCell class="font-medium">{{ categoryName(row.category) }}</TableCell>
                <TableCell class="text-right tabular-nums">{{ money(row.rate) }}</TableCell>
                <TableCell class="text-right tabular-nums">{{ row.messages }}</TableCell>
                <TableCell class="text-right tabular-nums">{{ row.billable }}</TableCell>
                <TableCell class="text-right tabular-nums">{{ money(row.cost) }}</TableCell>
              </TableRow>
              <TableEmpty v-if="!isLoading && report.categories.length === 0" :colspan="5">
                {{ $t('report.whatsappCosts.empty') }}
              </TableEmpty>
            </TableBody>
          </Table>
        </div>

        <div class="min-w-0 rounded-md border p-4 space-y-2" :class="{ 'opacity-50 transition-opacity duration-300': isLoading }">
          <h3 class="text-sm font-medium">{{ $t('report.whatsappCosts.byDay') }}</h3>
          <p v-if="!isLoading && bars.length === 0" class="text-sm text-muted-foreground">
            {{ $t('report.whatsappCosts.empty') }}
          </p>
          <ul class="space-y-1">
            <li v-for="d in bars" :key="d.day" class="grid grid-cols-[6rem_1fr_6rem] items-center gap-2 text-xs" :data-day="d.day">
              <span class="tabular-nums text-muted-foreground">{{ d.day }}</span>
              <span class="h-2 rounded bg-muted overflow-hidden">
                <span class="block h-full rounded bg-primary" :style="{ width: d.percent + '%' }" />
              </span>
              <span class="text-right tabular-nums">{{ ratesSet ? money(d.cost) : d.billable }}</span>
            </li>
          </ul>
        </div>
      </div>

      <div class="rounded-md border" :class="{ 'opacity-50 transition-opacity duration-300': isLoading }">
        <h3 class="px-4 pt-3 text-sm font-medium">{{ $t('report.whatsappCosts.byInbox') }}</h3>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{{ $t('globals.terms.inbox') }}</TableHead>
              <TableHead>{{ $t('report.whatsappCosts.categoryLabel') }}</TableHead>
              <TableHead class="text-right">{{ $t('report.whatsappCosts.messages') }}</TableHead>
              <TableHead class="text-right">{{ $t('report.whatsappCosts.billable') }}</TableHead>
              <TableHead class="text-right">{{ $t('report.whatsappCosts.cost') }}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-for="row in report.inboxes" :key="row.inbox_id + row.category">
              <TableCell class="font-medium">{{ row.inbox_name }}</TableCell>
              <TableCell>{{ categoryName(row.category) }}</TableCell>
              <TableCell class="text-right tabular-nums">{{ row.messages }}</TableCell>
              <TableCell class="text-right tabular-nums">{{ row.billable }}</TableCell>
              <TableCell class="text-right tabular-nums">{{ money(row.cost) }}</TableCell>
            </TableRow>
            <TableEmpty v-if="!isLoading && report.inboxes.length === 0" :colspan="5">
              {{ $t('report.whatsappCosts.empty') }}
            </TableEmpty>
          </TableBody>
        </Table>
      </div>
      <p class="text-xs text-muted-foreground">{{ $t('report.whatsappCosts.hint') }}</p>
    </div>

    <Dialog v-model:open="ratesOpen">
      <DialogContent class="sm:max-w-[440px]">
        <DialogHeader>
          <DialogTitle>{{ $t('report.whatsappCosts.ratesTitle') }}</DialogTitle>
          <DialogDescription>{{ $t('report.whatsappCosts.ratesDescription') }}</DialogDescription>
        </DialogHeader>
        <form class="grid gap-3" @submit.prevent="saveRates">
          <div class="grid grid-cols-[1fr_8rem] items-center gap-2">
            <Label for="rate-currency">{{ $t('report.whatsappCosts.currency') }}</Label>
            <Input id="rate-currency" v-model="ratesForm.currency" maxlength="3" class="uppercase" data-testid="rate-currency" />
            <template v-for="field in RATE_FIELDS" :key="field">
              <Label :for="'rate-' + field">{{ $t('report.whatsappCosts.category.' + field) }}</Label>
              <Input
                :id="'rate-' + field"
                v-model="ratesForm[field]"
                type="number"
                min="0"
                max="100"
                step="0.0001"
                inputmode="decimal"
                :data-testid="'rate-' + field"
              />
            </template>
          </div>
          <p v-if="ratesProblem" class="text-sm text-destructive" role="alert">
            {{ ratesProblem === 'currency' ? $t('report.whatsappCosts.invalidCurrency') : $t('report.whatsappCosts.invalidRate') }}
          </p>
          <DialogFooter>
            <Button type="button" variant="ghost" @click="ratesOpen = false">{{ $t('globals.messages.cancel') }}</Button>
            <Button type="submit" :disabled="savingRates" data-testid="rates-save">{{ $t('globals.messages.save') }}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  </div>
</template>

<script setup>
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Coins, Download } from 'lucide-vue-next'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { Button } from '@shared-ui/components/ui/button/index.js'
import { Input } from '@shared-ui/components/ui/input'
import { Label } from '@shared-ui/components/ui/label'
import { Separator } from '@shared-ui/components/ui/separator'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@shared-ui/components/ui/select'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle
} from '@shared-ui/components/ui/dialog'
import {
  Table,
  TableBody,
  TableCell,
  TableEmpty,
  TableHead,
  TableHeader,
  TableRow
} from '@shared-ui/components/ui/table'
import api from '@main/api'
import {
  RATE_FIELDS,
  categoryLabelKey,
  dayBars,
  formatCost,
  normalizeRates,
  validateRates
} from '@/features/reports/whatsappCosts.js'

const { t, locale } = useI18n()
const emitter = useEmitter()

const rangeOptions = [0, 7, 30, 90]
const range = ref(30)
const inboxId = ref('0')
const inboxes = ref([])
const isLoading = ref(false)
const emptyReport = () => ({ currency: 'USD', rates: {}, total: { messages: 0, billable: 0, cost: 0 }, categories: [], inboxes: [], days: [] })
const report = ref(emptyReport())

const ratesOpen = ref(false)
const savingRates = ref(false)
const ratesProblem = ref('')
const ratesForm = reactive({ currency: 'USD', marketing: 0, utility: 0, authentication: 0, service: 0 })

// A fixed field clears the message until the next save.
watch(ratesForm, () => (ratesProblem.value = ''))

const ratesSet = computed(() => RATE_FIELDS.some((f) => Number(report.value.rates?.[f]) > 0))
const bars = computed(() => dayBars(report.value.days))
const csvURL = computed(() => `/api/v1/reports/whatsapp-costs?days=${range.value}&inbox_id=${inboxId.value}&format=csv`)

const money = (v) => formatCost(v, report.value.currency, locale.value)
const categoryName = (c) => {
  const key = categoryLabelKey(c)
  return key ? t(key) : c
}

const toastError = (error) =>
  emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { variant: 'destructive', description: handleHTTPError(error).message })

const load = async () => {
  isLoading.value = true
  try {
    const { data } = await api.getWhatsAppCosts({ days: range.value, inbox_id: inboxId.value })
    report.value = { ...emptyReport(), ...(data.data || {}) }
  } catch (error) {
    toastError(error)
  } finally {
    isLoading.value = false
  }
}

const loadInboxes = async () => {
  try {
    const { data } = await api.getInboxes()
    inboxes.value = (data.data || []).filter((i) => i.channel === 'whatsapp')
  } catch (error) {
    toastError(error)
  }
}

const selectRange = (days) => {
  if (days === range.value) return
  range.value = days
  load()
}

const selectInbox = (value) => {
  inboxId.value = value
  load()
}

const openRates = () => {
  Object.assign(ratesForm, { currency: report.value.currency || 'USD' })
  for (const f of RATE_FIELDS) ratesForm[f] = report.value.rates?.[f] ?? 0
  ratesProblem.value = ''
  ratesOpen.value = true
}

const saveRates = async () => {
  ratesProblem.value = validateRates(ratesForm)
  if (ratesProblem.value) return
  savingRates.value = true
  try {
    await api.updateWhatsAppRates(normalizeRates(ratesForm))
    ratesOpen.value = false
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, { description: t('report.whatsappCosts.ratesSaved') })
    await load()
  } catch (error) {
    toastError(error)
  } finally {
    savingRates.value = false
  }
}

onMounted(() => {
  load()
  loadInboxes()
})
</script>
