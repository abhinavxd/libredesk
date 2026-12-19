export const imageAccept = '.png,.jpg,.jpeg,.gif,.webp,.ico'

const imageURLPattern = /^(?:https?:\/\/[^/?#]|\/(?!\/))/i
const imageFilePattern = /\.(png|jpe?g|gif|webp|ico)$/i

export function isImageURL(value) {
  if (!imageURLPattern.test(value) || /["\s\\<>{}]/.test(value)) return false
  if (value.startsWith('/')) return true
  try {
    return Boolean(new URL(value).hostname)
  } catch {
    return false
  }
}

export function isImageFile(file) {
  return imageFilePattern.test(file.name)
}
