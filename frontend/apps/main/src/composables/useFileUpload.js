import { computed, ref, readonly } from 'vue'
import { useEmitter } from './useEmitter'
import { EMITTER_EVENTS } from '@main/constants/emitterEvents.js'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import api from '@main/api'

/**
 * Composable for handling file uploads
 * @param {Object} options - Configuration options
 * @param {Function} options.onFileUploadSuccess - Callback when file upload succeeds (uploadedFile)
 * @param {Function} options.onUploadError - Optional callback when file upload fails (file, error)
 * @param {string} options.linkedModel - The linked model for the upload
 * @param {Array} options.mediaFiles - Optional external array to manage files (if not provided, internal array is used)
 */
export function useFileUpload (options = {}) {
    const {
        onFileUploadSuccess,
        onUploadError,
        linkedModel,
        mediaFiles: externalMediaFiles
    } = options

    const emitter = useEmitter()
    const uploadingFiles = ref([])
    const isUploading = computed(() => uploadingFiles.value.length > 0)
    const internalMediaFiles = ref([])

    const mediaFiles = externalMediaFiles || internalMediaFiles

    /**
     * Returns the media record or null on failure (toast fires).
     *
     * `inline: true` flags `disposition=inline` server-side; without it an
     * editor-embedded image would also surface as a downloadable attachment
     * under the message (MessageBubble filters by disposition).
     *
     * @param {File} file
     * @param {{ inline?: boolean, publicImage?: boolean }} opts
     */
    const upload = async (file, { inline = false, publicImage = false } = {}) => {
        try {
            const resp = await api.uploadMedia({
                files: file,
                inline,
                ...(publicImage && { public_image: true }),
                linked_model: linkedModel
            })
            return resp.data.data
        } catch (error) {
            if (onUploadError) {
                onUploadError(file, error)
            } else {
                emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
                    variant: 'destructive',
                    description: handleHTTPError(error).message
                })
            }
            return null
        }
    }

    const addMediaFile = (file) => {
        if (Array.isArray(mediaFiles.value)) mediaFiles.value.push(file)
        else mediaFiles.push(file)
    }

    const handleFileUpload = (event) => uploadFiles(Array.from(event.target.files))

    const uploadFiles = (files, addFile = addMediaFile, pending = uploadingFiles.value) => {
        pending.push(...files)

        // Uploads run in parallel but land in selection order. WhatsApp sends each file as its own message in list order.
        let previous = Promise.resolve()
        for (const file of files) {
            const uploading = upload(file)
            previous = previous.then(() => uploading).then(async (uploadedFile) => {
                if (uploadedFile) {
                    await addFile(uploadedFile)
                    if (onFileUploadSuccess) {
                        onFileUploadSuccess(uploadedFile)
                    }
                }
                // Each selection can include another file with the same name.
                const index = pending.indexOf(file)
                if (index !== -1) pending.splice(index, 1)
            })
        }
        return previous
    }

    /**
     * Handles the file delete event.
     * Removes the file from the mediaFiles array.
     * @param {String} uuid - The UUID of the file to delete
     */
    const handleFileDelete = (uuid) => {
        if (Array.isArray(mediaFiles.value)) {
            mediaFiles.value = [
                ...mediaFiles.value.filter((item) => item.uuid !== uuid)
            ]
        } else {
            const index = mediaFiles.findIndex((item) => item.uuid === uuid)
            if (index > -1) {
                mediaFiles.splice(index, 1)
            }
        }
    }

    /**
     * Clear all media files
     */
    const clearMediaFiles = () => {
        if (Array.isArray(mediaFiles.value)) {
            mediaFiles.value = []
        } else {
            mediaFiles.length = 0
        }
    }

    /**
     * Replace all media files with new files
     * @param {Array} files - Array of file objects to set
     */
    const setMediaFiles = (files) => {
        if (Array.isArray(mediaFiles.value)) {
            mediaFiles.value = files
        } else {
            mediaFiles.length = 0
            mediaFiles.push(...files)
        }
    }

    return {
        // State
        uploadingFiles: readonly(uploadingFiles),
        isUploading: readonly(isUploading),
        mediaFiles: externalMediaFiles ? readonly(mediaFiles) : readonly(internalMediaFiles),

        // Methods
        upload,
        handleFileUpload,
        handleFileDelete,
        uploadFiles,
        clearMediaFiles,
        setMediaFiles
    }
}
