package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *AccountHandler) CheckZenVeo(c *gin.Context) { h.reviewZenVeo(c, false) }
func (h *AccountHandler) LinkZenVeo(c *gin.Context)  { h.reviewZenVeo(c, true) }
func (h *AccountHandler) reviewZenVeo(c *gin.Context, link bool) {
	ctx := c.Request.Context()
	if _, observer := service.ObserverGroupIDs(ctx); observer || adminaccess.RestrictedFromContext(ctx) != nil {
		response.ErrorFrom(c, service.ErrObserverScope)
		return
	}
	var req service.ZenReviewRequest
	if c.ShouldBindJSON(&req) != nil || req.GroupID <= 0 || req.AccountID < 0 || req.Revision == "" {
		response.BadRequest(c, "Invalid group or catalog revision")
		return
	}
	group, err := h.adminService.GetGroup(ctx, req.GroupID)
	if err != nil || group == nil || group.Platform != service.PlatformDeepseek {
		response.NotFound(c, "Seedance group not found")
		return
	}
	if link {
		price, ok := group.VideoModelPrices["seedance"][req.Model]
		if !ok || price <= 0 {
			response.BadRequest(c, "请先设置正数售价并保存分组")
			return
		}
	}
	out, err := h.accountTestService.CheckZenVeo(ctx, req, link)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, out)
}
