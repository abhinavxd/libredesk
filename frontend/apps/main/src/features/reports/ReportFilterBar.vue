<template>
  <div class="space-y-2">
    <div class="flex flex-wrap items-center gap-2">
      <ReportDateRange v-if="dates" />

      <Popover v-if="filters.length">
        <PopoverTrigger as-child>
          <Button type="button" variant="outline">
            <ListFilter aria-hidden="true" />
            {{ $t('globals.terms.filter', 2) }}
            <Badge v-if="activeCount" variant="secondary">{{ activeCount }}</Badge>
          </Button>
        </PopoverTrigger>
        <PopoverContent align="start" class="max-h-[var(--radix-popover-content-available-height)] w-80 max-w-[calc(100vw-2rem)] space-y-4 overflow-y-auto">
          <ReportFilterFields v-model="store.state" :filters="filters" />
        </PopoverContent>
      </Popover>
      <Button v-if="activeCount" type="button" variant="ghost" @click="store.clearLists">
        {{ $t('globals.messages.clearFilters') }}
      </Button>

      <Select v-if="statistics" v-model="state.statistic">
        <SelectTrigger class="w-auto gap-2" :aria-label="$t('report.statisticLabel')">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem v-for="statistic in STATISTICS" :key="statistic" :value="statistic">
            {{ $t(`report.statistic.${statistic}`) }}
          </SelectItem>
        </SelectContent>
      </Select>

      <div v-if="businessHours" class="flex h-9 items-center gap-2 px-1">
        <Switch id="report-business-hours" v-model:checked="state.businessHours" />
        <Label for="report-business-hours" class="font-normal">{{ $t('report.businessHoursOnly') }}</Label>
        <HelpTooltip :text="$t('report.businessHoursOnlyHint')" :label="$t('report.businessHoursOnly')" />
      </div>

      <div v-if="$slots.default" class="ml-auto flex flex-wrap items-center gap-2"><slot /></div>
    </div>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { ListFilter } from 'lucide-vue-next'
import { Badge } from '@shared-ui/components/ui/badge'
import { Button } from '@shared-ui/components/ui/button'
import { Label } from '@shared-ui/components/ui/label'
import { Popover, PopoverContent, PopoverTrigger } from '@shared-ui/components/ui/popover'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@shared-ui/components/ui/select'
import { Switch } from '@shared-ui/components/ui/switch'
import HelpTooltip from '@main/components/HelpTooltip.vue'
import { STATISTICS, useReportFiltersStore } from '@main/stores/reportFilters'
import ReportDateRange from './ReportDateRange.vue'
import ReportFilterFields from './ReportFilterFields.vue'

const props = defineProps({
  filters: { type: Array, required: true },
  dates: { type: Boolean, default: true },
  statistics: { type: Boolean, default: false },
  businessHours: { type: Boolean, default: false }
})

const store = useReportFiltersStore()
const { state } = store

const activeCount = computed(() => props.filters.filter((name) => state[name].length).length)
</script>
