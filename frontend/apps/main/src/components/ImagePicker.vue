<script setup>
import { computed, inject, nextTick, onBeforeUnmount, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import VuePictureCropper, { cropper } from 'vue-picture-cropper'
import { ImageOff, Loader2, Upload } from 'lucide-vue-next'
import { Button } from '@shared-ui/components/ui/button'
import { Input } from '@shared-ui/components/ui/input'
import { Label } from '@shared-ui/components/ui/label'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger
} from '@shared-ui/components/ui/dialog'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@shared-ui/components/ui/tabs'
import { LOADING_OVERLAY_INJECTION_KEY } from '@main/components/layout/loadingOverlay'
import { useFileUpload } from '@main/composables/useFileUpload'
import { isImageURL, imageAccept, isImageFile } from '@main/utils/image'
import { handleHTTPError } from '@shared-ui/utils/http'

defineOptions({ inheritAttrs: false })
const props = defineProps({
  modelValue: { type: String, default: '' },
  linkedModel: { type: String, required: true },
  label: { type: String, required: true },
  disabled: { type: Boolean, default: false },
  crop: { type: Boolean, default: false },
  aspectRatio: { type: Number, default: undefined }
})
const emit = defineEmits(['update:modelValue'])
const { t } = useI18n()
const overlayLoading = inject(LOADING_OVERLAY_INJECTION_KEY, ref(false))
const disabled = computed(() => props.disabled || overlayLoading.value)
const id = useId()
const open = ref(false)
const tab = ref('upload')
const draftURL = ref('')
const error = ref('')
const uploading = ref(false)
const dragging = ref(false)
const brokenPreview = ref(false)
const previewLoaded = ref(false)
const fileInput = ref(null)
const uploadButton = ref(null)
const cropSource = ref('')
const originalFile = ref(null)
const cropReady = ref(false)
const cropping = ref(false)
const backButton = ref(null)
const busy = computed(() => uploading.value || cropping.value)
let mounted = true
const { upload } = useFileUpload({
  linkedModel: props.linkedModel,
  onUploadError: (_file, err) => {
    error.value = t('globals.messages.imageUploadFailed', { error: handleHTTPError(err).message })
  }
})

onBeforeUnmount(() => {
  mounted = false
  clearCrop()
})
watch(open, (value) => {
  if (!value) clearCrop()
})
watch(
  () => props.modelValue,
  () => {
    brokenPreview.value = false
    previewLoaded.value = false
  }
)
watch(tab, () => {
  error.value = ''
})

function setOpen(value) {
  if (busy.value) return
  if (value) {
    tab.value = 'upload'
    draftURL.value = props.modelValue
    error.value = ''
  }
  open.value = value
}

function applyURL() {
  const url = draftURL.value.trim().replace(/^https?:\/\//i, (scheme) => scheme.toLowerCase())
  // Help center themes also use the URL in an unquoted CSS background.
  const invalidThemeURL = props.linkedModel === 'help_centers' && /['();]/.test(url)
  if (!isImageURL(url) || invalidThemeURL) {
    error.value = t('globals.messages.invalidImageURL')
    return
  }
  emit('update:modelValue', url)
  open.value = false
}

function selectFile(event) {
  const file = event.target.files?.[0]
  event.target.value = ''
  if (file) selectImage(file)
}

function dropFile(event) {
  dragging.value = false
  const file = event.dataTransfer?.files?.[0]
  if (file) selectImage(file)
}

async function selectImage(file) {
  if (busy.value || disabled.value) return
  error.value = ''
  if (!isImageFile(file)) {
    error.value = t('globals.messages.unsupportedImage')
    return
  }
  if (props.crop && /\.(png|jpe?g|webp)$/i.test(file.name)) {
    originalFile.value = file
    cropSource.value = URL.createObjectURL(file)
    await nextTick()
    backButton.value?.$el?.focus()
    return
  }
  await uploadImage(file)
}

function clearCrop() {
  if (cropSource.value) URL.revokeObjectURL(cropSource.value)
  cropSource.value = ''
  originalFile.value = null
  cropReady.value = false
}

async function backToUpload() {
  clearCrop()
  error.value = ''
  await nextTick()
  uploadButton.value?.$el?.focus()
}

async function applyCrop() {
  if (!cropReady.value || !cropper || busy.value || disabled.value) return
  cropping.value = true
  error.value = ''
  try {
    const blob = await cropper.getBlob()
    if (!mounted) return
    if (!blob) {
      error.value = t('globals.messages.imageCropFailed')
      return
    }
    const name = originalFile.value.name.replace(/\.[^.]+$/, '')
    const file = new File([blob], `${name}.${blob.type.split('/')[1]}`, { type: blob.type })
    await uploadImage(file)
  } catch {
    error.value = t('globals.messages.imageCropFailed')
  } finally {
    cropping.value = false
  }
}

async function uploadImage(file) {
  if (uploading.value || disabled.value) return
  error.value = ''
  uploading.value = true
  try {
    const media = await upload(file, { publicImage: true })
    if (!mounted || !media) return
    if (!media.uuid || media.private !== false) {
      error.value = t('globals.messages.imageNotPublic')
      return
    }
    emit('update:modelValue', `/uploads/${media.uuid}`)
    open.value = false
  } finally {
    uploading.value = false
  }
}
</script>

<template>
  <div class="space-y-2">
    <div class="flex flex-wrap items-center gap-2">
      <template v-if="modelValue">
        <img
          v-if="!brokenPreview"
          :key="modelValue"
          :src="modelValue"
          :alt="label"
          class="image-preview size-12 rounded border bg-muted object-contain"
          :class="previewLoaded ? 'opacity-100' : 'opacity-0'"
          @load="previewLoaded = true"
          @error="brokenPreview = true"
        />
        <span
          v-else
          class="flex size-12 items-center justify-center rounded border bg-muted"
          :aria-label="t('globals.messages.imagePreviewUnavailable')"
          role="img"
        >
          <ImageOff class="size-5 text-muted-foreground" aria-hidden="true" />
        </span>
      </template>
      <Dialog :open="open" @update:open="setOpen">
        <DialogTrigger as-child>
          <Button type="button" variant="outline" :disabled="disabled" :aria-label="label" v-bind="$attrs">
            {{ modelValue ? t('globals.messages.replace') : t('globals.messages.chooseImage') }}
          </Button>
        </DialogTrigger>
        <DialogContent
          class="image-picker-dialog"
          :hide-close-button="busy"
          @escape-key-down="busy && $event.preventDefault()"
          @interact-outside="busy && $event.preventDefault()"
        >
          <DialogHeader>
            <DialogTitle>{{ label }}</DialogTitle>
            <DialogDescription>{{
              t(
                cropSource
                  ? 'globals.messages.cropImageDescription'
                  : 'globals.messages.chooseImageDescription'
              )
            }}</DialogDescription>
          </DialogHeader>
          <form class="space-y-4" @submit.prevent.stop="cropSource ? applyCrop() : applyURL()">
            <div v-if="cropSource" class="space-y-3">
              <Button
                ref="backButton"
                type="button"
                variant="ghost"
                :disabled="busy"
                @click="backToUpload"
              >
                {{ t('globals.messages.back') }}
              </Button>
              <div :inert="busy">
                <VuePictureCropper
                  :img="cropSource"
                  :box-style="{
                    width: '100%',
                    height: 'min(40vh, 320px)',
                    backgroundColor: 'hsl(var(--muted))'
                  }"
                  :options="{
                    viewMode: 1,
                    dragMode: 'crop',
                    aspectRatio,
                    ready: () => {
                      cropReady = true
                    }
                  }"
                />
              </div>
            </div>
            <Tabs v-else v-model="tab">
              <TabsList class="grid w-full grid-cols-2">
                <TabsTrigger type="button" value="upload" :disabled="uploading">{{
                  t('globals.messages.upload')
                }}</TabsTrigger>
                <TabsTrigger type="button" value="url" :disabled="uploading">{{
                  t('globals.messages.pasteURL')
                }}</TabsTrigger>
              </TabsList>
              <TabsContent value="upload" class="space-y-3">
                <Button
                  ref="uploadButton"
                  type="button"
                  variant="outline"
                  class="h-36 w-full flex-col gap-3 whitespace-normal border-dashed"
                  :class="{ 'bg-accent': dragging }"
                  :disabled="uploading || disabled"
                  :aria-busy="uploading"
                  @click="fileInput?.click()"
                  @dragover.prevent="dragging = true"
                  @dragleave="dragging = false"
                  @drop.prevent="dropFile"
                >
                  <Loader2
                    v-if="uploading"
                    class="upload-spinner size-6 animate-spin"
                    aria-hidden="true"
                  />
                  <Upload v-else class="size-6" aria-hidden="true" />
                  <span>{{
                    uploading ? t('globals.messages.uploading') : t('globals.messages.dropImage')
                  }}</span>
                </Button>
                <p role="status" class="sr-only">
                  {{ uploading ? t('globals.messages.uploading') : '' }}
                </p>
                <input
                  ref="fileInput"
                  type="file"
                  class="hidden"
                  :accept="imageAccept"
                  :disabled="uploading || disabled"
                  @change="selectFile"
                />
                <p class="text-sm text-muted-foreground">
                  {{ t('globals.messages.imageFormats') }}
                </p>
              </TabsContent>
              <TabsContent value="url" class="space-y-2">
                <Label :for="`${id}-url`">{{ t('globals.terms.url') }}</Label>
                <Input
                  :id="`${id}-url`"
                  v-model="draftURL"
                  type="text"
                  placeholder="https://example.com/image.png"
                  :aria-invalid="!!error"
                  :aria-describedby="error ? `${id}-error` : undefined"
                />
              </TabsContent>
            </Tabs>
            <p
              v-if="cropSource && busy"
              role="status"
              class="flex items-center gap-2 text-sm text-muted-foreground"
            >
              <Loader2 class="upload-spinner size-4 animate-spin" aria-hidden="true" />
              {{ t('globals.messages.uploading') }}
            </p>
            <p v-if="error" :id="`${id}-error`" role="alert" class="text-sm text-destructive">
              {{ error }}
            </p>
            <DialogFooter>
              <Button type="button" variant="secondary" :disabled="busy" @click="setOpen(false)">{{
                t('globals.messages.cancel')
              }}</Button>
              <template v-if="cropSource">
                <Button
                  type="button"
                  variant="outline"
                  :disabled="busy"
                  @click="uploadImage(originalFile)"
                >
                  {{ t('globals.messages.useOriginal') }}
                </Button>
                <Button type="submit" :disabled="!cropReady || busy">
                  {{ t('globals.messages.cropImage') }}
                </Button>
              </template>
              <Button v-else-if="tab === 'url'" type="submit">{{
                t('globals.messages.useImage')
              }}</Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
      <Button
        v-if="modelValue"
        type="button"
        variant="ghost"
        :disabled="disabled"
        @click="emit('update:modelValue', '')"
        >{{ t('globals.terms.remove') }}</Button
      >
    </div>
  </div>
</template>

<style scoped>
.image-preview {
  transition: opacity 150ms cubic-bezier(0.23, 1, 0.32, 1);
}

@media (prefers-reduced-motion: reduce) {
  .image-preview {
    transition-duration: 100ms;
  }

  .upload-spinner,
  .image-picker-dialog {
    animation: none;
  }
}
</style>
