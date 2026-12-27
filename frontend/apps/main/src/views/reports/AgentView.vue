<template>
  <AgentReport :key="id" :agent-id="id">
    <template #toolbar>
      <div class="w-60">
        <SelectAgentCombobox :model-value="id" exclude-ai-assistants include-disabled @update:model-value="openAgent" />
      </div>
    </template>
  </AgentReport>
</template>

<script setup>
import { useRouter } from 'vue-router'
import SelectAgentCombobox from '@main/components/combobox/SelectAgentCombobox.vue'
import AgentReport from '@main/features/reports/AgentReport.vue'

const props = defineProps({
  id: { type: String, required: true }
})

const router = useRouter()

const openAgent = (id) => {
  if (id && String(id) !== props.id) router.push({ name: 'reports-agent', params: { id } })
}
</script>
