package httpapi

import "github.com/gin-gonic/gin"

// RouteRegistrar is implemented by feature modules that plug routes into the
// API without the core server importing them (avoiding dependency cycles).
// RegisterRoutes receives the authenticated /api/v1 group.
type RouteRegistrar interface {
	RegisterRoutes(auth *gin.RouterGroup)
}

// PublicRouteRegistrar is for modules that also need unauthenticated routes.
// It receives the bare /api/v1 group and is responsible for applying auth
// middleware or using the shared middleware getter. Not used in MVP.
type PublicRouteRegistrar interface {
	RegisterPublicRoutes(v1 *gin.RouterGroup, auth gin.HandlerFunc)
}
