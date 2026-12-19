// Package repo defines persistence contracts. Services depend on Store; the
// memory and postgres packages provide interchangeable implementations.
package repo

import (
	"context"
	"time"

	"deepwrite/api/internal/domain"
)

// RunFilter narrows ListRuns. Empty fields mean no filter.
type RunFilter struct {
	Kind   string
	Status string
}

// Store is the single persistence port for DeepWrite. Methods that touch more
// than one aggregate in a way that must be atomic document that guarantee.
type Store interface {
	Ping(ctx context.Context) error

	// --- users & memberships ---
	CreateUser(ctx context.Context, user *domain.User) error
	GetUserByID(ctx context.Context, id string) (*domain.User, error)
	GetUserByEmail(ctx context.Context, email string) (*domain.User, error)
	UpdateUserName(ctx context.Context, id, name string) (*domain.User, error)
	// CreateUserWithSpace atomically creates the user, their personal space and
	// the owner membership. It returns domain.ErrConflict on a duplicate email.
	CreateUserWithSpace(ctx context.Context, user *domain.User, space *domain.Space, membership *domain.Membership) error

	// --- spaces & sessions ---
	CreateSpace(ctx context.Context, space *domain.Space) error
	GetSpace(ctx context.Context, id string) (*domain.Space, error)
	// ListSpacesByUser returns spaces with Space.Role set for that user.
	ListSpacesByUser(ctx context.Context, userID string) ([]domain.Space, error)
	UpdateSpace(ctx context.Context, space *domain.Space) error
	AddMembership(ctx context.Context, membership *domain.Membership) error
	GetMembership(ctx context.Context, spaceID, userID string) (*domain.Membership, error)
	ListMembers(ctx context.Context, spaceID string) ([]domain.Member, error)
	UpdateMembershipRole(ctx context.Context, spaceID, userID, role string) error
	RemoveMembership(ctx context.Context, spaceID, userID string) error
	CreateSession(ctx context.Context, session *domain.Session) error
	GetSessionByTokenHash(ctx context.Context, tokenHash string) (*domain.Session, error)
	// GetSessionByID is used to verify that an access token's session is still
	// active (not revoked/expired) on every authenticated request. This makes
	// logout and refresh rotation invalidate outstanding access tokens
	// immediately instead of waiting for the JWT to expire.
	GetSessionByID(ctx context.Context, id string) (*domain.Session, error)
	UpdateSessionActiveSpace(ctx context.Context, sessionID, spaceID string) error
	// RotateSession atomically revokes oldSessionID and inserts next.
	RotateSession(ctx context.Context, oldSessionID string, next *domain.Session) error
	RevokeSession(ctx context.Context, sessionID string) error

	// --- documents ---
	// CreateDocumentWithVersion atomically inserts the document and its first
	// version snapshot.
	CreateDocumentWithVersion(ctx context.Context, doc *domain.Document, version *domain.DocumentVersion) error
	GetDocument(ctx context.Context, spaceID, id string) (*domain.Document, error)
	// ListDocuments searches title/content when q is non-empty, ordered by
	// updated_at desc. It returns summaries, total count, and IDs are stable.
	ListDocuments(ctx context.Context, spaceID, q string, limit, offset int) ([]domain.DocumentSummary, int, error)
	// UpdateDocument updates the document row and, when version is non-nil,
	// inserts that snapshot in the same transaction. Both must carry the same
	// document id. Returns domain.ErrNotFound when the document is not in space.
	UpdateDocument(ctx context.Context, doc *domain.Document, version *domain.DocumentVersion) error
	DeleteDocument(ctx context.Context, spaceID, id string) error
	CountDocuments(ctx context.Context, spaceID string) (int, error)
	ListDocumentVersions(ctx context.Context, documentID string, limit, offset int) ([]domain.DocumentVersionSummary, int, error)
	GetDocumentVersion(ctx context.Context, documentID string, version int) (*domain.DocumentVersion, error)

	// --- references ---
	// CreateReference inserts a reference; a duplicate citation key (per space,
	// case-insensitive) returns domain.ErrConflict.
	CreateReference(ctx context.Context, ref *domain.Reference) error
	GetReference(ctx context.Context, spaceID, id string) (*domain.Reference, error)
	// GetReferenceByKey looks up a reference by citation key (case-insensitive)
	// inside a space.
	GetReferenceByKey(ctx context.Context, spaceID, key string) (*domain.Reference, error)
	// ListReferences searches key/title/authors/venue/year when q is non-empty,
	// ordered by updated_at desc then id asc; limit <= 0 means no limit.
	ListReferences(ctx context.Context, spaceID, q string, limit, offset int) ([]domain.Reference, int, error)
	// UpdateReference updates mutable fields; duplicate keys yield ErrConflict
	// and missing/foreign references yield ErrNotFound.
	UpdateReference(ctx context.Context, ref *domain.Reference) error
	DeleteReference(ctx context.Context, spaceID, id string) error

	// --- knowledge bases ---
	CreateKnowledgeBase(ctx context.Context, kb *domain.KnowledgeBase) error
	// GetKnowledgeBase populates SourceCount and ChunkCount.
	GetKnowledgeBase(ctx context.Context, spaceID, id string) (*domain.KnowledgeBase, error)
	ListKnowledgeBases(ctx context.Context, spaceID string) ([]domain.KnowledgeBase, error)
	UpdateKnowledgeBase(ctx context.Context, kb *domain.KnowledgeBase) error
	// DeleteKnowledgeBase cascades sources, chunks and embeddings.
	DeleteKnowledgeBase(ctx context.Context, spaceID, id string) error
	CountKnowledgeBases(ctx context.Context, spaceID string) (int, error)
	CreateSource(ctx context.Context, source *domain.Source) error
	GetSource(ctx context.Context, spaceID, id string) (*domain.Source, error)
	ListSources(ctx context.Context, kbID string) ([]domain.Source, error)
	CountSources(ctx context.Context, kbID string) (int, error)
	ListSourcesByStatus(ctx context.Context, statuses []string, limit int) ([]domain.Source, error)
	UpdateSource(ctx context.Context, source *domain.Source) error
	// DeleteSource removes a source and its chunks/embeddings. It returns
	// domain.ErrNotFound if the source does not belong to the space.
	DeleteSource(ctx context.Context, spaceID, id string) error
	// ReplaceSourceChunks atomically replaces all chunks for one source and
	// updates its KB's updated_at. Chunks carry pre-computed embeddings.
	ReplaceSourceChunks(ctx context.Context, spaceID, kbID, sourceID string, chunks []domain.Chunk) error
	// SearchChunks returns the top-limit chunks by cosine similarity across the
	// given KBs (all space KBs when kbIDs is empty), only from sources that are
	// ready and have a vector with the same dimension as embedding. Results are
	// ordered by descending similarity, with Score in [0,1]-ish cosine terms.
	SearchChunks(ctx context.Context, spaceID string, kbIDs []string, embedding []float32, limit int) ([]domain.Chunk, error)

	// --- conversations ---
	CreateConversation(ctx context.Context, conversation *domain.Conversation) error
	GetConversation(ctx context.Context, spaceID, id string) (*domain.Conversation, error)
	ListConversations(ctx context.Context, spaceID, userID string, limit, offset int) ([]domain.Conversation, int, error)
	UpdateConversation(ctx context.Context, conversation *domain.Conversation) error
	DeleteConversation(ctx context.Context, spaceID, id string) error
	// CreateMessage inserts a message and touches its conversation's updated_at.
	CreateMessage(ctx context.Context, message *domain.Message) error
	ListMessages(ctx context.Context, conversationID string) ([]domain.Message, error)

	// --- runs & usage ---
	CreateRun(ctx context.Context, run *domain.Run) error
	// FinishRun updates the run terminal state (status, tokens, latency, trace,
	// snapshots, error, finished_at).
	FinishRun(ctx context.Context, run *domain.Run) error
	// FinishRunWithUsage is FinishRun plus InsertUsage in one transaction.
	FinishRunWithUsage(ctx context.Context, run *domain.Run, usage *domain.UsageRecord) error
	GetRun(ctx context.Context, spaceID, id string) (*domain.Run, error)
	ListRuns(ctx context.Context, spaceID string, filter RunFilter, limit, offset int) ([]domain.RunSummary, int, error)
	InsertUsage(ctx context.Context, usage *domain.UsageRecord) error
	// UsageSummary aggregates usage for the space in [from, to). Daily buckets
	// are grouped by calendar day in the IANA timezone (e.g. Asia/Shanghai).
	// Runs is the count of distinct non-empty run ids. From/To are YYYY-MM-DD
	// labels in that timezone, where To is derived from to.Add(-1ns). Daily has
	// one entry per calendar day in the inclusive From..To range (zeros
	// included), ascending, so clients can render a continuous chart.
	UsageSummary(ctx context.Context, spaceID string, from, to time.Time, timezone string) (*domain.UsageSummary, error)

	// --- audit ---
	CreateAuditLog(ctx context.Context, entry *domain.AuditLog) error
	// ListAuditLogs joins the user's email into UserEmail, newest first.
	ListAuditLogs(ctx context.Context, spaceID string, limit, offset int) ([]domain.AuditLog, int, error)
}
