<template>
  <Dialog :open="Boolean(card)" @update:open="(value) => !value && emit('close')">
    <DialogContent v-if="draft" class="flex max-h-[90vh] flex-col gap-0 p-0 sm:max-w-5xl">
      <DialogHeader class="border-b border-border p-5 pr-12">
        <DialogTitle>{{ isNew ? $t('report.card.add') : $t('report.card.edit') }}</DialogTitle>
        <DialogDescription>{{ $t('report.card.description') }}</DialogDescription>
      </DialogHeader>
      <div class="min-h-0 flex-1 overflow-y-auto lg:grid lg:grid-cols-[20rem_minmax(0,1fr)] lg:overflow-hidden">
        <div class="space-y-5 border-b border-border p-5 lg:overflow-y-auto lg:border-b-0 lg:border-r">
          <div class="space-y-1.5">
            <Label id="card-type">{{ $t('globals.terms.type') }}</Label>
            <div class="grid grid-cols-3 gap-2" role="group" aria-labelledby="card-type">
              <Button
                v-for="(type, name) in CARD_TYPES"
                :key="name"
                type="button"
                :variant="draft.type === name ? 'secondary' : 'outline'"
                class="h-auto flex-col gap-1 py-2.5 text-xs"
                :class="{ 'ring-1 ring-ring': draft.type === name }"
                :aria-pressed="draft.type === name"
                @click="update({ type: name })"
              >
                <component :is="type.icon" aria-hidden="true" />
                {{ $t(`report.card.${name}`) }}
              </Button>
            </div>
          </div>

          <div v-if="needsGroup(draft.type)" class="space-y-1.5">
            <Label for="card-group">{{ $t('globals.messages.groupBy') }}</Label>
            <Select :model-value="draft.group" @update:model-value="(group) => update({ group })">
              <SelectTrigger id="card-group"><SelectValue /></SelectTrigger>
              <SelectContent>
                <SelectItem v-for="option in groupOptions" :key="option.value" :value="option.value">{{ option.label }}</SelectItem>
              </SelectContent>
            </Select>
          </div>

          <div class="space-y-1.5">
            <Label for="card-metric">{{ $t('globals.terms.metric', limit) }}</Label>
            <Select v-if="limit === 1" :model-value="draft.metrics[0]" @update:model-value="(metric) => update({ metrics: [metric] })">
              <SelectTrigger id="card-metric"><SelectValue /></SelectTrigger>
              <SelectContent>
                <SelectItem v-for="option in metricOptions" :key="option.value" :value="option.value">{{ option.label }}</SelectItem>
              </SelectContent>
            </Select>
            <template v-else>
              <SelectTag :model-value="draft.metrics" :items="metricOptions" :placeholder="$t('report.card.addMetric')" @update:model-value="setMetrics" />
              <p class="text-xs text-muted-foreground">{{ draft.type === 'line' ? $t('report.card.lineHint') : $t('report.card.metricsHint', { count: limit }) }}</p>
            </template>
          </div>

          <div class="space-y-1.5">
            <Label for="card-title">{{ $t('globals.terms.title') }}</Label>
            <Input id="card-title" v-model="draft.title" type="text" maxlength="140" :placeholder="$t('report.card.titlePlaceholder')" />
          </div>

          <div class="flex items-center gap-2">
            <Switch id="card-wide" v-model:checked="draft.wide" />
            <Label for="card-wide" class="font-normal">{{ $t('globals.terms.fullWidth') }}</Label>
          </div>

          <Collapsible :default-open="hasFilters">
            <CollapsibleTrigger as-child>
              <Button type="button" variant="ghost" size="sm" class="group -ml-2">
                <ChevronRight class="transition-transform group-data-[state=open]:rotate-90" aria-hidden="true" />
                {{ $t('globals.terms.filter', 2) }}
              </Button>
            </CollapsibleTrigger>
            <CollapsibleContent class="space-y-4 pt-3">
              <p class="text-xs text-muted-foreground">{{ $t('report.card.filtersHint') }}</p>
              <ReportFilterFields v-model="lists" :filters="FILTERS" />
            </CollapsibleContent>
          </Collapsible>
        </div>
        <div class="min-w-0 bg-muted/30 p-5 lg:overflow-y-auto">
          <ReportWidget :key="draft.type" :card="{ ...draft, filters: ownFilters }" />
        </div>
      </div>
      <DialogFooter class="border-t border-border p-4">
        <Button type="button" variant="outline" @click="emit('close')">{{ $t('globals.messages.cancel') }}</Button>
        <Button type="button" @click="save">{{ isNew ? $t('globals.messages.add') : $t('globals.messages.apply') }}</Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>
</template>

<script setup>
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronRight } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@shared-ui/components/ui/collapsible'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@shared-ui/components/ui/dialog'
import { Input } from '@shared-ui/components/ui/input'
import { Label } from '@shared-ui/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTag, SelectTrigger, SelectValue } from '@shared-ui/components/ui/select'
import { Switch } from '@shared-ui/components/ui/switch'
import ReportFilterFields from './ReportFilterFields.vue'
import ReportWidget from './ReportWidget.vue'
import { CARD_GROUPS, CARD_TYPES, cardMetrics, fitCard, needsGroup } from './cards'
import { useBreakdowns } from './groups'
import { METRICS, metricLabel } from './metrics'

const FILTERS = ['teams', 'agents', 'inboxes', 'channels', 'tags', 'priorities', 'words']

const props = defineProps({
  // The card to edit. The dialog is open while it is set.
  card: { type: Object, default: null },
  isNew: { type: Boolean, default: false }
})
const emit = defineEmits(['close', 'save'])

const { t } = useI18n()
const { breakdownOptions } = useBreakdowns()
const draft = ref(null)
// The card's own filters as lists. Its other filters, such as fixed dates, stay as they are.
const lists = reactive(Object.fromEntries(FILTERS.map((name) => [name, []])))

const limit = computed(() => CARD_TYPES[draft.value.type].limit)
const groupOptions = computed(() => {
  const groups = CARD_GROUPS[draft.value.type]
  const options = breakdownOptions(groups)
  return draft.value.type === 'heatmap' ? options.slice(0, groups.length) : options
})
const metricOptions = computed(() => cardMetrics(draft.value).map((value) => ({ value, label: t(metricLabel(value)) })))
const ownFilters = computed(() => ({
  ...Object.fromEntries(Object.entries(draft.value.filters).filter(([name]) => !FILTERS.includes(name))),
  ...Object.fromEntries(FILTERS.filter((name) => lists[name].length).map((name) => [name, lists[name].join(',')]))
}))
const hasFilters = computed(() => FILTERS.some((name) => lists[name].length))

const update = (changes) => (draft.value = fitCard({ ...draft.value, ...changes }))
// A card needs at least one metric, so removing the last one is ignored. A line in another unit replaces the lines before it.
const setMetrics = (metrics) => {
  if (!metrics.length) return
  if (draft.value.type !== 'line') return update({ metrics })
  const { kind } = METRICS[metrics.at(-1)]
  update({ metrics: metrics.filter((name) => METRICS[name].kind === kind).slice(-limit.value) })
}
const save = () => {
  emit('save', { ...draft.value, title: draft.value.title.trim(), filters: ownFilters.value })
  emit('close')
}

watch(
  () => props.card,
  (card) => {
    // The server leaves out filters that are empty.
    draft.value = card && fitCard({ ...card, filters: card.filters ?? {} })
    for (const name of FILTERS) lists[name] = (card?.filters?.[name] ?? '').split(',').filter(Boolean)
  },
  { immediate: true }
)
</script>
