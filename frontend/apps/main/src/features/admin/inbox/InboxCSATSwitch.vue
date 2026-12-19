<template>
  <SwitchField
    :title="$t('admin.inbox.csatSurveys')"
    :description="$t('admin.inbox.csatSurveys.description_1')"
    :checked="checked"
    @update:checked="$emit('update:checked', $event)"
  >
    <template #title-action>
      <Tooltip>
        <TooltipTrigger as-child>
          <Button
            type="button"
            variant="ghost"
            size="icon"
            class="size-7 text-muted-foreground"
            :aria-label="$t('admin.inbox.csatSurveys.help')"
          >
            <Lightbulb aria-hidden="true" />
          </Button>
        </TooltipTrigger>
        <TooltipContent class="space-y-2">
          <p>{{ $t('admin.inbox.csatSurveys.description_2') }}</p>
          <p>{{ $t('admin.inbox.csatSurveys.description_3') }}</p>
        </TooltipContent>
      </Tooltip>
    </template>
  </SwitchField>
</template>

<script setup>
import { Button } from '@shared-ui/components/ui/button'
import { Tooltip, TooltipContent, TooltipTrigger } from '@shared-ui/components/ui/tooltip'
import SwitchField from '@shared-ui/components/SwitchField.vue'
import { Lightbulb } from 'lucide-vue-next'

defineProps({ checked: { type: Boolean, default: false } })
defineEmits(['update:checked'])
</script>
