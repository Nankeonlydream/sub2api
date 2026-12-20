package handler

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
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

func TestUserMonitorViewToItemSerializesP50AndSampleCount(t *testing.T) {
	median, count, zero := int64(300), int64(18), int64(0)
	for _, tc := range []struct {
		name  string
		view  service.UserMonitorView
		p50   any
		count any
	}{
		{"with samples", service.UserMonitorView{TTFTP50Ms: &median, TTFTSampleCount: &count}, 300.0, 18.0},
		{"zero samples", service.UserMonitorView{TTFTSampleCount: &zero}, nil, 0.0},
		{"unavailable", service.UserMonitorView{}, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := userMonitorViewToItem(&tc.view, false, nil)
			payload, err := json.Marshal(item)
			require.NoError(t, err)
			var fields map[string]any
			require.NoError(t, json.Unmarshal(payload, &fields))
			require.Contains(t, fields, "ttft_p50_ms")
			require.Contains(t, fields, "ttft_sample_count")
			require.Equal(t, tc.p50, fields["ttft_p50_ms"])
			require.Equal(t, tc.count, fields["ttft_sample_count"])
		})
	}
}
