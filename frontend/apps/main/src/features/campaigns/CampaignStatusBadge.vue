<template>
  <Badge :variant="variant" :data-status="status" data-testid="campaign-status">
    {{ $t(`campaign.status.${status}`) }}
  </Badge>
</template>

<script setup>
import { computed } from 'vue'
import { Badge } from '@shared-ui/components/ui/badge'

const props = defineProps({ status: { type: String, required: true } })

const variant = computed(() => {
  switch (props.status) {
    case 'running':
      return 'default'
    case 'cancelled':
      return 'destructive'
    case 'paused':
    case 'scheduled':
      return 'outline'
    default:
      return 'secondary'
  }
})
</script>
