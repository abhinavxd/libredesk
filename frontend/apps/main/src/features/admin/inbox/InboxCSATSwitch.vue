<template>
  <SwitchField
    :title="$t('admin.inbox.csatSurveys')"
    :description="$t('admin.inbox.csatSurveys.description_1')"
    :checked="checked"
    @update:checked="$emit('update:checked', $event)"
  >
    <template #title-action>
      <HelpPopover :label="$t('admin.inbox.csatSurveys.help')">
        <template #icon>
          <Lightbulb aria-hidden="true" />
        </template>
        <div class="space-y-2 text-xs leading-relaxed">
          <p>{{ $t('admin.inbox.csatSurveys.description_2') }}</p>
          <p>{{ $t('admin.inbox.csatSurveys.description_3') }}</p>
        </div>
      </HelpPopover>
    </template>
  </SwitchField>
</template>

<script setup>
import HelpPopover from '@main/components/HelpPopover.vue'
import SwitchField from '@shared-ui/components/SwitchField.vue'
import { Lightbulb } from 'lucide-vue-next'

defineProps({ checked: { type: Boolean, default: false } })
defineEmits(['update:checked'])
</script>
