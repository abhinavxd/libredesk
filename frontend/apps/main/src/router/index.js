import { createRouter, createWebHistory } from 'vue-router'
import { useAppSettingsStore } from '@main/stores/appSettings'
import { getI18n } from '@main/i18n'
import { abortRouteScope } from '@main/api'

const routes = [
  {
    path: '/',
    component: () => import('@main/OuterApp.vue'),
    children: [
      {
        path: '',
        name: 'login',
        component: () => import('@main/views/auth/UserLoginView.vue'),
        meta: { titleKey: 'auth.signInButton' }
      },
      {
        path: 'reset-password',
        name: 'reset-password',
        component: () => import('@main/views/auth/ResetPasswordView.vue'),
        meta: { titleKey: 'auth.resetPassword' }
      },
      {
        path: 'set-password',
        name: 'set-password',
        component: () => import('@main/views/auth/SetPasswordView.vue'),
        meta: { titleKey: 'auth.setNewPassword' }
      }
    ]
  },
  {
    path: '/',
    component: () => import('@main/App.vue'),
    children: [
      {
        path: 'contacts',
        name: 'contacts',
        component: () => import('@main/views/contact/ContactsView.vue'),
        meta: { titleKey: 'contact.allContacts' }
      },
      {
        path: 'contacts/:id',
        name: 'contact-detail',
        component: () => import('@main/views/contact/ContactDetailView.vue'),
        meta: { titleKey: 'globals.terms.contact', titleCount: 2 }
      },
      {
        path: '/reports',
        name: 'reports',
        redirect: '/reports/overview',
        children: [
          {
            path: 'me',
            name: 'reports-me',
            component: () => import('@main/views/reports/MyPerformanceView.vue'),
            meta: { titleKey: 'report.page.me' }
          },
          {
            path: 'ask/:id?',
            name: 'reports-ask',
            props: true,
            component: () => import('@main/views/reports/AskView.vue'),
            meta: { titleKey: 'globals.messages.askJuno' }
          },
          {
            path: 'saved',
            name: 'reports-saved',
            component: () => import('@main/views/reports/SavedReportsView.vue'),
            meta: { titleKey: 'globals.terms.savedReport', titleCount: 2 }
          },
          {
            path: 'saved/:id',
            name: 'reports-saved-report',
            props: true,
            component: () => import('@main/views/reports/SavedReportView.vue'),
            meta: { titleKey: 'globals.terms.savedReport', titleCount: 2 }
          },
          {
            path: 'live',
            name: 'reports-live',
            component: () => import('@main/views/reports/LiveView.vue'),
            meta: { titleKey: 'globals.terms.live' }
          },
          {
            path: 'overview',
            name: 'reports-overview',
            component: () => import('@main/views/reports/OverviewView.vue'),
            meta: { titleKey: 'globals.terms.overview' }
          },
          {
            path: 'conversations',
            name: 'reports-conversations',
            component: () => import('@main/views/reports/ConversationsView.vue'),
            meta: { titleKey: 'globals.terms.conversation', titleCount: 2 }
          },
          {
            path: 'response-times',
            name: 'reports-response-times',
            component: () => import('@main/views/reports/ResponseTimesView.vue'),
            meta: { titleKey: 'report.metric.response_time', titleCount: 2 }
          },
          {
            path: 'sla',
            name: 'reports-sla',
            component: () => import('@main/views/reports/SLAView.vue'),
            meta: { titleKey: 'globals.terms.sla' }
          },
          {
            path: 'csat',
            name: 'reports-csat',
            component: () => import('@main/views/reports/CSATView.vue'),
            meta: { titleKey: 'report.metric.csat_score' }
          },
          {
            path: 'agents',
            name: 'reports-agents',
            component: () => import('@main/views/reports/AgentsView.vue'),
            meta: { titleKey: 'globals.terms.agent', titleCount: 2 }
          },
          {
            path: 'agents/:id',
            name: 'reports-agent',
            props: true,
            component: () => import('@main/views/reports/AgentView.vue'),
            meta: { titleKey: 'report.page.agent' }
          },
          {
            path: 'teams',
            name: 'reports-teams',
            component: () => import('@main/views/reports/TeamsView.vue'),
            meta: { titleKey: 'globals.terms.team', titleCount: 2 }
          },
          {
            path: 'ai-assistant',
            name: 'reports-ai-assistant',
            component: () => import('@main/views/reports/AIAssistantView.vue'),
            meta: { titleKey: 'globals.terms.aiAssistant' }
          },
          {
            path: 'help-center',
            name: 'reports-help-center',
            component: () => import('@main/views/reports/HelpCenterView.vue'),
            meta: { titleKey: 'globals.terms.helpCenter' }
          }
        ]
      },
      {
        path: '/inboxes/teams/:teamID',
        name: 'teams',
        props: true,
        component: () => import('@main/layouts/inbox/InboxLayout.vue'),
        meta: { titleKey: 'globals.terms.teamInbox', hidePageHeader: true },
        children: [
          {
            path: '',
            name: 'team-inbox',
            component: () => import('@main/views/inbox/InboxView.vue'),
            meta: { titleKey: 'globals.terms.teamInbox' },
            children: [
              {
                path: 'conversation/:uuid',
                name: 'team-inbox-conversation',
                component: () => import('@main/views/conversation/ConversationDetailView.vue'),
                props: true,
                meta: { titleKey: 'globals.terms.teamInbox', hidePageHeader: true }
              }
            ]
          }
        ]
      },
      {
        path: '/inboxes/views/:viewID',
        name: 'views',
        props: true,
        component: () => import('@main/layouts/inbox/InboxLayout.vue'),
        meta: { titleKey: 'globals.terms.view', hidePageHeader: true },
        children: [
          {
            path: '',
            name: 'view-inbox',
            component: () => import('@main/views/inbox/InboxView.vue'),
            meta: { titleKey: 'globals.terms.view' },
            children: [
              {
                path: 'conversation/:uuid',
                name: 'view-inbox-conversation',
                component: () => import('@main/views/conversation/ConversationDetailView.vue'),
                props: true,
                meta: { titleKey: 'globals.terms.view', hidePageHeader: true }
              }
            ]
          }
        ]
      },
      {
        path: 'inboxes/search',
        name: 'search',
        component: () => import('@main/views/search/SearchView.vue'),
        meta: { titleKey: 'globals.terms.search', hidePageHeader: true }
      },
      {
        path: '/inboxes/:type(assigned|unassigned|all|mentioned)?',
        name: 'inboxes',
        redirect: '/inboxes/assigned',
        component: () => import('@main/layouts/inbox/InboxLayout.vue'),
        props: true,
        meta: { titleKey: 'globals.terms.inbox', hidePageHeader: true },
        children: [
          {
            path: '',
            name: 'inbox',
            component: () => import('@main/views/inbox/InboxView.vue'),
            meta: {
              titleKey: 'globals.terms.inbox',
              typeKey: (route) => {
                if (route.params.type === 'assigned') return 'conversation.myInbox'
                if (route.params.type === 'mentioned') return 'conversation.mentions'
                if (route.params.type === 'unassigned') return 'globals.terms.unassigned'
                if (route.params.type === 'all') return 'globals.messages.all'
                return ''
              }
            },
            children: [
              {
                path: 'conversation/:uuid',
                name: 'inbox-conversation',
                component: () => import('@main/views/conversation/ConversationDetailView.vue'),
                props: true,
                meta: {
                  titleKey: 'globals.terms.inbox',
                  typeKey: (route) => {
                    if (route.params.type === 'assigned') return 'conversation.myInbox'
                    if (route.params.type === 'mentioned') return 'conversation.mentions'
                    if (route.params.type === 'unassigned') return 'globals.terms.unassigned'
                    if (route.params.type === 'all') return 'globals.messages.all'
                    return ''
                  },
                  hidePageHeader: true
                }
              }
            ]
          }
        ]
      },
      {
        path: '/account/:page?',
        name: 'account',
        redirect: '/account/profile',
        component: () => import('@main/layouts/account/AccountLayout.vue'),
        props: true,
        meta: { titleKey: 'globals.terms.account' },
        children: [
          {
            path: 'profile',
            name: 'profile',
            component: () => import('@main/views/account/profile/ProfileEditView.vue'),
            meta: { titleKey: 'account.editProfile' }
          },
          {
            path: 'notifications',
            name: 'account-notifications',
            component: () =>
              import('@main/views/account/notifications/NotificationPreferences.vue'),
            meta: { titleKey: 'globals.terms.notification', titleCount: 2 }
          },
          {
            path: 'security',
            name: 'account-security',
            component: () => import('@main/views/account/security/SecurityView.vue'),
            meta: { titleKey: 'globals.terms.security' }
          }
        ]
      },
      {
        path: '/admin',
        name: 'admin',
        component: () => import('@main/layouts/admin/AdminLayout.vue'),
        meta: { titleKey: 'globals.terms.admin' },
        children: [
          {
            path: 'custom-attributes',
            name: 'custom-attributes',
            component: () => import('@main/views/admin/custom-attributes/CustomAttributes.vue'),
            meta: { titleKey: 'globals.terms.customAttribute', titleCount: 2 }
          },
          {
            path: 'general',
            name: 'general',
            component: () => import('@main/views/admin/general/General.vue'),
            meta: { titleKey: 'globals.terms.general' }
          },
          {
            path: 'ai',
            redirect: { name: 'ai-providers' }
          },
          {
            path: 'help-center',
            component: () => import('@main/views/admin/help-center/HelpCenter.vue'),
            meta: { titleKey: 'globals.terms.helpCenter' },
            children: [
              {
                path: '',
                name: 'help-center-list',
                component: () => import('@main/views/admin/help-center/HelpCenterList.vue')
              },
              {
                path: ':id/customize',
                name: 'help-center-customize',
                props: true,
                component: () => import('@main/views/admin/help-center/HelpCenterCustomize.vue'),
                meta: { titleKey: 'globals.terms.helpCenter' }
              },
              {
                path: ':id/tree/:locale?',
                name: 'help-center-tree',
                props: true,
                component: () => import('@main/views/admin/help-center/HelpCenterTree.vue'),
                meta: { titleKey: 'globals.terms.helpCenter' }
              }
            ]
          },
          {
            path: 'ai/providers',
            name: 'ai-providers',
            component: () => import('@main/views/admin/ai/AIProviders.vue'),
            meta: { titleKey: 'globals.terms.provider', titleCount: 2 }
          },
          {
            path: 'ai/snippets',
            name: 'ai-snippets',
            component: () => import('@main/views/admin/ai/AISnippets.vue'),
            meta: { titleKey: 'admin.ai.snippets', titleCount: 2 }
          },
          {
            path: 'ai/editor-prompts',
            name: 'ai-editor-prompts',
            component: () => import('@main/views/admin/ai/AIEditorPrompts.vue'),
            meta: { titleKey: 'admin.ai.editorPrompts', titleCount: 2 }
          },
          {
            path: 'ai/suggestions',
            name: 'ai-suggestions',
            component: () => import('@main/views/admin/ai/AISuggestions.vue'),
            meta: { titleKey: 'admin.ai.suggestions' }
          },
          {
            path: 'ai/tools',
            name: 'ai-tools',
            component: () => import('@main/views/admin/ai/AITools.vue'),
            meta: { titleKey: 'admin.ai.tools' }
          },
          {
            path: 'ai/assistants',
            name: 'ai-assistants',
            component: () => import('@main/views/admin/ai/AIAssistants.vue'),
            meta: { titleKey: 'admin.ai.assistants' }
          },
          {
            path: 'ai/tools/new',
            name: 'new-ai-tool',
            component: () => import('@main/views/admin/ai/CreateOrEditTool.vue'),
            meta: { titleKey: 'admin.ai.tool.new' }
          },
          {
            path: 'ai/tools/:id/edit',
            name: 'edit-ai-tool',
            props: true,
            component: () => import('@main/views/admin/ai/CreateOrEditTool.vue'),
            meta: { titleKey: 'admin.ai.tool.edit' }
          },
          {
            path: 'ai/assistants/new',
            name: 'new-ai-assistant',
            component: () => import('@main/views/admin/ai/CreateOrEditAssistant.vue'),
            meta: { titleKey: 'admin.ai.assistant.new' }
          },
          {
            path: 'ai/assistants/:id/edit',
            name: 'edit-ai-assistant',
            props: true,
            component: () => import('@main/views/admin/ai/CreateOrEditAssistant.vue'),
            meta: { titleKey: 'admin.ai.assistant.edit' }
          },
          {
            path: 'business-hours',
            component: () => import('@main/views/admin/business-hours/BusinessHours.vue'),
            meta: { titleKey: 'globals.terms.businessHour', titleCount: 2 },
            children: [
              {
                path: '',
                name: 'business-hours-list',
                component: () => import('@main/views/admin/business-hours/BusinessHoursList.vue')
              },
              {
                path: 'new',
                name: 'new-business-hours',
                component: () =>
                  import('@main/views/admin/business-hours/CreateOrEditBusinessHours.vue'),
                meta: { titleKey: 'businessHour.new' }
              },
              {
                path: ':id/edit',
                name: 'edit-business-hours',
                props: true,
                component: () =>
                  import('@main/views/admin/business-hours/CreateOrEditBusinessHours.vue'),
                meta: { titleKey: 'businessHour.edit' }
              }
            ]
          },
          {
            path: 'sla',
            component: () => import('@main/views/admin/sla/SLA.vue'),
            meta: { titleKey: 'globals.terms.sla' },
            children: [
              {
                path: '',
                name: 'sla-list',
                component: () => import('@main/views/admin/sla/SLAList.vue')
              },
              {
                path: 'new',
                name: 'new-sla',
                component: () => import('@main/views/admin/sla/CreateEditSLA.vue'),
                meta: { titleKey: 'sla.new' }
              },
              {
                path: ':id/edit',
                props: true,
                name: 'edit-sla',
                component: () => import('@main/views/admin/sla/CreateEditSLA.vue'),
                meta: { titleKey: 'sla.edit' }
              }
            ]
          },
          {
            path: 'inboxes',
            component: () => import('@main/views/admin/inbox/InboxView.vue'),
            meta: { titleKey: 'globals.terms.inbox', titleCount: 2 },
            children: [
              {
                path: '',
                name: 'inbox-list',
                component: () => import('@main/views/admin/inbox/InboxList.vue')
              },
              {
                path: 'new',
                name: 'new-inbox',
                component: () => import('@main/views/admin/inbox/NewInbox.vue'),
                meta: { titleKey: 'inbox.newInbox' }
              },
              {
                path: ':id/edit',
                props: true,
                name: 'edit-inbox',
                component: () => import('@main/views/admin/inbox/EditInbox.vue'),
                meta: { titleKey: 'inbox.edit' }
              }
            ]
          },
          {
            path: 'whatsapp/templates',
            meta: { titleKey: 'admin.whatsappTemplates.title' },
            children: [
              {
                path: '',
                name: 'whatsapp-templates',
                component: () => import('@main/views/admin/whatsapp/WhatsAppTemplateList.vue')
              },
              {
                path: 'new',
                name: 'whatsapp-template-new',
                component: () => import('@main/views/admin/whatsapp/CreateEditWhatsAppTemplate.vue'),
                meta: { titleKey: 'globals.messages.newTemplate' }
              },
              {
                path: ':id/edit',
                name: 'whatsapp-template-edit',
                component: () => import('@main/views/admin/whatsapp/CreateEditWhatsAppTemplate.vue'),
                props: true,
                meta: { titleKey: 'globals.messages.edit' }
              }
            ]
          },
          {
            path: 'notification',
            component: () => import('@main/features/admin/notification/NotificationSetting.vue'),
            meta: { titleKey: 'globals.terms.notification', titleCount: 2 }
          },
          {
            path: 'teams',
            meta: { titleKey: 'globals.terms.team', titleCount: 2 },
            children: [
              {
                path: 'agents',
                component: () => import('@main/views/admin/agents/Agents.vue'),
                meta: { titleKey: 'globals.terms.agent', titleCount: 2 },
                children: [
                  {
                    path: '',
                    name: 'agent-list',
                    component: () => import('@main/views/admin/agents/AgentList.vue')
                  },
                  {
                    path: 'new',
                    name: 'new-agent',
                    component: () => import('@main/views/admin/agents/CreateAgent.vue'),
                    meta: { titleKey: 'agent.new' }
                  },
                  {
                    path: ':id/edit',
                    props: true,
                    name: 'edit-agent',
                    component: () => import('@main/views/admin/agents/EditAgent.vue'),
                    meta: { titleKey: 'agent.edit' }
                  }
                ]
              },
              {
                path: 'teams',
                component: () => import('@main/views/admin/teams/Teams.vue'),
                meta: { titleKey: 'globals.terms.team', titleCount: 2 },
                children: [
                  {
                    path: '',
                    name: 'team-list',
                    component: () => import('@main/views/admin/teams/TeamList.vue')
                  },
                  {
                    path: 'new',
                    name: 'new-team',
                    component: () => import('@main/views/admin/teams/CreateTeamForm.vue'),
                    meta: { titleKey: 'team.new' }
                  },
                  {
                    path: ':id/edit',
                    props: true,
                    name: 'edit-team',
                    component: () => import('@main/views/admin/teams/EditTeamForm.vue'),
                    meta: { titleKey: 'team.edit' }
                  }
                ]
              },
              {
                path: 'roles',
                component: () => import('@main/views/admin/roles/Roles.vue'),
                meta: { titleKey: 'globals.terms.role', titleCount: 2 },
                children: [
                  {
                    path: '',
                    name: 'role-list',
                    component: () => import('@main/views/admin/roles/RoleList.vue')
                  },
                  {
                    path: 'new',
                    name: 'new-role',
                    component: () => import('@main/views/admin/roles/NewRole.vue'),
                    meta: { titleKey: 'role.new' }
                  },
                  {
                    path: ':id/edit',
                    props: true,
                    name: 'edit-role',
                    component: () => import('@main/views/admin/roles/EditRole.vue'),
                    meta: { titleKey: 'role.edit' }
                  }
                ]
              },
              {
                path: 'activity-log',
                name: 'activity-log',
                component: () => import('@main/views/admin/activity-log/ActivityLog.vue'),
                meta: { titleKey: 'globals.terms.activityLog', titleCount: 2 }
              }
            ]
          },
          {
            path: 'automations',
            component: () => import('@main/views/admin/automations/Automation.vue'),
            meta: { titleKey: 'globals.terms.automation', titleCount: 2 },
            children: [
              {
                path: '',
                name: 'automation-list',
                component: () => import('@main/views/admin/automations/AutomationList.vue')
              },
              {
                path: 'new',
                props: true,
                name: 'new-automation',
                component: () => import('@main/views/admin/automations/CreateOrEditRule.vue'),
                meta: { titleKey: 'automation.newRule' }
              },
              {
                path: ':id/edit',
                props: true,
                name: 'edit-automation',
                component: () => import('@main/views/admin/automations/CreateOrEditRule.vue'),
                meta: { titleKey: 'automation.editRule' }
              }
            ]
          },
          {
            path: 'templates',
            component: () => import('@main/views/admin/templates/Templates.vue'),
            meta: { titleKey: 'globals.terms.template', titleCount: 2 },
            children: [
              {
                path: '',
                name: 'template-list',
                component: () => import('@main/views/admin/templates/TemplateList.vue')
              },
              {
                path: ':id/edit',
                name: 'edit-template',
                props: true,
                component: () => import('@main/views/admin/templates/CreateEditTemplate.vue'),
                meta: { titleKey: 'template.edit' }
              },
              {
                path: 'new',
                name: 'new-template',
                props: true,
                component: () => import('@main/views/admin/templates/CreateEditTemplate.vue'),
                meta: { titleKey: 'globals.messages.newTemplate' }
              }
            ]
          },
          {
            path: 'two-factor',
            name: 'admin-two-factor',
            component: () => import('@main/views/admin/security/TwoFactorSettings.vue'),
            meta: { titleKey: 'globals.terms.twoFactorAuthentication' }
          },
          {
            path: 'sso',
            component: () => import('@main/views/admin/oidc/OIDC.vue'),
            name: 'sso',
            meta: { titleKey: 'globals.terms.sso' },
            children: [
              {
                path: '',
                name: 'sso-list',
                component: () => import('@main/views/admin/oidc/OIDCList.vue')
              },
              {
                path: ':id/edit',
                props: true,
                name: 'edit-sso',
                component: () => import('@main/views/admin/oidc/CreateEditOIDC.vue'),
                meta: { titleKey: 'oidc.edit' }
              },
              {
                path: 'new',
                name: 'new-sso',
                component: () => import('@main/views/admin/oidc/CreateEditOIDC.vue'),
                meta: { titleKey: 'oidc.new' }
              }
            ]
          },
          {
            path: 'webhooks',
            component: () => import('@main/views/admin/webhooks/Webhooks.vue'),
            name: 'webhooks',
            meta: { titleKey: 'globals.terms.webhook', titleCount: 2 },
            children: [
              {
                path: '',
                name: 'webhook-list',
                component: () => import('@main/views/admin/webhooks/WebhookList.vue')
              },
              {
                path: ':id/edit',
                props: true,
                name: 'edit-webhook',
                component: () => import('@main/views/admin/webhooks/CreateEditWebhook.vue'),
                meta: { titleKey: 'webhook.edit' }
              },
              {
                path: 'new',
                name: 'new-webhook',
                component: () => import('@main/views/admin/webhooks/CreateEditWebhook.vue'),
                meta: { titleKey: 'webhook.new' }
              }
            ]
          },
          {
            path: 'context-links',
            component: () => import('@main/views/admin/context-links/ContextLinks.vue'),
            name: 'context-links',
            meta: { titleKey: 'globals.terms.contextLink', titleCount: 2 },
            children: [
              {
                path: '',
                name: 'context-link-list',
                component: () => import('@main/views/admin/context-links/ContextLinkList.vue')
              },
              {
                path: ':id/edit',
                props: true,
                name: 'edit-context-link',
                component: () =>
                  import('@main/views/admin/context-links/CreateEditContextLink.vue'),
                meta: { titleKey: 'contextLink.edit' }
              },
              {
                path: 'new',
                name: 'new-context-link',
                component: () =>
                  import('@main/views/admin/context-links/CreateEditContextLink.vue'),
                meta: { titleKey: 'contextLink.new' }
              }
            ]
          },
          {
            path: 'conversations',
            meta: { titleKey: 'globals.terms.conversation', titleCount: 2 },
            children: [
              {
                path: 'tags',
                component: () => import('@main/views/admin/tags/TagsView.vue'),
                meta: { titleKey: 'globals.terms.tag', titleCount: 2 }
              },
              {
                path: 'statuses',
                component: () => import('@main/views/admin/status/StatusView.vue'),
                meta: { titleKey: 'globals.terms.status', titleCount: 2 }
              },
              {
                path: 'macros',
                component: () => import('@main/views/admin/macros/Macros.vue'),
                meta: { titleKey: 'globals.terms.macro', titleCount: 2 },
                children: [
                  {
                    path: '',
                    name: 'macro-list',
                    component: () => import('@main/views/admin/macros/MacroList.vue')
                  },
                  {
                    path: 'new',
                    name: 'new-macro',
                    component: () => import('@main/views/admin/macros/CreateMacro.vue'),
                    meta: { titleKey: 'macro.new' }
                  },
                  {
                    path: ':id/edit',
                    props: true,
                    name: 'edit-macro',
                    component: () => import('@main/views/admin/macros/EditMacro.vue'),
                    meta: { titleKey: 'macro.editMacro' }
                  }
                ]
              },
              {
                path: 'shared-views',
                component: () => import('@main/views/admin/shared-views/SharedViews.vue'),
                meta: { titleKey: 'globals.terms.sharedView', titleCount: 2 },
                children: [
                  {
                    path: '',
                    name: 'shared-view-list',
                    component: () => import('@main/views/admin/shared-views/SharedViewList.vue')
                  },
                  {
                    path: 'new',
                    name: 'new-shared-view',
                    component: () => import('@main/views/admin/shared-views/CreateSharedView.vue'),
                    meta: { titleKey: 'sharedView.new' }
                  },
                  {
                    path: ':id/edit',
                    props: true,
                    name: 'edit-shared-view',
                    component: () => import('@main/views/admin/shared-views/EditSharedView.vue'),
                    meta: { titleKey: 'sharedView.editSharedView' }
                  }
                ]
              }
            ]
          }
        ]
      }
    ]
  },
  {
    path: '/:pathMatch(.*)*',
    redirect: () => {
      return '/inboxes/assigned'
    }
  }
]

const router = createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes: routes
})

const preloadErrors = new WeakSet()
const reloadKey = 'libredesk:preload-reload'

window.addEventListener('vite:preloadError', (event) => {
  preloadErrors.add(event.payload)
})

router.onError((error, to) => {
  if (!preloadErrors.has(error) || sessionStorage.getItem(reloadKey) === to.fullPath) return
  sessionStorage.setItem(reloadKey, to.fullPath)
  window.location.assign(to.fullPath)
})

router.afterEach((to, from, failure) => {
  if (!failure) sessionStorage.removeItem(reloadKey)
})

router.beforeEach((to, from, next) => {
  // Cancel in-flight requests.
  if (to.fullPath !== from.fullPath) {
    abortRouteScope()
  }

  const appSettingsStore = useAppSettingsStore()
  const siteName = appSettingsStore.settings?.['app.site_name'] || 'libredesk'
  const i18n = getI18n()
  const typeKey = typeof to.meta?.typeKey === 'function' ? to.meta.typeKey(to) : ''
  const titleKey = typeKey || to.meta?.titleKey
  const pageTitle = titleKey && i18n
    ? i18n.global.t(titleKey, to.meta?.titleCount || 1)
    : ''
  document.title = `${pageTitle} - ${siteName}`
  next()
})

export default router
