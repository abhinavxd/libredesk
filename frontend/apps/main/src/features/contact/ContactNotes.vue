<template>
  <div class="w-full space-y-4 relative">
    <!-- Header -->
    <div v-if="showAddButton" class="flex items-center justify-end mb-4">
      <Button
        type="button"
        variant="outline"
        size="xs"
        @click="startAddingNote"
        v-if="!isAddingNote && !isLoading && userStore.can('contact_notes:write')"
        class="gap-1 text-xs [&_svg]:size-3.5"
      >
        <PlusIcon size="18" />
        {{ $t('contact.newNote') }}
      </Button>
    </div>

    <div v-if="isLoading" class="flex items-center justify-center py-4">
      <Spinner :absolute="false" />
    </div>

    <!-- Note input -->
    <div v-if="isAddingNote && userStore.can('contact_notes:write')">
      <form @submit.prevent="addOrUpdateNote">
        <div class="space-y-4">
          <div class="box p-2 h-52 min-h-52">
            <Editor
              v-model:htmlContent="newNote"
              :auto-focus="!isRestored"
              @send="addOrUpdateNote"
              @update:htmlContent="(value) => (newNote = value)"
              :placeholder="t('editor.hint.newLineSend')"
            />
          </div>
          <div class="flex justify-end space-x-3 pt-2">
            <Button type="button" variant="outline" @click="cancelAddNote">
              {{ $t('globals.messages.cancel') }}
            </Button>
            <Button type="submit" :disabled="!canSaveNote" :isLoading="isSaving">
              {{ $t('contact.saveNote') }}
            </Button>
          </div>
        </div>
      </form>
    </div>

    <!-- Notes card list -->
    <div class="space-y-4">
      <Card
        v-for="note in visibleNotes"
        :key="note.id"
        class="overflow-hidden hover:border-border transition-[border-color,box-shadow] duration-200 box hover:shadow-md"
      >
        <!-- Header -->
        <CardHeader class="p-3 pb-2">
          <div class="flex items-center justify-between">
            <div class="flex items-center space-x-2 min-w-0">
              <Avatar class="h-5 w-5">
                <AvatarImage :src="note.avatar_url" />
                <AvatarFallback class="text-[10px]">
                  {{ getInitials(note.first_name, note.last_name) }}
                </AvatarFallback>
              </Avatar>
              <div class="flex items-center gap-1.5 min-w-0 text-xs">
                <span class="font-medium text-foreground truncate">
                  {{ note.first_name }} {{ note.last_name }}
                </span>
                <span class="text-muted-foreground">·</span>
                <span class="text-muted-foreground truncate" :title="formatDate(note.created_at)">
                  {{ relativeDate(note.created_at) }}
                </span>
              </div>
            </div>
            <!-- Allow owner and `Admin` to delete any note -->
            <DropdownMenu
              v-if="
                (userStore.can('contact_notes:delete') && note.user_id === userStore.userID) ||
                userStore.hasAdminRole
              "
            >
              <DropdownMenuTrigger asChild>
                <Button
                  variant="ghost"
                  size="icon"
                  class="rounded-full h-6 w-6 -mr-1"
                >
                  <MoreVerticalIcon class="h-3.5 w-3.5" />
                  <span class="sr-only">{{ $t('globals.terms.openMenu') }}</span>
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" class="w-[180px]">
                <DropdownMenuItem
                  @click="promptDeleteNote(note.id)"
                  class="text-destructive cursor-pointer"
                >
                  <TrashIcon class="mr-2" size="15" />
                  {{
                    $t('contact.deleteNote')
                  }}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </CardHeader>

        <!-- Note content -->
        <CardContent class="px-3 pb-3 pt-0">
          <Letter
            :html="note.note"
            :allowedSchemas="['cid', 'https', 'http', 'mailto']"
            class="whitespace-pre-wrap text-sm native-html"
          />
        </CardContent>
      </Card>
      <!-- Load more notes -->
      <div v-if="notes.length > NOTES_LIMIT && !showAll" class="flex justify-center pt-2">
       <Button variant="ghost" size="sm" @click="showAll = true">
         {{ $t('globals.terms.loadMore') }} ({{ notes.length - NOTES_LIMIT }})
       </Button>
      </div>
    </div>

    <AlertDialog :open="deleteDialogOpen" @update:open="(v) => (deleteDialogOpen = v)">
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{{ $t('globals.messages.areYouAbsolutelySure') }}</AlertDialogTitle>
          <AlertDialogDescription>{{ $t('contact.deleteNoteConfirmation') }}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{{ $t('globals.messages.cancel') }}</AlertDialogCancel>
          <AlertDialogAction variant="destructive" @click="confirmDeleteNote">
            {{ $t('globals.messages.delete') }}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>

    <!-- No notes message -->
    <div v-if="showEmpty" class="text-center text-sm text-muted-foreground py-4">
      {{ $t('contact.notes.empty') }}
    </div>
  </div>
</template>

<script>
const notesCache = new Map()
// Unsaved notes by contact ID, because closing the details drawer or switching chats unmounts the editor.
const noteDrafts = new Map()
</script>

<script setup>
import { ref, watch, computed, onBeforeUnmount, onMounted, onUnmounted } from 'vue'
import { format, formatDistanceToNow } from 'date-fns'
import { Button } from '@shared-ui/components/ui/button'
import { Card, CardHeader, CardContent } from '@shared-ui/components/ui/card'
import { Avatar, AvatarImage, AvatarFallback } from '@shared-ui/components/ui/avatar'
import { Spinner } from '@shared-ui/components/ui/spinner'
import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuItem
} from '@shared-ui/components/ui/dropdown-menu'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle
} from '@shared-ui/components/ui/alert-dialog'
import { PlusIcon, MoreVerticalIcon, TrashIcon } from 'lucide-vue-next'
import Editor from '@main/components/editor/ConversationEditor.vue'
import { hasInlineImage } from '@main/composables/useInlineImageUpload'
import { useI18n } from 'vue-i18n'
import { useEmitter } from '@main/composables/useEmitter'
import { EMITTER_EVENTS, CONTACT_ACTIONS } from '@main/constants/emitterEvents.js'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { getInitials, getTextFromHTML } from '@shared-ui/utils/string'
import { useUserStore } from '@main/stores/user'
import { Letter } from 'vue-letter'
import api from '@main/api'

const props = defineProps({ contactId: Number, showAddButton: { type: Boolean, default: true } })
const emit = defineEmits(['count'])

const { t } = useI18n()
const emitter = useEmitter()
const userStore = useUserStore()

const notes = ref([])
const isAddingNote = ref(false)
// A restored note opens without a click, so it must leave the focus in the reply box.
const isRestored = ref(false)
const newNote = ref('')
const isLoading = ref(false)
const isSaving = ref(false)
const canSaveNote = computed(() =>
  !isSaving.value && (hasInlineImage(newNote.value) || getTextFromHTML(newNote.value).length > 0)
)
const noteToDelete = ref(null)
const deleteDialogOpen = ref(false)
const NOTES_LIMIT = 10
const showAll = ref(false)
const latestFetchId = ref(0)

const fetchNotes = async (contactId = props.contactId, { useCache = true } = {}) => {
  if (!contactId) return
  const fetchId = ++latestFetchId.value

  if (useCache && notesCache.has(contactId)) {
    notes.value = notesCache.get(contactId)
    isLoading.value = false
    return
  }

  try {
    isLoading.value = true
    const { data } = await api.getContactNotes(contactId)
    if (fetchId !== latestFetchId.value) return
    notes.value = data.data
    notesCache.set(contactId, data.data)
  } catch (error) {
    if (fetchId !== latestFetchId.value) return
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    if (fetchId === latestFetchId.value) {
      isLoading.value = false
    }
  }
}

const formatDate = (date) => format(new Date(date), 'PPP p')
const relativeDate = (date) => formatDistanceToNow(new Date(date), { addSuffix: true })

const startAddingNote = () => {
  isRestored.value = false
  isAddingNote.value = true
}

const onPaletteAction = (action) => {
  if (action === CONTACT_ACTIONS.ADD_NOTE && userStore.can('contact_notes:write')) startAddingNote()
}

onMounted(() => emitter.on(EMITTER_EVENTS.CONTACT_ACTION, onPaletteAction))
onUnmounted(() => emitter.off(EMITTER_EVENTS.CONTACT_ACTION, onPaletteAction))

const cancelAddNote = () => {
  isAddingNote.value = false
  newNote.value = ''
}

const addOrUpdateNote = async () => {
  const targetId = props.contactId
  if (!targetId || !canSaveNote.value) return
  isSaving.value = true
  try {
    await api.createContactNote(targetId, { note: newNote.value })
    notesCache.delete(targetId)
    await fetchNotes(props.contactId, { useCache: false })
    cancelAddNote()
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    isSaving.value = false
  }
}

const promptDeleteNote = (noteId) => {
  noteToDelete.value = noteId
  deleteDialogOpen.value = true
}

const confirmDeleteNote = async () => {
  const noteId = noteToDelete.value
  deleteDialogOpen.value = false
  noteToDelete.value = null
  if (noteId !== null) await deleteNote(noteId)
}

const deleteNote = async (noteId) => {
  const targetId = props.contactId
  if (!targetId) return
  try {
    await api.deleteContactNote(targetId, noteId)
  } catch (error) {
    emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
      variant: 'destructive',
      description: handleHTTPError(error).message
    })
  } finally {
    notesCache.delete(targetId)
    await fetchNotes(props.contactId, { useCache: false })
  }
}

const visibleNotes = computed(() => {
  if (showAll.value) return notes.value
  return notes.value.slice(0, NOTES_LIMIT)
})

watch(notes, ({ length }) => emit('count', length))

const showEmpty = computed(() => notes.value.length === 0 && !isAddingNote.value && !isLoading.value)

watch(() => props.contactId, (newId) => {
  latestFetchId.value++
  showAll.value = false
  cancelAddNote()
  if (!newId) {
    notes.value = []
    isLoading.value = false
    return
  }
  if (!notesCache.has(newId)) notes.value = []
  fetchNotes(newId)
}, { immediate: true })

if (noteDrafts.has(props.contactId)) {
  newNote.value = noteDrafts.get(props.contactId)
  noteDrafts.delete(props.contactId)
  isRestored.value = true
  isAddingNote.value = true
}
onBeforeUnmount(() => {
  if (canSaveNote.value) noteDrafts.set(props.contactId, newNote.value)
})
</script>
