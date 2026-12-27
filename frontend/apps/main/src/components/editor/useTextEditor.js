import { ref, watch, onUnmounted } from 'vue'
import { useEditor } from '@tiptap/vue-3'
import { hasPendingInlineUpload, useInlineImageUpload } from '@main/composables/useInlineImageUpload'
import { hasCommandModifier, isMac } from '@shared-ui/utils/keyboard'

// Skip the editor keymap without cancelling native text input or the global shortcut.
function bypassEditorKeymap(view, event) {
  if (event.key === '/' && hasCommandModifier(event)) return true
  if (!isMac || !event.altKey || event.ctrlKey || event.metaKey) return false
  return event.key === 'Dead' || event.key.length === 1
}

export function useTextEditor({
  extensions,
  htmlContent,
  textContent,
  autoFocus = true,
  editable = true,
  insertContent = () => '',
  isInlineEnabled = () => false,
  linkedModel = 'messages',
  getSuggestions = null,
  enableMentions = () => false,
  getConversationSuggestions = null,
  conversationReferencesEnabled = () => false,
  handleKeyDown,
  onUpdate = () => {},
  onBlur = () => {},
  onOtherFiles = () => {}
}) {
  const isInternalUpdate = ref(false)

  const { handlePaste, handleDrop, insertImages } = useInlineImageUpload({
    getEditor: () => editor.value,
    isInlineEnabled,
    linkedModel,
    onOtherFiles
  })

  const extractMentions = () => {
    if (!editor.value) return []
    const mentions = []
    const json = editor.value.getJSON()

    const traverse = (node) => {
      if (node.type === 'mention' && node.attrs) {
        mentions.push({ id: node.attrs.id, type: node.attrs.type })
      }
      if (node.content) node.content.forEach(traverse)
    }

    if (json.content) json.content.forEach(traverse)
    return mentions
  }

  const editor = useEditor({
    extensions,
    autofocus: autoFocus,
    editable,
    content: htmlContent.value,
    editorProps: {
      attributes: { class: 'outline-none' },
      getSuggestions,
      enableMentions,
      getConversationSuggestions,
      conversationReferencesEnabled,
      handlePaste,
      handleDrop,
      handleDOMEvents: { keydown: bypassEditorKeymap },
      handleKeyDown
    },
    onCreate: ({ editor }) => {
      textContent.value = editor.getText()
      // A new editor drops unfinished image uploads, and a leftover marker would keep Send disabled.
      if (hasPendingInlineUpload(htmlContent.value)) htmlContent.value = editor.getHTML()
    },
    onUpdate: ({ editor }) => {
      isInternalUpdate.value = true
      htmlContent.value = editor.getHTML()
      textContent.value = editor.getText()
      isInternalUpdate.value = false
      onUpdate()
    },
    onBlur
  })

  watch(
    htmlContent,
    (newContent) => {
      if (isInternalUpdate.value || !editor.value) return
      const current = editor.value.getHTML()
      if (newContent === current) return
      // Restoring a failed reply must keep the pending image nodes and their in-memory upload IDs.
      if (hasPendingInlineUpload(current) && newContent?.endsWith(current)) {
        editor.value.commands.insertContentAt(0, newContent.slice(0, -current.length), { updateSelection: false })
        return
      }
      editor.value.commands.setContent(newContent || '', false)
      textContent.value = editor.value.getText()
    },
    { immediate: true }
  )

  watch(insertContent, (val) => {
    if (val) editor.value?.commands.insertContent(val)
  })

  onUnmounted(() => {
    editor.value?.destroy()
  })

  const focus = (position) => {
    editor.value?.commands.focus(position)
  }

  // Tiptap's focus command waits a frame, so it can take focus from a field opened in between.
  const focusNow = () => editor.value?.view.focus()

  // Adding the history plugin again starts it empty.
  const clearHistory = () => {
    const history = editor.value?.state.plugins.find((plugin) => plugin.key === 'history$')
    if (!history) return
    editor.value.unregisterPlugin('history')
    editor.value.registerPlugin(history)
  }

  return { editor, insertImages, extractMentions, focus, focusNow, clearHistory }
}
