import * as z from 'zod';
import { isGoDuration } from '@shared-ui/utils/string';

export const createFormSchema = (t) => z.object({
    enabled: z.boolean().default(false),
    username: z.string().default(''),
    host: z.string().nonempty({
        message: t('globals.messages.required')
    }),
    port: z
        .number({
            error: (issue) => (issue.input === undefined ? t('globals.messages.required') : t('validation.invalidPortValue'))
        })
        .min(1, { message: t('validation.minmaxNumber', { min: 1, max: 65535 }) })
        .max(65535, { message: t('validation.minmaxNumber', { min: 1, max: 65535 }) })
        .default(587),
    password: z.string().default(''),
    max_conns: z
        .number({
            error: (issue) => (issue.input === undefined ? t('globals.messages.required') : t('globals.messages.mustBeNumber'))
        })
        .min(1, { message: t('validation.minmaxNumber', { min: 1, max: 1000 }) })
        .max(1000, { message: t('validation.minmaxNumber', { min: 1, max: 1000 }) }),
    idle_timeout: z
        .string()
        .refine(isGoDuration, {
            message: t('validation.invalidDuration')
        })
        .default('15s'),
    wait_timeout: z
        .string()
        .refine(isGoDuration, {
            message: t('validation.invalidDuration')
        })
        .default('5s'),
    auth_protocol: z.enum(['plain', 'login', 'cram', 'none']),
    email_address: z.string().nonempty({
        message: t('globals.messages.required')
    }),
    max_msg_retries: z
        .number({
            error: (issue) => (issue.input === undefined ? t('globals.messages.required') : t('globals.messages.mustBeNumber'))
        })
        .min(0, { message: t('validation.minmaxNumber', { min: 0, max: 1000 }) })
        .max(1000, { message: t('validation.minmaxNumber', { min: 0, max: 1000 }) })
        .default(2),
    hello_hostname: z.string().optional(),
    tls_type: z.enum(['none', 'starttls', 'tls']),
    tls_skip_verify: z.boolean().optional(),
}).superRefine((smtp, ctx) => {
    if (smtp.auth_protocol === 'none') return
    for (const field of ['username', 'password']) {
        if (!smtp[field]) {
            ctx.addIssue({ code: 'custom', path: [field], message: t('globals.messages.required') })
        }
    }
});
