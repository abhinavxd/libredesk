import { hasPendingInlineUpload, removePendingInlineUploads } from '@main/composables/useInlineImageUpload'
import { computed, onScopeDispose, ref, watch } from 'vue'
import { useDebounceFn, useEventListener } from '@vueuse/core'
import { useFileUpload } from '@main/composables/useFileUpload'
import { useConversationStore } from '@main/stores/conversation'
import { useHeldReplyStore } from '@main/stores/heldReply'
import { MACRO_CONTEXT } from '@main/constants/conversation'
import { getTextFromHTML } from '@shared-ui/utils/string.js'
import api from '@main/api'

const hasKeys = (obj, keys) => Boolean(obj) && keys.every(key => key in obj)

const validateMacroActions = (actions) => {
  if (!Array.isArray(actions)) return []
  return actions.filter(action =>
    hasKeys(action, ['type', 'value', 'display_value']) &&
    Array.isArray(action.value) &&
    Array.isArray(action.display_value)
  )
}

const validateAttachments = (attachments) => {
  if (!Array.isArray(attachments)) return []
  return attachments.filter(attachment =>
    hasKeys(attachment, ['id', 'size', 'uuid', 'filename', 'content_type'])
  )
}

const isDraftEmpty = (draft) => {
  const content = draft?.content || ''
  const hasText = getTextFromHTML(content).length > 0
  const hasInlineImage = /<img\b/i.test(content)
  const hasAttachments = draft?.meta?.attachments?.length > 0
  const hasMacroActions = draft?.meta?.macro_actions?.length > 0
  return !hasText && !hasInlineImage && !hasAttachments && !hasMacroActions
}

export const draftKey = (uuid, type) => `${uuid}::${type}`

const metaSignature = (meta) =>
  JSON.stringify({
    macro_id: meta?.macro_id || 0,
    macro_actions: meta?.macro_actions || [],
    attachments: (meta?.attachments || []).map(a => a.uuid)
  })

const sameDraft = (a, b) => {
  if (isDraftEmpty(a) && isDraftEmpty(b)) return true
  return (a?.content || '') === (b?.content || '') && metaSignature(a?.meta) === metaSignature(b?.meta)
}

export function useDraftManager (conversationUUID, messageType) {
  const conversationStore = useConversationStore()
  const heldReplyStore = useHeldReplyStore()
  const htmlContent = ref('')
  const textContent = ref('')
  const isLoading = ref(false)
  const mediaFiles = ref([])
  const { uploadFiles, handleFileDelete } = useFileUpload({ mediaFiles, linkedModel: 'messages' })
  const loadedMacroActions = ref([])
  const loadedMacroID = ref(0)

  // Live-key guard: the editor is transiently empty during open/switch and must not clobber a stored draft.
  const loadedDraft = ref(null)
  const loadedKey = computed(() => {
    const draft = loadedDraft.value
    return draft ? draftKey(draft.uuid, draft.type) : null
  })
  const currentKey = () => draftKey(conversationUUID.value, messageType.value)

  const buildDraft = () => {
    const meta = {}
    const macro = conversationStore.getMacro(MACRO_CONTEXT.REPLY)
    const macroActions = macro?.actions || []
    if (macro?.id > 0) meta.macro_id = macro.id
    if (macroActions.length > 0) meta.macro_actions = macroActions
    if (mediaFiles.value.length > 0) {
      meta.attachments = mediaFiles.value.map(file => ({
        id: file.id,
        url: file.url,
        size: file.size,
        uuid: file.uuid,
        filename: file.filename,
        content_type: file.content_type,
        disposition: file.disposition
      }))
    }
    return { content: htmlContent.value, meta }
  }

  const applyDraft = (draft) => {
    // The editor drops unfinished image uploads on load, and a leftover marker would keep Send disabled.
    htmlContent.value = removePendingInlineUploads(draft?.content)
    textContent.value = getTextFromHTML(htmlContent.value)
    mediaFiles.value = validateAttachments(draft?.meta?.attachments)
    loadedMacroActions.value = validateMacroActions(draft?.meta?.macro_actions)
    loadedMacroID.value = Number(draft?.meta?.macro_id) > 0 ? Number(draft.meta.macro_id) : 0
  }

  // A held reply stays in the store while the editor is empty, ready for undo or a failed send.
  const isHeld = (uuid, type) => type === 'reply' && heldReplyStore.isHeld(uuid)
  const applyStoredDraft = (uuid, type) =>
    applyDraft(isHeld(uuid, type) ? null : conversationStore.getDraft(uuid, type))

  let switchCount = 0
  const load = async (uuid, type) => {
    const startedAt = switchCount
    isLoading.value = true
    loadedDraft.value = null
    // Prefetch may still be in flight on a fresh page load; reading the store now would apply an empty draft.
    const before = htmlContent.value
    await conversationStore.draftsReady
    // The editor may already hold text for the draft that is open now, which has its own load queued.
    if (startedAt !== switchCount) return
    // If the user typed while drafts were still loading, keep their input instead of clobbering it.
    if (htmlContent.value === before) {
      applyStoredDraft(uuid, type)
    }
    loadedDraft.value = { uuid, type }
    isLoading.value = false
  }

  // Update the store synchronously; server sync runs in the background, never awaited.
  const clearDraft = (uuid, type) => {
    conversationStore.removeDraft(uuid, type)
    conversationStore.queueDraftSync(() => api.deleteDraft(uuid, type).catch(() => {}))
  }

  const save = (uuid, type, draft = buildDraft()) => {
    if (isHeld(uuid, type)) return
    if (sameDraft(draft, conversationStore.getDraft(uuid, type))) return
    if (isDraftEmpty(draft)) {
      clearDraft(uuid, type)
    } else {
      conversationStore.setDraft(uuid, type, draft)
      conversationStore.queueDraftSync(() => api.saveDraft(uuid, type, draft).catch(() => {}))
    }
  }

  // Replaces the text of a draft that is not open in the editor.
  const saveContent = (uuid, type, content) =>
    save(uuid, type, { content, meta: { ...conversationStore.getDraft(uuid, type)?.meta } })

  onScopeDispose(() => {
    // A channel switch can change the route before the previous editor unmounts.
    const loaded = loadedDraft.value
    if (loaded) save(loaded.uuid, loaded.type)
    loadedDraft.value = null
  })

  // Keep pending files with their draft even when navigation remounts the composer.
  const sessions = conversationStore.draftSessions
  const uploadingFiles = computed(() => sessions.get(currentKey())?.pending || [])
  const getSession = (key) => {
    if (!sessions.has(key)) sessions.set(key, { pending: [] })
    return sessions.get(key)
  }

  watch(loadedKey, (key, _, onCleanup) => {
    if (!key) return
    const target = getSession(key)
    const editor = {
      read: buildDraft,
      append: (file) => mediaFiles.value.push(file),
      update: (draft) => {
        htmlContent.value = draft.content
        textContent.value = getTextFromHTML(draft.content)
        mediaFiles.value = [...draft.meta.attachments]
      }
    }
    target.editor = editor
    onCleanup(() => {
      if (target.editor?.read !== buildDraft) return
      target.editor = null
      if (!target.pending.length) sessions.delete(key)
    })
  }, { flush: 'sync' })

  const uploadAttachments = async (files) => {
    const uuid = conversationUUID.value
    const type = messageType.value
    const key = draftKey(uuid, type)
    const target = getSession(key)
    await uploadFiles(files, async (file) => {
      await conversationStore.draftsReady
      if (target.editor) {
        target.editor.append(file)
        return
      }
      const draft = conversationStore.getDraft(uuid, type) || { content: '', meta: {} }
      const attachments = [...(draft.meta?.attachments || []), file]
      save(uuid, type, { ...draft, meta: { ...draft.meta, attachments } })
    }, target.pending)
    if (!target.editor && !target.pending.length) sessions.delete(key)
  }

  const saveDraft = () => {
    if (loadedKey.value === currentKey()) save(conversationUUID.value, messageType.value)
  }

  const debouncedSave = useDebounceFn(saveDraft, 500)

  // A send can finish after the agent has started a new draft or changed conversations.
  const finishSend = (uuid, type, { sentIDs, success, macroID = 0, restoreContent = '', restored = false }) => {
    const editor = sessions.get(draftKey(uuid, type))?.editor
    const current = editor?.read() || conversationStore.getDraft(uuid, type)
    const meta = { ...current?.meta }
    meta.attachments = (meta.attachments || []).filter(file => !sentIDs.has(file.id))
    // Keep a macro the agent picked while the send was in flight.
    if (success && (meta.macro_id || 0) === macroID) {
      delete meta.macro_id
      delete meta.macro_actions
      if (editor) conversationStore.resetMacro(MACRO_CONTEXT.REPLY)
    }
    // Undo may have restored the failed reply. Recover it again if the editor was cleared.
    let content = current?.content || ''
    if (restoreContent && content !== restoreContent) {
      if (isDraftEmpty({ content }) && !hasPendingInlineUpload(content)) content = restoreContent
      else if (!restored) content = restoreContent + content
    }
    const draft = { content, meta }
    editor?.update(draft)
    if (success && isDraftEmpty(draft)) {
      clearDraft(uuid, type)
      return
    }
    save(uuid, type, draft)
  }

  const watchSources = [
    mediaFiles,
    htmlContent,
    textContent,
    () => conversationStore.macros[MACRO_CONTEXT.REPLY]
  ]

  watch(
    watchSources,
    () => {
      if (!isLoading.value && loadedKey.value === currentKey()) debouncedSave()
    },
    { deep: true }
  )

  // Runs when a hold starts or ends in the open draft. Switching drafts goes through load.
  watch(
    [currentKey, () => isHeld(conversationUUID.value, messageType.value)],
    ([key], [prevKey]) => {
      if (key === prevKey && loadedKey.value === key) {
        applyStoredDraft(conversationUUID.value, messageType.value)
      }
    }
  )

  // Serialize switches: a rapid A->B->A must not interleave save and load.
  let chain = Promise.resolve()
  watch(
    [conversationUUID, messageType],
    ([uuid, type], oldVals) => {
      const [prevUuid, prevType] = oldVals || []
      switchCount++
      chain = chain.then(async () => {
        if (prevUuid && loadedKey.value === draftKey(prevUuid, prevType)) save(prevUuid, prevType)
        if (uuid) await load(uuid, type)
        else {
          loadedDraft.value = null
          applyDraft(null)
        }
      }).catch(() => {})
    },
    { immediate: true }
  )

  useEventListener(document, 'visibilitychange', () => {
    if (document.visibilityState === 'hidden' && conversationUUID.value && loadedKey.value === currentKey()) {
      save(conversationUUID.value, messageType.value)
    }
  })

  return {
    htmlContent,
    textContent,
    isLoading,
    loadedKey,
    saveDraft,
    saveContent,
    clearDraft,
    finishSend,
    mediaFiles,
    uploadingFiles,
    uploadAttachments,
    handleFileDelete,
    loadedMacroActions,
    loadedMacroID
  }
}
