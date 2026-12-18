package metrics

import (
	"net/http"
	"net/http/httptest"
	"testing"

	otypes "github.com/abhinavxd/libredesk/internal/observability/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAppHealthCollectorExportsWebSocketsAndQueues(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	reg, err := RegisterPrometheus(cfg, WithAppHealth(AppHealthProviders{
		AgentWSConnections:    func() int { return 12 },
		LiveChatWSConnections: func() int { return 47 },
		Queues: map[string]QueueStatsFunc{
			"incoming_messages": func() (int, int) { return 3, 5000 },
			"webhooks":          func() (int, int) { return 8, 10000 },
		},
	}))
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	body := rec.Body.String()
	assert.Contains(t, body, `libredesk_websocket_connections{type="agent"} 12`)
	assert.Contains(t, body, `libredesk_websocket_connections{type="livechat"} 47`)
	assert.Contains(t, body, `libredesk_queue_depth{queue="incoming_messages"} 3`)
	assert.Contains(t, body, `libredesk_queue_capacity{queue="incoming_messages"} 5000`)
	assert.Contains(t, body, `libredesk_queue_depth{queue="webhooks"} 8`)
	assert.Contains(t, body, `libredesk_queue_capacity{queue="webhooks"} 10000`)
}

func TestAppHealthCollectorHandlesEmptyProvidersGracefully(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	reg, err := RegisterPrometheus(cfg, WithAppHealth(AppHealthProviders{
		Queues: map[string]QueueStatsFunc{"nil_queue": nil},
	}))
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "libredesk_websocket_connections{")
	assert.NotContains(t, rec.Body.String(), "libredesk_queue_depth{")
	assert.NotContains(t, rec.Body.String(), "libredesk_queue_capacity{")
}
