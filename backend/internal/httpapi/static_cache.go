package httpapi

import (
	"strings"

	"github.com/gin-gonic/gin"
)

// Vite emits content-hashed file names under /assets, so they never change in
// place: let browsers keep them for a year and skip revalidation on reload.
// index.html must always be revalidated so a deploy is picked up immediately.
func staticCacheHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		switch {
		case strings.HasPrefix(path, "/assets/"):
			c.Header("Cache-Control", "public, max-age=31536000, immutable")
		case !strings.HasPrefix(path, "/api/"):
			c.Header("Cache-Control", "no-cache")
		}
		c.Next()
	}
}
