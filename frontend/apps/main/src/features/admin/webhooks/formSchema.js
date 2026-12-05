import * as z from 'zod'

export const createFormSchema = (t) =>
  z.object({
    name: z
      .string({
        error: t('globals.messages.required')
      })
      .min(1, {
        message: t('globals.messages.required')
      }),
    url: z
      .string({
        error: t('globals.messages.required')
      })
      .url({
        message: t('validation.invalidUrl')
      }),
    events: z.array(z.string()).min(1, {
      message: t('globals.messages.required')
    }),
    secret: z.string().optional(),
    is_active: z.boolean().optional().default(true),
    headers: z.string().optional()
  })
