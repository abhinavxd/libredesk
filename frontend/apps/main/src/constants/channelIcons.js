import { MessageSquare, Webhook, Facebook, Instagram } from 'lucide-vue-next'
import WhatsAppIcon from '@main/components/icons/WhatsAppIcon.vue'
import TelegramIcon from '@main/components/icons/TelegramIcon.vue'

export const CHANNEL_ICONS = {
  livechat: MessageSquare,
  whatsapp: WhatsAppIcon,
  telegram: TelegramIcon,
  api: Webhook,
  messenger: Facebook,
  instagram: Instagram
}
