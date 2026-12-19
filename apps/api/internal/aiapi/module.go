// Package aiapi is the AI feature module mounted by the core server through
// httpapi.RouteRegistrar. It owns documents, knowledge bases / RAG, AI writing
// and research chat (SSE), and conversations, wiring providers, storage and the
// in-process ingestion queue behind a small lifecycle API:
//
//	mod, err := aiapi.NewModule(aiapi.Options{Config: cfg, Store: store, Cache: cache, Logger: logger})
//	err = mod.Start(ctx)          // starts the ingestion worker pool, recovers pending sources
//	mod.RegisterRoutes(authGroup) // mounts /documents, /knowledge-bases, /ai, /conversations
//	err = mod.Close(ctx)          // graceful worker shutdown
package aiapi

import (
	"context"
	"errors"
	"log/slog"

	"github.com/gin-gonic/gin"

	"deepwrite/api/internal/config"
	"deepwrite/api/internal/infra/cache"
	"deepwrite/api/internal/infra/queue"
	"deepwrite/api/internal/infra/storage"
	"deepwrite/api/internal/providers"
	"deepwrite/api/internal/repo"
	"deepwrite/api/internal/service/rag"
)

// Options are the module's dependencies supplied by bootstrap.
type Options struct {
	Config *config.Config
	Store  repo.Store
	Cache  cache.Cache
	Logger *slog.Logger
}

// Module is the AI feature module. Create with NewModule, start workers with
// Start, mount routes with RegisterRoutes and stop with Close.
type Module struct {
	cfg    *config.Config
	store  repo.Store
	cache  cache.Cache
	logger *slog.Logger

	llm        providers.LLM
	embed      providers.Embedder
	search     providers.Search
	literature providers.Literature
	storage    storage.Storage
	queue      *queue.Queue
	rag        *rag.Service
	demoMode   bool

	docLocks    keyedMutex
	ingestLocks keyedMutex
}

// NewModule builds providers, storage, the ingestion queue and the services.
// It does not start background workers; call Start for that.
func NewModule(opts Options) (*Module, error) {
	if opts.Config == nil {
		return nil, errors.New("aiapi: config is required")
	}
	if opts.Store == nil {
		return nil, errors.New("aiapi: store is required")
	}
	if opts.Cache == nil {
		return nil, errors.New("aiapi: cache is required")
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	provs, err := buildProviders(opts.Config, logger, observeProvider)
	if err != nil {
		return nil, err
	}
	st, err := storage.New(opts.Config.Storage)
	if err != nil {
		return nil, err
	}
	m := &Module{
		cfg:        opts.Config,
		store:      opts.Store,
		cache:      opts.Cache,
		logger:     logger,
		llm:        provs.llm,
		embed:      provs.embed,
		search:     provs.search,
		literature: provs.literature,
		storage:    st,
		demoMode:   provs.demoMode,
	}
	m.rag = rag.New(rag.Options{
		Store:    opts.Store,
		Cache:    opts.Cache,
		Embedder: provs.embed,
		Logger:   logger,
		OnCache:  observeRAGCache,
	})
	m.queue = queue.New(queue.Options{
		Workers:  2,
		Capacity: 128,
		Store:    opts.Store,
		Logger:   logger,
		Handler:  m.handleIngestJob,
	})
	return m, nil
}

// Start launches the ingestion worker pool and recovers pending/processing
// sources. It is safe to call once; the supplied context bounds worker
// lifetime (cancelling it aborts in-flight jobs).
func (m *Module) Start(ctx context.Context) error {
	return m.queue.Start(ctx)
}

// Close gracefully stops the worker pool: in-flight jobs may finish until ctx
// expires, after which they are cancelled and left for recovery on next start.
func (m *Module) Close(ctx context.Context) error {
	return m.queue.Stop(ctx)
}

// RegisterRoutes mounts all AI-module routes on the authenticated /api/v1
// group. Every route here requires auth (applied by the core server).
func (m *Module) RegisterRoutes(auth *gin.RouterGroup) {
	m.registerDocumentRoutes(auth)
	m.registerReferenceRoutes(auth)
	m.registerKnowledgeRoutes(auth)
	m.registerAIRoutes(auth)
	m.registerConversationRoutes(auth)
}
