<template>
  <div class="text-center">
    <div class="text-muted-foreground text-sm">
      {{ text }}
      <Tooltip>
        <TooltipTrigger>
          <span class="text-xs ml-1">{{ format(message.updated_at, 'p') }}</span>
        </TooltipTrigger>
        <TooltipContent>
          <p>
            {{ format(message.updated_at, 'PPp') }}
          </p>
        </TooltipContent>
      </Tooltip>
    </div>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { format } from 'date-fns'
import { Tooltip, TooltipContent, TooltipTrigger } from '@shared-ui/components/ui/tooltip'
import { activityMessageText } from '@main/utils/activity-message'

const props = defineProps({
  message: Object
})

const { t } = useI18n()
const text = computed(() => activityMessageText(props.message, t))
</script>
