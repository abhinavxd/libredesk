import * as z from 'zod'

export const createFormSchema = (t, helpCenters, maxUploadSize) =>
  z
    .object({
      enabled: z.boolean().default(false),
      tickets_from_article_only: z.boolean().default(false),
      inbox_id: z.string().default('0'),
      help_center_id: z.string().default('0'),
      form_id: z.string().default('0'),
      max_attachments: attachmentLimit(t, 100),
      max_attachment_size_mb: attachmentLimit(t, maxUploadSize),
      status_in_progress: z.string().default(''),
      status_awaiting_reply: z.string().default(''),
      status_resolved: z.string().default(''),
      reply_time_message: z.string().default('')
    })

    .superRefine((values, ctx) => {
      if (
        values.enabled &&
        Number(values.inbox_id) > 0 &&
        values.tickets_from_article_only &&
        !helpCenters.some((hc) => hc.id === Number(values.help_center_id) && hc.is_active)
      ) {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          message: t('admin.portal.activeHelpCenterRequired'),
          path: ['help_center_id']
        })
      }
    })

const attachmentLimit = (t, max) => {
  const message = t('validation.minmaxNumber', { min: 1, max })
  return z.coerce
    .number({ invalid_type_error: message })
    .int({ message })
    .min(1, { message })
    .max(max, { message })
}
