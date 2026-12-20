//go:build unit

package admin

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type zenReviewAdmin struct {
	service.AdminService
	group *service.Group
}

func (a zenReviewAdmin) GetGroup(context.Context, int64) (*service.Group, error) { return a.group, nil }

func TestZenVeoReviewGuard(t *testing.T) {
	group := &service.Group{ID: 17, Platform: service.PlatformDeepseek}
	h := &AccountHandler{adminService: zenReviewAdmin{group: group}}
	call := func(ctx context.Context, link bool) int {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/", strings.NewReader(`{"group_id":17,"revision":"v","account_id":44,"model":"zenveo-test","accept":"digest"}`)).WithContext(ctx)
		if link {
			h.LinkZenVeo(c)
		} else {
			h.CheckZenVeo(c)
		}
		return w.Code
	}
	ctx := context.Background()
	for _, link := range []bool{true, false} {
		require.Equal(t, 403, call(service.WithObserverScope(ctx, []int64{17}), link))
		require.Equal(t, 403, call(adminaccess.WithPrincipal(ctx, &adminaccess.Principal{}), link))
	}
	for _, prices := range []map[string]float64{nil, {"zenveo-test": 0}, {"zenveo-test": -1}, {"zenveo-other": 1}} {
		group.VideoModelPrices = map[string]map[string]float64{"seedance": prices}
		require.Equal(t, 400, call(ctx, true))
	}
	group.Platform = service.PlatformOpenAI
	require.Equal(t, 404, call(ctx, false))
}
