<template>
  <Collapsible v-model:open="isOpen" class="w-full">
    <CollapsibleTrigger as-child>
      <Button type="button" variant="ghost" size="sm" class="-ml-2 text-muted-foreground">
        <ChevronRight class="transition-transform" :class="{ 'rotate-90': isOpen }" aria-hidden="true" />
        {{ $t('report.ask.sources', { count: sources.length }, sources.length) }}
      </Button>
    </CollapsibleTrigger>
    <CollapsibleContent>
      <ul class="mt-1 divide-y divide-border rounded-lg border border-border">
        <li v-for="(source, i) in sources" :key="i" class="space-y-3 p-3">
          <div class="flex items-start justify-between gap-3">
            <div class="min-w-0 text-sm">
              <p>{{ sourceText(source) }}</p>
              <p v-if="source.filters" class="text-xs text-muted-foreground">
                <FilterText :filters="source.filters" :dates="source.tool !== 'get_live_desk'" />
              </p>
            </div>
            <Button
              v-if="PAGES[source.tool]"
              :as="RouterLink"
              :to="{ name: PAGES[source.tool], query: source.filters }"
              target="_blank"
              variant="outline"
              size="sm"
            >
              {{ $t('globals.terms.open') }}
            </Button>
            <Button
              v-else-if="source.metrics"
              type="button"
              variant="outline"
              size="sm"
              :aria-expanded="shown === i"
              @click="shown = shown === i ? null : i"
            >
              {{ shown === i ? $t('globals.messages.close') : $t('report.ask.check') }}
            </Button>
          </div>
          <template v-if="shown === i">
            <ConversationList v-if="source.tool === 'list_conversations'" :request="listRequest(source)" :page-size="10" />
            <ReportWidget v-else :card="sourceCard(source)" standalone />
          </template>
        </li>
      </ul>
    </CollapsibleContent>
  </Collapsible>
</template>

<script setup>
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { ChevronRight } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@shared-ui/components/ui/collapsible'
import { useReportFiltersStore } from '@main/stores/reportFilters'
import ConversationList from './ConversationList.vue'
import FilterText from './FilterText.vue'
import ReportWidget from './ReportWidget.vue'
import { sourceCard, useSourceText } from './ask'

const PAGES = { get_live_desk: 'reports-live', get_help_center: 'reports-help-center' }

defineProps({
  sources: { type: Array, required: true }
})

const { t } = useI18n()
const store = useReportFiltersStore()
const sourceText = useSourceText(t)
const isOpen = ref(false)
const shown = ref(null)

const listRequest = ({ metrics, group, group_id, filters }) => ({
  ...store.paramsFor(filters ?? {}),
  metrics: metrics[0],
  ...(group && { group, group_id })
})
</script>
