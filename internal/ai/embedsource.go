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

// An edit or removal cancels every outstanding provider request for the previous generation.
type embedGeneration struct {
	ctx    context.Context
	cancel context.CancelFunc
}

// genKey identifies one row of one source type.
type genKey struct {
	sourceType string
	id         int
}

// embedSource is one kind of embeddable content; it supplies the rows and owns their fingerprint column.
type embedSource interface {
	sourceType() string
	list() ([]embedItem, error)
	get(id int) (embedItem, error)
	setFingerprint(id int, fingerprint string)
	// deleteOrphans drops stored vectors whose row is gone and returns the affected ids.
	deleteOrphans() ([]int, error)
}

func newEmbedGeneration(parent context.Context) *embedGeneration {
	ctx, cancel := context.WithCancel(parent)
	return &embedGeneration{ctx: ctx, cancel: cancel}
}

// reindexItemByID reads the current row after taking its generation so delayed writes cannot enqueue stale content.
func (m *Manager) reindexItemByID(src embedSource, id int) {
	gen := m.nextGen(src.sourceType(), id)
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		select {
		case m.embedSem <- struct{}{}:
		case <-gen.ctx.Done():
			return
		}
		defer func() { <-m.embedSem }()

		item, ok := m.readIndexItem(src, id, gen)
		if !ok || !item.Eligible {
			return
		}
		provider, err := m.embeddingProvider()
		if err != nil {
			return
		}
		m.reindexItemWith(src, item, provider, gen)
	}()
}

// readIndexItem removes withdrawn rows under the same lock as the eligibility check, even during a provider change.
func (m *Manager) readIndexItem(src embedSource, id int, gen *embedGeneration) (embedItem, bool) {
	m.reindexMu.Lock()
	defer m.reindexMu.Unlock()
	item, err := src.get(id)
	if err != nil || !m.isLatestGen(src.sourceType(), id, gen) {
		return embedItem{}, false
	}
	if item.Eligible {
		return item, true
	}
	m.discardGen(src.sourceType(), id, gen)
	if err := m.removeEmbeddings(src.sourceType(), id); err != nil {
		return embedItem{}, false
	}
	src.setFingerprint(id, "")
	m.lo.Debug("reindex removed embeddings", "source_type", src.sourceType(), "id", id)
	return item, true
}

// reindexItemWith embeds eligible content outside the lock and checks the current row before committing.
func (m *Manager) reindexItemWith(src embedSource, item embedItem, provider embeddingProvider, gen *embedGeneration) {
	m.lo.Debug("reindex item", "source_type", src.sourceType(), "id", item.ID, "model", provider.Model, "dimensions", provider.Dimensions)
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
	indexed, err := m.embedChunks(gen.ctx, src.sourceType(), item.ID, chunks)
	if gen.ctx.Err() != nil {
		return
	}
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
		if !ok || !current.Eligible {
			continue
		}
		m.reindexItemWith(src, current, provider, gen)
		reindexed++
	}
	if reindexed > 0 {
		m.lo.Info("embedding reconciliation attempts completed", "source_type", src.sourceType(), "attempted", reindexed)
	}

	m.sweepOrphans(src)
}

// readReconcileItem keeps pending edits active and skips rows changed during the read.
func (m *Manager) readReconcileItem(src embedSource, id int) (embedItem, *embedGeneration, bool) {
	key := genKey{src.sourceType(), id}
	m.genMu.Lock()
	gen, pending := m.gen[key]
	if !pending {
		gen = newEmbedGeneration(m.ctx)
		m.gen[key] = gen
	}
	m.genMu.Unlock()

	item, ok := m.readIndexItem(src, id, gen)
	if !ok && !pending {
		m.discardGen(src.sourceType(), id, gen)
	}
	return item, gen, ok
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

// nextGen cancels the previous edit before queuing work for the current row.
func (m *Manager) nextGen(sourceType string, id int) *embedGeneration {
	k := genKey{sourceType, id}
	m.genMu.Lock()
	defer m.genMu.Unlock()
	if prev := m.gen[k]; prev != nil {
		prev.cancel()
	}
	m.gen[k] = newEmbedGeneration(m.ctx)
	return m.gen[k]
}

func (m *Manager) isLatestGen(sourceType string, id int, gen *embedGeneration) bool {
	m.genMu.Lock()
	defer m.genMu.Unlock()
	return m.gen[genKey{sourceType, id}] == gen
}

// discardGen cancels only the specified generation so an edit queued during cleanup survives.
func (m *Manager) discardGen(sourceType string, id int, gen *embedGeneration) {
	k := genKey{sourceType, id}
	m.genMu.Lock()
	defer m.genMu.Unlock()
	if m.gen[k] == gen {
		gen.cancel()
		delete(m.gen, k)
	}
}

func (m *Manager) dropGen(sourceType string, id int) {
	m.genMu.Lock()
	defer m.genMu.Unlock()
	key := genKey{sourceType, id}
	if gen := m.gen[key]; gen != nil {
		gen.cancel()
		delete(m.gen, key)
	}
}

// canCommit checks that the current provider and row still match the embedded content under reindexMu.
func (m *Manager) canCommit(src embedSource, item embedItem, gen *embedGeneration, provider embeddingProvider) bool {
	if provider.generation != m.embeddingGen.Load() {
		return false
	}
	if !m.isLatestGen(src.sourceType(), item.ID, gen) {
		return false
	}
	// A refresh and a pending edit can share a generation but have read different versions.
	current, err := src.get(item.ID)
	if err != nil || !current.Eligible {
		return false
	}
	return gen.ctx.Err() == nil && current.Title == item.Title && current.Content == item.Content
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
