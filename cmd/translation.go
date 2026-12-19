package main

import (
	"slices"
	"strings"
	"sync"

	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	smodels "github.com/abhinavxd/libredesk/internal/setting/models"
	"github.com/abhinavxd/libredesk/internal/translation"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

const maxBatchTranslateItems = 50

type translationSettingsResp struct {
	Enabled   bool   `json:"translation.enabled"`
	Provider  string `json:"translation.provider"`
	HasAPIKey bool   `json:"translation.has_api_key"`
	Endpoint  string `json:"translation.endpoint"`
	Model     string `json:"translation.model"`
}

type updateTranslationSettingsReq struct {
	Enabled  bool   `json:"translation.enabled"`
	Provider string `json:"translation.provider"`
	APIKey   string `json:"translation.api_key"`
	Endpoint string `json:"translation.endpoint"`
	Model    string `json:"translation.model"`
}

type agentTranslationPrefsReq struct {
	PreferredLanguage string `json:"preferred_language"`
	AutoTranslate     bool   `json:"auto_translate"`
}

type conversationTranslationReq struct {
	AutoTranslate *bool `json:"auto_translate"`
}

type batchTranslateReq struct {
	TargetLang string                       `json:"target_lang"`
	Items      []translation.TranslateRequest `json:"items"`
}

var validTranslationProviders = []string{
	translation.ProviderNone,
	translation.ProviderLLM,
	translation.ProviderDeepL,
	translation.ProviderGoogle,
	translation.ProviderLibreTranslate,
}

func handleGetTranslationSettings(r *fastglue.Request) error {
	app := r.Context.(*App)
	cfg, err := app.setting.GetTranslationConfig()
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(translationSettingsResp{
		Enabled:   cfg.Enabled,
		Provider:  cfg.Provider,
		HasAPIKey: strings.TrimSpace(cfg.APIKey) != "",
		Endpoint:  cfg.Endpoint,
		Model:     cfg.Model,
	})
}

func handleUpdateTranslationSettings(r *fastglue.Request) error {
	app := r.Context.(*App)
	var req updateTranslationSettingsReq
	if err := r.Decode(&req, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}

	req.Provider = strings.ToLower(strings.TrimSpace(req.Provider))
	if req.Provider == "" {
		req.Provider = translation.ProviderNone
	}
	if !slices.Contains(validTranslationProviders, req.Provider) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid translation provider.", nil, envelope.InputError)
	}

	// Preserve existing API key if caller left it blank.
	apiKey := strings.TrimSpace(req.APIKey)
	if apiKey == "" {
		existing, err := app.setting.GetTranslationConfig()
		if err != nil {
			return sendErrorEnvelope(r, err)
		}
		apiKey = existing.APIKey
	}

	payload := smodels.Translation{
		Enabled:  req.Enabled,
		Provider: req.Provider,
		APIKey:   apiKey,
		Endpoint: strings.TrimSpace(req.Endpoint),
		Model:    strings.TrimSpace(req.Model),
	}
	if err := app.setting.Update(payload); err != nil {
		return sendErrorEnvelope(r, err)
	}

	return r.SendEnvelope(translationSettingsResp{
		Enabled:   payload.Enabled,
		Provider:  payload.Provider,
		HasAPIKey: strings.TrimSpace(payload.APIKey) != "",
		Endpoint:  payload.Endpoint,
		Model:     payload.Model,
	})
}

func handleUpdateAgentTranslationPrefs(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		req   agentTranslationPrefsReq
	)
	if err := r.Decode(&req, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}

	lang := translation.NormalizeLang(req.PreferredLanguage)
	if err := app.user.UpdateAgentMeta(auser.ID, map[string]any{
		"preferred_language": lang,
		"auto_translate":     req.AutoTranslate,
	}); err != nil {
		return sendErrorEnvelope(r, err)
	}

	agent, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(agent)
}

func handleUpdateConversationTranslation(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		req   conversationTranslationReq
	)
	if err := r.Decode(&req, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}

	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if _, err := enforceConversationAccess(app, uuid, user); err != nil {
		return sendErrorEnvelope(r, err)
	}

	if err := app.conversation.UpdateConversationMeta(uuid, map[string]any{
		"auto_translate": req.AutoTranslate,
	}); err != nil {
		return sendErrorEnvelope(r, err)
	}

	app.conversation.BroadcastConversationUpdate(uuid, map[string]any{
		"auto_translate": req.AutoTranslate,
	})

	return r.SendEnvelope(map[string]any{
		"auto_translate": req.AutoTranslate,
	})
}

func handleTranslateConversationMessages(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		req   batchTranslateReq
	)
	if err := r.Decode(&req, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}

	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if _, err := enforceConversationAccess(app, uuid, user); err != nil {
		return sendErrorEnvelope(r, err)
	}

	results := runBatchTranslation(app, req)
	return r.SendEnvelope(map[string]any{
		"results": results,
	})
}

func handleWidgetTranslateMessages(r *fastglue.Request) error {
	var (
		app  = r.Context.(*App)
		uuid = r.RequestCtx.UserValue("uuid").(string)
		req  batchTranslateReq
	)
	if err := r.Decode(&req, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}

	if _, _, err := getContactConversation(r, uuid); err != nil {
		return sendErrorEnvelope(r, err)
	}

	results := runBatchTranslation(app, req)
	return r.SendEnvelope(map[string]any{
		"results": results,
	})
}

func runBatchTranslation(app *App, req batchTranslateReq) []translation.TranslateResult {
	items := req.Items
	if len(items) > maxBatchTranslateItems {
		items = items[:maxBatchTranslateItems]
	}

	results := make([]translation.TranslateResult, len(items))
	var wg sync.WaitGroup
	// Bound concurrent provider calls per request to keep latency low without overwhelming the provider.
	sem := make(chan struct{}, 5)

	for i, item := range items {
		if item.TargetLang == "" {
			item.TargetLang = req.TargetLang
		}
		wg.Add(1)
		go func(idx int, trReq translation.TranslateRequest) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[idx] = app.translation.Translate(app.ctx, trReq)
		}(i, item)
	}
	wg.Wait()
	return results
}
