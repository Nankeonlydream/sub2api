//go:build unit

package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestPlaceMonitorIDBefore(t *testing.T) {
	cases := []struct {
		name   string
		ids    []int64
		id     int64
		anchor int64
		want   []int64
	}{
		{"new copy at the end moves above its source", []int64{1, 2, 3, 4, 9}, 9, 2, []int64{1, 9, 2, 3, 4}},
		{"source is the last row", []int64{1, 2, 3, 9}, 9, 3, []int64{1, 2, 9, 3}},
		{"source is the first row", []int64{1, 2, 3, 9}, 9, 1, []int64{9, 1, 2, 3}},
		{"moving an earlier row upwards", []int64{5, 1, 2, 3}, 5, 2, []int64{1, 5, 2, 3}},
		{"missing anchor keeps order", []int64{1, 2, 9}, 9, 42, []int64{1, 2, 9}},
		{"self anchor keeps order", []int64{1, 2, 9}, 9, 9, []int64{1, 2, 9}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := placeMonitorIDBefore(append([]int64(nil), tc.ids...), tc.id, tc.anchor)
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestPlaceMonitorIDBeforeMissingMonitor(t *testing.T) {
	_, err := placeMonitorIDBefore([]int64{1, 2}, 9, 1)
	require.ErrorIs(t, err, service.ErrChannelMonitorNotFound)
}
