import * as z from 'zod'
export const createFormSchema = (t) => z.object({
  name: z
    .string({
      error: t('globals.messages.required')
    })
    .min(1, {
      message: t('validation.minmax', {
        min: 1,
        max: 25,
      })
    })
    .max(25, {
      message: t('validation.minmax', {
        min: 1,
        max: 25,
      })
    }),
  category: z.enum(['open', 'waiting', 'resolved'], {
    error: t('globals.messages.required')
  })
})
