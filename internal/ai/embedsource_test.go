package ai

import (
	"errors"
	"testing"

	"github.com/abhinavxd/libredesk/internal/ai/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/zerodha/logf"
)

type listedSnippets struct {
	snippetSource
	items []embedItem
}

type changingSnippet struct {
	listedSnippets
	read func(int) (embedItem, error)
}

func TestReadReconcileItem(t *testing.T) {
	m := &Manager{ctx: t.Context(), gen: make(map[genKey]*embedGeneration)}
	src := changingSnippet{}
	const id = 42
	src.read = func(id int) (embedItem, error) {
		return embedItem{ID: id, Eligible: true}, nil
	}
	_, initial, ok := m.readReconcileItem(src, id)
	if !ok || initial == nil {
		t.Fatal("initial read must have a live generation")
	}
	m.dropGen(src.sourceType(), id)
	if initial.ctx.Err() == nil || m.isLatestGen(src.sourceType(), id, initial) {
		t.Fatal("deleted row still eligible for embedding")
	}

	pending := m.nextGen(src.sourceType(), id)
	if _, gen, ok := m.readReconcileItem(src, id); !ok || gen != pending || !m.isLatestGen(src.sourceType(), id, pending) {
		t.Fatal("successful read superseded pending work")
	}

	src.read = func(int) (embedItem, error) {
		return embedItem{}, errors.New("read failed")
	}
	if _, _, ok := m.readReconcileItem(src, id); ok || !m.isLatestGen(src.sourceType(), id, pending) {
		t.Fatal("failed read superseded pending work")
	}

	var edit *embedGeneration
	src.read = func(id int) (embedItem, error) {
		edit = m.nextGen(src.sourceType(), id)
		if pending.ctx.Err() == nil {
			t.Fatal("editing a row left its previous provider requests active")
		}
		return embedItem{ID: id, Eligible: true}, nil
	}
	if _, _, ok := m.readReconcileItem(src, id); ok || !m.isLatestGen(src.sourceType(), id, edit) {
		t.Fatal("reconciliation superseded an edit made during the read")
	}
}

func TestProviderChangeDuringRebuild(t *testing.T) {
	m := &Manager{ctx: t.Context(), gen: make(map[genKey]*embedGeneration)}
	src := changingSnippet{}
	item := embedItem{ID: 42, Eligible: true}
	src.read = func(int) (embedItem, error) { return item, nil }
	gen := m.nextGen(src.sourceType(), item.ID)
	old := embeddingProvider{generation: m.embeddingGen.Load()}

	m.reindexMu.Lock()
	defer m.reindexMu.Unlock()
	current := embeddingProvider{generation: m.embeddingGen.Add(1)}
	if !m.canCommit(src, item, gen, current) || m.canCommit(src, item, gen, old) {
		t.Fatal("only the current provider can replace vectors")
	}
	stale := item
	stale.Content = "old"
	if m.canCommit(src, stale, gen, current) {
		t.Fatal("pending job can replace a newer revision")
	}
	item.Eligible = false
	if m.canCommit(src, stale, gen, current) {
		t.Fatal("pending job can restore a disabled row")
	}
}

func TestProviderChangeStopsCurrentPass(t *testing.T) {
	lo := logf.New(logf.Opts{})
	m := &Manager{
		ctx:          t.Context(),
		lo:           &lo,
		gen:          make(map[genKey]*embedGeneration),
		reconcileNow: make(chan struct{}, 1),
		chunkCfg:     stringutil.DefaultChunkConfig(),
	}
	src := changingSnippet{}
	src.items = []embedItem{{ID: 1, Eligible: true}, {ID: 2, Eligible: true}}
	src.read = func(id int) (embedItem, error) {
		if id != 1 {
			t.Fatalf("obsolete pass read snippet %d", id)
		}
		for range 2 {
			m.embeddingGen.Add(1)
			m.ReindexAll()
		}
		return embedItem{ID: id, Eligible: true, Content: "Answer"}, nil
	}
	m.reconcileSource(t.Context(), src, embeddingProvider{})
	if len(m.reconcileNow) != 1 {
		t.Fatal("expected one pending rebuild for the latest provider")
	}
}

func TestItemFingerprint(t *testing.T) {
	item := embedItem{Title: "Refunds", Content: "We refund within 30 days."}
	base := itemFingerprint(item, "https://api.openai.com/v1", "text-embedding-3-small", 1536)

	if itemFingerprint(item, "https://api.openai.com/v1", "text-embedding-3-small", 1536) != base {
		t.Fatal("fingerprint must be stable for identical inputs")
	}

	// Every field that makes stored vectors comparable must change the fingerprint, or a reindex is skipped when it shouldn't be.
	cases := map[string]string{
		"base URL changed":   itemFingerprint(item, "https://llm.internal/v1", "text-embedding-3-small", 1536),
		"model changed":      itemFingerprint(item, "https://api.openai.com/v1", "text-embedding-3-large", 1536),
		"dimensions changed": itemFingerprint(item, "https://api.openai.com/v1", "text-embedding-3-small", 3072),
		"title changed":      itemFingerprint(embedItem{Title: "Returns", Content: item.Content}, "https://api.openai.com/v1", "text-embedding-3-small", 1536),
		"content changed":    itemFingerprint(embedItem{Title: item.Title, Content: "We refund within 14 days."}, "https://api.openai.com/v1", "text-embedding-3-small", 1536),
	}
	for name, fp := range cases {
		if fp == base {
			t.Errorf("%s: fingerprint should differ from the baseline", name)
		}
	}

	// Eligibility and id are lifecycle state, not embedded content; they must not force a reindex.
	varied := embedItem{ID: 42, Title: item.Title, Content: item.Content, Fingerprint: "stale", Eligible: true}
	if itemFingerprint(varied, "https://api.openai.com/v1", "text-embedding-3-small", 1536) != base {
		t.Error("fingerprint must depend only on title, content and provider identity")
	}
}

func TestReconcileUsesCurrentEligibility(t *testing.T) {
	db := testutil.NewDB(t, "ai_reconcile_eligibility")
	lo := logf.New(logf.Opts{})
	m, err := New(Opts{Ctx: t.Context(), DB: db, Lo: &lo, I18n: testutil.NewI18n(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	<-m.indexReady

	src := listedSnippets{snippetSource: snippetSource{m}}
	for _, enabled := range []bool{false, true} {
		var row models.KnowledgeBaseItem
		if err := m.q.InsertKnowledgeBaseItem.Get(&row, models.KnowledgeTypeSnippet, "Title", "Answer", enabled, models.KnowledgeSourceManual, "" /** sourceURL **/); err != nil {
			t.Fatal(err)
		}
		src.setFingerprint(row.ID, itemFingerprint(snippetItem(row), "base", "model", 3))
		m.index.replaceSourceIDs(src.sourceType(), []int{row.ID}, []indexedChunk{{sourceType: src.sourceType(), sourceID: row.ID}})
		// Both rows changed eligibility after the list was read.
		src.items = append(src.items, embedItem{ID: row.ID, Eligible: !enabled, Fingerprint: "old"})
	}

	disabledID := src.items[0].ID
	pending := m.nextGen(src.sourceType(), disabledID)
	provider := embeddingProvider{ProviderConfig: models.ProviderConfig{BaseURL: "base", Model: "model", Dimensions: 3}}
	m.reconcileSource(t.Context(), src, provider)
	chunks := m.index.chunksBySourceID(src.sourceType())
	if _, ok := chunks[disabledID]; ok {
		t.Fatal("disabled snippet is still searchable")
	}
	if pending.ctx.Err() == nil || m.isLatestGen(src.sourceType(), disabledID, pending) {
		t.Fatal("pending embed can restore a disabled snippet after removal")
	}
	if _, ok := chunks[src.items[1].ID]; !ok {
		t.Fatal("reconciliation removed the enabled snippet")
	}
}

func TestDisableSnippetRemovesEmbeddings(t *testing.T) {
	db := testutil.NewDB(t, "ai_disable_snippet")
	lo := logf.New(logf.Opts{})
	m, err := New(Opts{Ctx: t.Context(), DB: db, Lo: &lo, I18n: testutil.NewI18n(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	<-m.indexReady

	var row models.KnowledgeBaseItem
	if err := m.q.InsertKnowledgeBaseItem.Get(&row, models.KnowledgeTypeSnippet, "Title", "Answer", true /** enabled **/, models.KnowledgeSourceManual, "" /** sourceURL **/); err != nil {
		t.Fatal(err)
	}
	src := snippetSource{m}
	src.setFingerprint(row.ID, "old")
	pending := m.nextGen(src.sourceType(), row.ID)
	chunk := indexedChunk{sourceType: src.sourceType(), sourceID: row.ID, chunkText: row.Content, vec: []float32{1}, norm: 1}
	m.reindexMu.Lock()
	err = m.commitEmbeddings(src.sourceType(), []int{row.ID}, []indexedChunk{chunk})
	m.reindexMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	disabled, err := m.UpdateKnowledgeBaseItem(row.ID, row.Title, row.Content, false /** enabled **/)
	if err != nil {
		t.Fatal(err)
	}
	if disabled.Enabled || disabled.EmbeddedFingerprint != "" || pending.ctx.Err() == nil {
		t.Fatal("disabling the snippet left its fingerprint or pending request active")
	}
	if _, ok := m.index.chunksBySourceID(src.sourceType())[row.ID]; ok {
		t.Fatal("disabled snippet is still in memory")
	}
	if err := m.loadIndex(); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.index.chunksBySourceID(src.sourceType())[row.ID]; ok {
		t.Fatal("disabled snippet was restored from storage")
	}
}

func (s listedSnippets) list() ([]embedItem, error) {
	return s.items, nil
}

func (s changingSnippet) get(id int) (embedItem, error) {
	return s.read(id)
}
