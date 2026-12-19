export const imageAccept = '.png,.jpg,.jpeg,.gif,.webp,.ico'

const imageURLPattern = /^(?:https?:\/\/[^"'()\s\\<>;{}]+|\/(?!\/)[^"'()\s\\<>;{}]*)$/
const imageFilePattern = /\.(png|jpe?g|gif|webp|ico)$/i

export function isImageURL(value) {
  return imageURLPattern.test(value)
}

export function isImageFile(file) {
  return imageFilePattern.test(file.name)
}
