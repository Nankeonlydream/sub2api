package handler

import (
	"net/http"
	"strings"

	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// CreatorSeedanceCatalog tells Creator Studio which Seedance models exist and
// how to describe them. It reads process memory only.
func (h *OpenAIGatewayHandler) CreatorSeedanceCatalog(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if _, ok := middleware2.GetAPIKeyFromContext(c); !ok {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	c.JSON(http.StatusOK, service.CurrentSeedanceCatalog())
}

// CreatorMiniMaxCatalog is the MiniMax-H3 counterpart of CreatorSeedanceCatalog.
func (h *OpenAIGatewayHandler) CreatorMiniMaxCatalog(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if _, ok := middleware2.GetAPIKeyFromContext(c); !ok {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	catalog := service.CurrentMiniMaxCatalog()
	for i := range catalog.Entries {
		catalog.Entries[i].UpstreamModel = ""
	}
	c.JSON(http.StatusOK, catalog)
}

// CreatorVideoPricing is an authenticated, read-only price preview.
func (h *OpenAIGatewayHandler) CreatorVideoPricing(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	key, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "User context not found")
		return
	}
	model := strings.TrimSpace(c.Query("model"))
	if model == "" || len(model) > 256 {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Invalid video model")
		return
	}
	if key.Group != nil && !key.Group.ModelAllowlist.Allows(model) {
		h.errorResponse(c, http.StatusForbidden, "permission_error", "Video model is not available in this group")
		return
	}
	quote, err := h.gatewayService.CreatorVideoPricing(c.Request.Context(), key, subject.UserID, model)
	if err != nil {
		h.errorResponse(c, http.StatusServiceUnavailable, "api_error", "Video pricing is unavailable")
		return
	}
	c.JSON(http.StatusOK, quote)
}
