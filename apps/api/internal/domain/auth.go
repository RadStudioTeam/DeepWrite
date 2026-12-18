package domain

import "time"

const (
	RoleOwner  = "owner"
	RoleAdmin  = "admin"
	RoleMember = "member"

	SpaceKindPersonal = "personal"
	SpaceKindTeam     = "team"

	PlanFree = "free"
)

type User struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

// Space is both an isolation boundary and a billing/quota boundary. "Tenant"
// in DeepWrite means a team space; every user also has a personal space.
type Space struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	Plan      string    `json:"plan"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	// Role is the caller's membership role; populated by ListSpacesByUser and
	// by the auth service. Repositories never persist it.
	Role string `json:"role,omitempty"`
}

type Membership struct {
	SpaceID   string    `json:"space_id"`
	UserID    string    `json:"user_id"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

// Member is the API-facing view of a membership joined with user profile data.
type Member struct {
	UserID    string    `json:"user_id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

// Session backs an opaque, rotating refresh token. TokenHash is SHA-256 of the
// raw token; the raw token only exists in the HttpOnly cookie.
type Session struct {
	ID            string     `json:"id"`
	UserID        string     `json:"user_id"`
	ActiveSpaceID string     `json:"active_space_id"`
	TokenHash     string     `json:"-"`
	UserAgent     string     `json:"-"`
	IP            string     `json:"-"`
	ExpiresAt     time.Time  `json:"expires_at"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}
