<template>
  <slot />
  <ConversationSheet v-model:open="isOpen" :request="request" :label="label" :personal="personal" />
</template>

<script setup>
import { provide, ref } from 'vue'
import { DRILLDOWN_KEY } from './drilldown'
import ConversationSheet from './ConversationSheet.vue'

const props = defineProps({
  // The filters that every list inside starts with.
  params: { type: Object, default: () => ({}) },
  // Lists the signed-in agent's own conversations.
  personal: { type: Boolean, default: false }
})

const isOpen = ref(false)
const request = ref(null)
const label = ref('')

provide(DRILLDOWN_KEY, (params, period = '') => {
  // The export link would write a missing filter as the text undefined.
  request.value = Object.fromEntries(Object.entries({ ...props.params, ...params }).filter(([, value]) => value !== undefined))
  label.value = period
  isOpen.value = true
})
</script>
