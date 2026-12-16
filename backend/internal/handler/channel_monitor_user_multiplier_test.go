package handler

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func TestUserMonitorViewToItemGroupMultiplier(t *testing.T) {
	base := 0.15
	view := &service.UserMonitorView{ID: 1, GroupID: 7, GroupRateMultiplier: &base}

	item := userMonitorViewToItem(view, false, nil)
	if item.GroupRateMultiplier == nil || *item.GroupRateMultiplier != 0.15 {
		t.Fatalf("expected group default 0.15, got %v", item.GroupRateMultiplier)
	}

	item = userMonitorViewToItem(view, false, map[int64]float64{7: 0.1, 8: 0.5})
	if item.GroupRateMultiplier == nil || *item.GroupRateMultiplier != 0.1 {
		t.Fatalf("expected user rate 0.1, got %v", item.GroupRateMultiplier)
	}

	item = userMonitorViewToItem(&service.UserMonitorView{ID: 2}, false, map[int64]float64{0: 0.3})
	if item.GroupRateMultiplier != nil {
		t.Fatalf("unresolved group must stay null, got %v", *item.GroupRateMultiplier)
	}
}
