package ginadapter

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// NewGinRouter returns a recovery-enabled router with explicit 404 and 405
// responses. Applications add their routes and middleware after construction.
func NewGinRouter() *gin.Engine {
	router := gin.New()
	router.HandleMethodNotAllowed = true
	router.Use(gin.Recovery())
	router.NoMethod(func(c *gin.Context) { c.Status(http.StatusMethodNotAllowed) })
	router.NoRoute(func(c *gin.Context) { c.Status(http.StatusNotFound) })
	return router
}

// RegisterHTTP mounts an existing HTTP handler on Gin while preserving its
// request context and standard ResponseWriter behavior.
func RegisterHTTP(router gin.IRoutes, method, path string, handler http.HandlerFunc) {
	router.Handle(method, path, gin.WrapF(handler))
}

// BearerOwner extracts a bounded owner identifier from an Authorization header.
func BearerOwner(c *gin.Context, maxLength int) (string, bool) {
	authorization := strings.TrimSpace(c.GetHeader("Authorization"))
	if !strings.HasPrefix(authorization, "Bearer ") {
		return "", false
	}
	owner := strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer "))
	return owner, owner != "" && (maxLength <= 0 || len(owner) <= maxLength)
}

// WriteError writes the standard JSON error envelope used by Gin handlers.
func WriteError(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"error": message})
}
