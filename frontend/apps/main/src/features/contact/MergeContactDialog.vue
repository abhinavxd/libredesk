<template>
  <Dialog :open="open" @update:open="onOpenChange">
    <DialogContent class="sm:max-w-lg">
      <DialogHeader>
        <DialogTitle>{{ t('contact.merge.title') }}</DialogTitle>
        <DialogDescription>
          {{ t('contact.merge.description', { name: contactName(contact) }) }}
        </DialogDescription>
      </DialogHeader>

      <div class="space-y-2">
        <Input
          v-model="query"
          :placeholder="t('contact.merge.search')"
          autocomplete="off"
          @input="handleSearchContacts"
          @keydown="handleSearchKeydown"
        />
        <ul
          v-if="searchResults.length"
          class="border border-border rounded-md max-h-60 overflow-y-auto divide-y divide-border"
        >
          <li
            v-for="(result, index) in searchResults"
            :key="result.id"
            class="px-3 py-2 cursor-pointer text-sm"
            :class="{ 'bg-muted': index === highlightedIndex }"
            @click="selectContact(result)"
          >
            <div class="font-medium">{{ contactName(result) }}</div>
            <div class="text-xs text-muted-foreground">
              {{ [result.email, result.phone_number].filter(Boolean).join(' · ') }}
            </div>
          </li>
        </ul>
        <p
          v-else-if="query.trim().length >= 3 && searched && !selected"
          class="text-xs text-muted-foreground"
        >
          {{ t('contact.merge.noResults') }}
        </p>

        <div v-if="selected" class="border border-border rounded-md px-3 py-2 text-sm bg-muted">
          <div class="font-medium">{{ contactName(selected) }}</div>
          <div class="text-xs text-muted-foreground">
            {{ [selected.email, selected.phone_number].filter(Boolean).join(' · ') }}
          </div>
        </div>
      </div>

      <DialogFooter>
        <Button variant="ghost" @click="onOpenChange(false)">
          {{ t('globals.messages.cancel') }}
        </Button>
        <Button variant="destructive" :disabled="!selected" :isLoading="isMerging" @click="merge">
          {{ t('contact.merge.confirm') }}
        </Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>
</template>

<script setup>
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle
} from '@shared-ui/components/ui/dialog'
import { Button } from '@shared-ui/components/ui/button'
import { Input } from '@shared-ui/components/ui/input'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '@/composables/useEmitter'
import { EMITTER_EVENTS } from '@/constants/emitterEvents'
import { useContactSearch } from '@/features/conversation/useContactSearch.js'
import api from '@/api'

const props = defineProps({
  open: { type: Boolean, default: false },
  contact: { type: Object, required: true }
})
const emit = defineEmits(['update:open', 'merged'])

const { t } = useI18n()
const emitter = useEmitter()
const query = ref('')
const selected = ref(null)
const searched = ref(false)
const isMerging = ref(false)

const contactName = (c) =>
  c ? [c.first_name, c.last_name].filter(Boolean).join(' ') || c.email || `#${c.id}` : ''

const {
  searchResults,
  highlightedIndex,
  handleSearchContacts: search,
  handleSearchKeydown,
  selectContact,
  clearSearchResults
} = useContactSearch({
  getQuery: () => query.value,
  filterResults: (c) => c.id !== props.contact.id,
  onSelect: (c) => {
    selected.value = c
    query.value = contactName(c)
  }
})

const handleSearchContacts = () => {
  selected.value = null
  searched.value = true
  search()
}

const reset = () => {
  query.value = ''
  selected.value = null
  searched.value = false
  clearSearchResults()
}

const onOpenChange = (value) => {
  if (!value) reset()
  emit('update:open', value)
}

const merge = async () => {
  if (!selected.value) return
  isMerging.value = true
  try {
    const resp = await api.mergeContact(props.contact.id, { merge_contact_id: selected.value.id })
    const { merged } = resp.data.data
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      description: t('contact.merge.success', { conversations: merged.conversations })
    })
    emit('merged', resp.data.data.contact)
    onOpenChange(false)
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isMerging.value = false
  }
}
</script>
