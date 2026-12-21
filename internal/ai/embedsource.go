package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/abhinavxd/libredesk/internal/ai/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
)

// embedItem is one indexable row, normalized across the content types that can be embedded.
type embedItem struct {
	ID          int
	Title       string
	Content     string
	Fingerprint string
	Eligible    bool
}

type embeddingProvider struct {
	models.ProviderConfig
	generation uint64
}

// genKey identifies a reindex generation counter for one row of one source type.
type genKey struct {
	sourceType string
	id         int
}

// embedSource is one kind of embeddable content; it supplies the rows and owns their fingerprint column.
type embedSource interface {
	sourceType() string
	list() ([]embedItem, error)
	get(id int) (embedItem, error)
	exists(id int) (bool, error)
	setFingerprint(id int, fingerprint string)
	// deleteOrphans drops stored vectors whose row is gone and returns the affected ids.
	deleteOrphans() ([]int, error)
}

// reindexItemByID reads the current row after taking its generation so delayed writes cannot enqueue stale content.
func (m *Manager) reindexItemByID(src embedSource, id int) {
	gen := m.nextGen(src.sourceType(), id)
	m.runEmbedJob(func(provider embeddingProvider) {
		item, err := src.get(id)
		if err != nil {
			return
		}
		m.reindexItemWith(m.ctx, src, item, provider, gen)
	})
}

// reindexItemWith embeds an eligible item (or drops its vectors when ineligible), gated by gen so an older job can't overwrite a newer one.
func (m *Manager) reindexItemWith(ctx context.Context, src embedSource, item embedItem, provider embeddingProvider, gen uint64) {
	m.lo.Debug("reindex item", "source_type", src.sourceType(), "id", item.ID, "eligible", item.Eligible, "model", provider.Model, "dimensions", provider.Dimensions)
	if !item.Eligible {
		m.reindexMu.Lock()
		defer m.reindexMu.Unlock()
		if !m.canCommit(src, item, gen, provider) {
			return
		}
		if err := m.removeEmbeddings(src.sourceType(), item.ID); err != nil {
			m.lo.Error("error removing embeddings", "error", err, "source_type", src.sourceType(), "id", item.ID)
			return
		}
		m.invalidateRemovedGen(src.sourceType(), item.ID, gen)
		src.setFingerprint(item.ID, "")
		m.lo.Debug("reindex removed embeddings", "source_type", src.sourceType(), "id", item.ID)
		return
	}

	// Unchanged content on the same model is already embedded; don't pay the provider again.
	fingerprint := itemFingerprint(item, provider.BaseURL, provider.Model, provider.Dimensions)
	if item.Fingerprint == fingerprint {
		m.lo.Debug("reindex skipped, fingerprint unchanged", "source_type", src.sourceType(), "id", item.ID)
		return
	}

	chunks, err := m.chunkSource(src.sourceType(), item.ID, item.Title, item.Content)
	if err != nil {
		return
	}
	// Skip the provider call if an edit superseded the source during chunking.
	if provider.generation != m.embeddingGen.Load() || !m.isLatestGen(src.sourceType(), item.ID, gen) {
		return
	}
	indexed, err := m.embedChunks(ctx, src.sourceType(), item.ID, chunks)
	if err != nil {
		m.lo.Error("error indexing content", "error", err, "source_type", src.sourceType(), "id", item.ID)
		return
	}

	m.reindexMu.Lock()
	defer m.reindexMu.Unlock()
	if !m.canCommit(src, item, gen, provider) {
		return
	}
	if err := m.commitEmbeddings(src.sourceType(), []int{item.ID}, indexed); err != nil {
		m.lo.Error("error indexing content", "error", err, "source_type", src.sourceType(), "id", item.ID)
		return
	}
	src.setFingerprint(item.ID, fingerprint)
	m.lo.Debug("reindex embedded", "source_type", src.sourceType(), "id", item.ID, "chunks", len(indexed))
}

// reconcileSource re-embeds every row whose stored fingerprint no longer matches its content and the active model.
func (m *Manager) reconcileSource(ctx context.Context, src embedSource, provider embeddingProvider) {
	items, err := src.list()
	if err != nil {
		return
	}

	reindexed := 0
	for _, item := range items {
		if ctx.Err() != nil || provider.generation != m.embeddingGen.Load() {
			return
		}
		var expected string
		if item.Eligible {
			expected = itemFingerprint(item, provider.BaseURL, provider.Model, provider.Dimensions)
		}
		if item.Fingerprint == expected {
			continue
		}

		current, gen, ok := m.readReconcileItem(src, item.ID)
		if !ok {
			continue
		}
		m.reindexItemWith(ctx, src, current, provider, gen)
		if current.Eligible {
			reindexed++
		}
	}
	if reindexed > 0 {
		m.lo.Info("embedding reconciliation attempts completed", "source_type", src.sourceType(), "attempted", reindexed)
	}

	m.sweepOrphans(src)
}

// readReconcileItem keeps pending edits active and skips rows changed during the read.
func (m *Manager) readReconcileItem(src embedSource, id int) (embedItem, uint64, bool) {
	key := genKey{src.sourceType(), id}
	m.genMu.Lock()
	gen, pending := m.gen[key]
	if !pending {
		// Reserve zero for deleted rows, including during the first rebuild after startup.
		gen = 1
		m.gen[key] = gen
	}
	m.genMu.Unlock()

	item, err := src.get(id)
	m.genMu.Lock()
	defer m.genMu.Unlock()
	if m.gen[key] != gen {
		return embedItem{}, 0, false
	}
	if err != nil {
		if !pending {
			delete(m.gen, key)
		}
		return embedItem{}, 0, false
	}
	return item, gen, true
}

// sweepOrphans drops in-memory vectors for rows deleted outside the source's own delete path,
// e.g. by a cascade from a parent collection or help center.
func (m *Manager) sweepOrphans(src embedSource) {
	// Held across the sweep so an in-flight job can't pass canCommit before the sweep and
	// insert its vectors after it.
	m.reindexMu.Lock()
	defer m.reindexMu.Unlock()

	ids, err := src.deleteOrphans()
	if err != nil {
		m.lo.Error("error sweeping orphan embeddings", "error", err, "source_type", src.sourceType())
		return
	}
	seen := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		m.dropGen(src.sourceType(), id)
		m.index.removeSource(src.sourceType(), id)
	}
	if len(seen) > 0 {
		m.lo.Info("swept orphan embeddings", "source_type", src.sourceType(), "count", len(seen))
	}
}

// embeddingProvider snapshots the generation before reading settings so a concurrent change invalidates the job.
func (m *Manager) embeddingProvider() (embeddingProvider, error) {
	gen := m.embeddingGen.Load()
	cfg, err := m.getRawProviderConfig(models.ProviderTypeEmbedding)
	return embeddingProvider{ProviderConfig: cfg, generation: gen}, err
}

// runEmbedJob runs an embed job in the background, bounded by the concurrency cap and tracked
// by the wait group so shutdown drains in-flight work.
func (m *Manager) runEmbedJob(fn func(provider embeddingProvider)) {
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		select {
		case m.embedSem <- struct{}{}:
		case <-m.ctx.Done():
			return
		}
		defer func() { <-m.embedSem }()

		provider, err := m.embeddingProvider()
		if err != nil {
			return
		}
		fn(provider)
	}()
}

// nextGen bumps and returns the reindex generation for a row; a job only commits if its gen is still the latest.
func (m *Manager) nextGen(sourceType string, id int) uint64 {
	k := genKey{sourceType, id}
	m.genMu.Lock()
	defer m.genMu.Unlock()
	m.gen[k]++
	return m.gen[k]
}

func (m *Manager) isLatestGen(sourceType string, id int, gen uint64) bool {
	m.genMu.Lock()
	defer m.genMu.Unlock()
	return m.gen[genKey{sourceType, id}] == gen
}

// invalidateRemovedGen blocks writes from the removed generation while keeping edits queued during removal.
func (m *Manager) invalidateRemovedGen(sourceType string, id int, gen uint64) {
	k := genKey{sourceType, id}
	m.genMu.Lock()
	defer m.genMu.Unlock()
	if m.gen[k] == gen {
		m.gen[k]++
	}
}

func (m *Manager) dropGen(sourceType string, id int) {
	m.genMu.Lock()
	defer m.genMu.Unlock()
	delete(m.gen, genKey{sourceType, id})
}

// canCommit checks the row and provider under reindexMu. Removals apply across provider changes.
func (m *Manager) canCommit(src embedSource, item embedItem, gen uint64, provider embeddingProvider) bool {
	if item.Eligible && provider.generation != m.embeddingGen.Load() {
		return false
	}
	if !m.isLatestGen(src.sourceType(), item.ID, gen) {
		return false
	}
	exists, err := src.exists(item.ID)
	if err != nil {
		m.lo.Error("error checking row existence", "error", err, "source_type", src.sourceType(), "id", item.ID)
		return false
	}
	if !exists {
		m.dropGen(src.sourceType(), item.ID)
		return false
	}
	return true
}

// embedSources returns every content type the reconciler keeps embedded.
func (m *Manager) embedSources() []embedSource {
	return []embedSource{snippetSource{m}, helpArticleSource{m}}
}

// Base URL is signed too, so re-pointing the provider reindexes even when the model name is unchanged.
func itemFingerprint(item embedItem, baseURL, model string, dimensions int) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%s\x00%s\x00%d\x00%d", item.Title, item.Content, baseURL, model, dimensions, stringutil.ChunkerVersion))
	return hex.EncodeToString(sum[:])
}
