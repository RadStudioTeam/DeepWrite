package httpapi

import "github.com/gin-gonic/gin"

const (
	ctxRequestID = "deepwrite.request_id"
	ctxAuth      = "deepwrite.auth"
)

// SetRequestID stores the request id on the gin context. Middleware calls it.
func SetRequestID(c *gin.Context, id string) {
	c.Set(ctxRequestID, id)
}

// RequestID returns the request id, or "" when middleware did not run.
func RequestID(c *gin.Context) string {
	if v, ok := c.Get(ctxRequestID); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// AuthInfo is the authenticated principal for the active space. It is placed
// on the context by the auth middleware; handlers never trust client-supplied
// user/space ids.
type AuthInfo struct {
	UserID    string
	Email     string
	SpaceID   string
	Role      string
	SessionID string
}

// SetAuth stores auth info on the gin context. Exported so tests and the auth
// middleware can inject it.
func SetAuth(c *gin.Context, info AuthInfo) {
	c.Set(ctxAuth, info)
}

// CurrentAuth returns the auth info and whether the request is authenticated.
func CurrentAuth(c *gin.Context) (AuthInfo, bool) {
	v, ok := c.Get(ctxAuth)
	if !ok {
		return AuthInfo{}, false
	}
	info, ok := v.(AuthInfo)
	return info, ok && info.UserID != "" && info.SpaceID != ""
}

// MustAuth returns auth info or writes a 401 response. The bool is false when
// a response has already been written.
func MustAuth(c *gin.Context) (AuthInfo, bool) {
	info, ok := CurrentAuth(c)
	if !ok {
		WriteError(c, Unauthorized(""))
		return AuthInfo{}, false
	}
	return info, true
}
