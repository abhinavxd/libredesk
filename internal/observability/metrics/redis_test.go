package metrics

import (
	"net/http"
	"net/http/httptest"
	"testing"

	otypes "github.com/abhinavxd/libredesk/internal/observability/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRedisCollectorExportsPoolStats(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	reg, err := RegisterPrometheus(cfg, WithRedis(func() *RedisPoolStats {
		return &RedisPoolStats{
			Hits:       100,
			Misses:     5,
			Timeouts:   2,
			TotalConns: 10,
			IdleConns:  7,
			StaleConns: 1,
		}
	}))
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	body := rec.Body.String()
	assert.Contains(t, body, "libredesk_redis_pool_hits_total 100")
	assert.Contains(t, body, "libredesk_redis_pool_misses_total 5")
	assert.Contains(t, body, "libredesk_redis_pool_timeouts_total 2")
	assert.Contains(t, body, "libredesk_redis_pool_total_connections 10")
	assert.Contains(t, body, "libredesk_redis_pool_idle_connections 7")
	assert.Contains(t, body, "libredesk_redis_pool_stale_connections_total 1")
}

func TestRedisCollectorHandlesNilStatsGracefully(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	reg, err := RegisterPrometheus(cfg, WithRedis(func() *RedisPoolStats { return nil }))
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "libredesk_redis_pool_hits_total")
}

func TestRedisCollectorHandlesNilStatsFnGracefully(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	reg, err := RegisterPrometheus(cfg, WithRedis(nil), WithCollector(NewRedisCollector(nil)))
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "libredesk_redis_pool_hits_total")
}
