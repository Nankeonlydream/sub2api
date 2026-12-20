package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

type creatorGroup struct {
	*dto.Group
	ImageModels []string `json:"creator_image_models,omitempty"`
}

// CreatorGroups keeps video groups and historical lookups intact. Only Studio
// needs image discovery, so normal group and key requests incur no extra work.
func (h *GatewayHandler) CreatorGroups(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	ctx := c.Request.Context()
	groups, err := h.apiKeyService.GetAvailableGroups(ctx, subject.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	denied, err := h.apiKeyService.GetUserGroupDeniedModels(ctx, subject.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	out := make([]creatorGroup, 0, len(groups))
	for i := range groups {
		g := &groups[i]
		models, err := h.gatewayService.CreatorImageModels(ctx, g, denied[g.ID])
		if err != nil {
			c.Error(err)
		}
		out = append(out, creatorGroup{Group: dto.GroupFromService(g).Localized(c.GetHeader("Accept-Language")), ImageModels: models})
	}
	response.Success(c, out)
}
