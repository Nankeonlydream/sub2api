package repository

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func TestComputeMonitorGroupStatsReadsP50AndMatchingSampleCount(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()

	since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	targets := []service.MonitorGroupStatsTarget{
		{MonitorID: 17, APIKey: "test-key", Model: "test-model"},
		{MonitorID: 18, APIKey: "test-key", Model: "no-samples"},
		{MonitorID: 19, APIKey: "test-key", Model: "zero-ms"},
	}
	mock.ExpectQuery(`percentile_cont\(0\.5\) WITHIN GROUP \(ORDER BY ul\.first_token_ms\) FILTER \(WHERE ul\.first_token_ms >= 0\) AS ttft_p50, COUNT\(\*\) FILTER \(WHERE ul\.first_token_ms >= 0\) AS ttft_sample_count`).
		WithArgs(pq.Array([]int64{17, 18, 19}), pq.Array([]string{"test-key", "test-key", "test-key"}), pq.Array([]string{"test-model", "no-samples", "zero-ms"}), since).
		WillReturnRows(sqlmock.NewRows([]string{"monitor_id", "group_id", "rate_multiplier", "cache_read", "prompt_total", "success_requests", "error_requests", "ttft_p50", "ttft_sample_count"}).
			AddRow(17, 10, 1.0, 800, 1000, 3, 0, 300.5, 2).
			AddRow(18, 10, 1.0, 0, 0, 0, 0, nil, 0).
			AddRow(19, 10, 1.0, 0, 100, 1, 0, 0.0, 1))

	repo := &channelMonitorRepository{db: db}
	stats, err := repo.ComputeGroupStats(context.Background(), targets, since)
	require.NoError(t, err)
	require.NotNil(t, stats[17].TTFTP50Ms)
	require.EqualValues(t, 301, *stats[17].TTFTP50Ms)
	require.EqualValues(t, 2, stats[17].TTFTSampleCount)
	require.Contains(t, stats, int64(18))
	require.Nil(t, stats[18].TTFTP50Ms)
	require.Zero(t, stats[18].TTFTSampleCount)
	require.NotNil(t, stats[19].TTFTP50Ms)
	require.Zero(t, *stats[19].TTFTP50Ms)
	require.EqualValues(t, 1, stats[19].TTFTSampleCount)
	require.NoError(t, mock.ExpectationsWereMet())
}
