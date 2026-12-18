package memory

import "deepwrite/api/internal/domain"

// The memory store mirrors the enum-like CHECK constraints of the Postgres
// schema: invalid values are rejected with domain.ErrConflict (the same
// sentinel the Postgres store returns for check violations) and nothing is
// persisted.

func validSpaceKind(kind string) bool {
	return kind == domain.SpaceKindPersonal || kind == domain.SpaceKindTeam
}

func validRole(role string) bool {
	return role == domain.RoleOwner || role == domain.RoleAdmin || role == domain.RoleMember
}

func validSourceType(t string) bool {
	return t == domain.SourceTypeFile || t == domain.SourceTypeURL || t == domain.SourceTypeNote
}

func validSourceStatus(s string) bool {
	switch s {
	case domain.SourcePending, domain.SourceProcessing, domain.SourceReady, domain.SourceFailed:
		return true
	}
	return false
}

func validMessageRole(r string) bool {
	return r == domain.RoleUser || r == domain.RoleAssistant
}

func validRunKind(k string) bool {
	return k == domain.RunKindCompose || k == domain.RunKindChat || k == domain.RunKindIngest
}

func validRunStatus(s string) bool {
	switch s {
	case domain.RunRunning, domain.RunSucceeded, domain.RunFailed, domain.RunCancelled:
		return true
	}
	return false
}
