<template>
  <div
    class="editor-wrapper flex flex-col h-full overflow-y-auto"
    :class="{ 'pointer-events-none': disabled }"
  >
    <BubbleMenu
      v-if="editor"
      :editor="editor"
      :tippy-options="{ duration: 100, maxWidth: 'none' }"
      :should-show="shouldShowBubble"
      class="bg-background p-1 box will-change-transform"
    >
      <EditorToolbar
        :editor="editor"
        :draftKey="draftKey"
        show-ai
        @open-link="linkDialog?.open()"
        @ai-generation-change="emit('aiGenerationChange', $event)"
      />
    </BubbleMenu>
    <EditorContent :editor="editor" class="native-html" />

    <EditorLinkDialog ref="linkDialog" :editor="editor" :allow-button="false" />
  </div>
</template>

<script setup>
import { ref, watch } from 'vue'
import { EditorContent, BubbleMenu } from '@tiptap/vue-3'
import { useTypingIndicator } from '@shared-ui/composables'
import { hasCommandModifier, shortcutKey, shouldIgnoreShortcut } from '@shared-ui/utils/keyboard'
import { useConversationStore } from '@main/stores/conversation'
import EditorToolbar from './EditorToolbar.vue'
import EditorLinkDialog from './EditorLinkDialog.vue'
import { buildConversationExtensions } from './editorExtensions'
import { useTextEditor } from './useTextEditor'

const textContent = defineModel('textContent', { default: '' })
const htmlContent = defineModel('htmlContent', { default: '' })

const props = defineProps({
  placeholder: String,
  insertContent: String,
  messageType: String,
  draftKey: { type: String, default: null },
  onSend: Function,
  onToggleMessageType: Function,
  autoFocus: { type: Boolean, default: true },
  disabled: { type: Boolean, default: false },
  enableMentions: { type: Boolean, default: false },
  getSuggestions: { type: Function, default: null },
  enableConversationReferences: { type: Boolean, default: false },
  getConversationSuggestions: { type: Function, default: null },
  enableInlineImages: { type: Boolean, default: false },
  linkedModel: { type: String, default: 'messages' }
})

const emit = defineEmits(['aiGenerationChange', 'filesDropped'])

const linkDialog = ref(null)

// Suppress the formatting bubble when an image node is selected so it
// doesn't fight with the image's own size/remove toolbar.
const shouldShowBubble = ({ editor: e, state }) => {
  const { selection } = state
  if (selection.node?.type?.name === 'image') return false
  if (!e.view.hasFocus()) return false
  // Keep the menu open while editing a table so its row/column controls stay reachable with a collapsed cursor.
  if (e.isActive('table')) return true
  if (selection.empty) return false
  return true
}

const conversationStore = useConversationStore()
// Only the reply box sets a message type, so macros and new conversations never show as typing.
const sendTyping = (...args) => {
  if (props.messageType) conversationStore.sendTyping(...args)
}
const { startTyping, stopTyping } = useTypingIndicator(sendTyping, {
  get isPrivateMessage() {
    return props.messageType === 'private_note'
  }
})

// Consume repeats of a bound shortcut so holding the key cannot send again or switch reply type.
function handleKeyDown(view, event) {
  if (shouldIgnoreShortcut(event) || event.shiftKey || event.altKey) return false
  if (props.onSend && event.ctrlKey && event.key === 'Enter') {
    if (!event.repeat) {
      props.onSend()
      stopTyping()
    }
    return true
  }
  if (props.onToggleMessageType && hasCommandModifier(event) && shortcutKey(event) === 'p') {
    if (!event.repeat) props.onToggleMessageType()
    return true
  }
  return false
}

const { editor, extractMentions, focus, focusNow, clearHistory } = useTextEditor({
  extensions: buildConversationExtensions({ getPlaceholder: () => props.placeholder }),
  htmlContent,
  textContent,
  autoFocus: props.autoFocus,
  editable: !props.disabled,
  insertContent: () => props.insertContent,
  isInlineEnabled: () => props.enableInlineImages,
  linkedModel: props.linkedModel,
  getSuggestions: props.getSuggestions,
  enableMentions: () => props.enableMentions,
  getConversationSuggestions: props.getConversationSuggestions,
  conversationReferencesEnabled: () => props.enableConversationReferences,
  handleKeyDown,
  onUpdate: startTyping,
  onBlur: stopTyping,
  onOtherFiles: (files) => emit('filesDropped', files)
})

// Pointer-events alone still lets an already-focused editor take keystrokes.
watch(
  () => props.disabled,
  (disabled) => editor.value?.setEditable(!disabled, false)
)

// Undo must not bring back text from the previous conversation or message type.
watch(() => props.draftKey, clearHistory, { flush: 'post' })

const getHTML = () => editor.value?.getHTML()
defineExpose({ focus, focusNow, extractMentions, getHTML })
</script>

<style lang="scss" src="./editorStyles.scss"></style>
