//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPlanScheduledCheck(t *testing.T) {
	now := time.Date(2026, time.December, 16, 10, 0, 0, 0, time.UTC)
	ttft := int64(2400)
	single := &ChannelMonitor{ID: 1, PrimaryModel: "gpt-a"}
	withExtras := &ChannelMonitor{ID: 1, PrimaryModel: "gpt-a", ExtraModels: []string{"gpt-b"}}
	healthy := monitorProbeState{lastPrimaryStatus: MonitorStatusOperational, lastPrimaryAt: now.Add(-5 * time.Minute)}

	cases := []struct {
		name        string
		m           *ChannelMonitor
		stats       *MonitorGroupStats
		st          monitorProbeState
		wantPassive string // 空串 = 无被动结果
		wantPrimary bool
		wantExtras  bool
	}{
		{
			name:        "busy healthy traffic skips probe",
			m:           single,
			stats:       &MonitorGroupStats{SuccessRequests: 40, ErrorRequests: 1, TTFTP50Ms: &ttft},
			wantPassive: MonitorStatusOperational,
		},
		{
			name:        "warning error rate records degraded without probe",
			m:           single,
			stats:       &MonitorGroupStats{SuccessRequests: 90, ErrorRequests: 10},
			wantPassive: MonitorStatusDegraded,
		},
		{
			name:        "critical error rate confirms by probe",
			m:           withExtras,
			stats:       &MonitorGroupStats{SuccessRequests: 6, ErrorRequests: 4},
			wantPrimary: true,
			wantExtras:  true,
		},
		{
			name:        "too few requests and no history probes",
			m:           single,
			stats:       &MonitorGroupStats{SuccessRequests: 2},
			wantPrimary: true,
		},
		{
			name:  "idle and recently healthy skips",
			m:     single,
			stats: &MonitorGroupStats{},
			st:    healthy,
		},
		{
			name:        "idle backoff expired probes",
			m:           single,
			st:          monitorProbeState{lastPrimaryStatus: MonitorStatusOperational, lastPrimaryAt: now.Add(-monitorIdleProbeInterval)},
			wantPrimary: true,
		},
		{
			name:        "idle after failure keeps probing",
			m:           single,
			st:          monitorProbeState{lastPrimaryStatus: MonitorStatusError, lastPrimaryAt: now.Add(-time.Minute)},
			wantPrimary: true,
		},
		{
			name:        "passive primary probes due extras",
			m:           withExtras,
			stats:       &MonitorGroupStats{SuccessRequests: 10},
			wantPassive: MonitorStatusOperational,
			wantExtras:  true,
		},
		{
			name:        "passive primary skips recent extras",
			m:           withExtras,
			stats:       &MonitorGroupStats{SuccessRequests: 10},
			st:          monitorProbeState{lastExtraProbeAt: now.Add(-10 * time.Minute)},
			wantPassive: MonitorStatusOperational,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := planScheduledCheck(tc.m, tc.stats, tc.st, now)
			if tc.wantPassive == "" {
				require.Nil(t, plan.passive)
			} else {
				require.NotNil(t, plan.passive)
				require.Equal(t, tc.wantPassive, plan.passive.Status)
				require.Equal(t, tc.m.PrimaryModel, plan.passive.Model)
			}
			require.Equal(t, tc.wantPrimary, plan.probePrimary)
			require.Equal(t, tc.wantExtras, plan.probeExtras)
		})
	}
}

func TestPassiveCheckResultUsesTTFTAsLatency(t *testing.T) {
	ttft := int64(3100)
	res := passiveCheckResult("gpt-a", &MonitorGroupStats{SuccessRequests: 10, TTFTP50Ms: &ttft}, 0, 0.05, time.Now())
	require.NotNil(t, res.LatencyMs)
	require.Equal(t, 3100, *res.LatencyMs)
	require.Empty(t, res.Message)
}

// hybridRepoStub 在 quotaModeRepoStub 基础上提供可控的被动统计。
type hybridRepoStub struct {
	quotaModeRepoStub
	stats      map[int64]MonitorGroupStats
	statsErr   error
	statsCalls int
}

func (r *hybridRepoStub) ComputeGroupStats(_ context.Context, _ []MonitorGroupStatsTarget, _ time.Time) (map[int64]MonitorGroupStats, error) {
	r.statsCalls++
	return r.stats, r.statsErr
}

func newHybridService(repo *hybridRepoStub) *ChannelMonitorService {
	svc := NewChannelMonitorService(repo, &duplicateChannelMonitorEncryptor{})
	svc.SetRuntimeReader(channelMonitorRuntimeStub{rt: ChannelMonitorRuntime{Enabled: true, Mode: ChannelMonitorModeV1}})
	return svc
}

func TestRunScheduledCheckUsesPassiveTrafficWithoutProbing(t *testing.T) {
	h := &sseCaptureHandler{}
	endpoint := setupFakeSSEUpstream(t, h)
	repo := &hybridRepoStub{
		quotaModeRepoStub: quotaModeRepoStub{monitor: &ChannelMonitor{
			ID: 7, Name: "busy", Provider: MonitorProviderOpenAI, APIMode: MonitorAPIModeChatCompletions,
			Stream: true, Endpoint: endpoint, APIKey: "OLD:sk-x", PrimaryModel: "gpt-a",
			Enabled: true, IntervalSeconds: 60,
		}},
		stats: map[int64]MonitorGroupStats{7: {SuccessRequests: 20}},
	}
	svc := newHybridService(repo)

	results, err := svc.RunScheduledCheck(context.Background(), 7)
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, MonitorStatusOperational, results[0].Status)
	require.Nil(t, h.lastBody, "busy healthy traffic must not send a probe")
	require.Len(t, repo.history, 1)
	require.Equal(t, []int64{7}, repo.markedIDs)
}

func TestRunScheduledCheckProbesThenBacksOffWhenIdle(t *testing.T) {
	h := &sseCaptureHandler{}
	endpoint := setupFakeSSEUpstream(t, h)
	repo := &hybridRepoStub{
		quotaModeRepoStub: quotaModeRepoStub{monitor: &ChannelMonitor{
			ID: 8, Name: "idle", Provider: MonitorProviderOpenAI, APIMode: MonitorAPIModeChatCompletions,
			Stream: true, Endpoint: endpoint, APIKey: "OLD:sk-x", PrimaryModel: "gpt-a",
			Enabled: true, IntervalSeconds: 60,
		}},
		statsErr: errors.New("db down"),
	}
	svc := newHybridService(repo)

	results, err := svc.RunScheduledCheck(context.Background(), 8)
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, MonitorStatusOperational, results[0].Status)
	require.NotNil(t, h.lastBody, "first idle round must probe")

	probedAt := svc.probeStates.get(8).lastPrimaryAt

	// 刚探测正常且仍无流量：本轮跳过，不探测也不写记录（卡片只显示真实采样）。
	h.lastBody = nil
	results, err = svc.RunScheduledCheck(context.Background(), 8)
	require.NoError(t, err)
	require.Empty(t, results)
	require.Nil(t, h.lastBody, "idle backoff round must not probe")
	require.Len(t, repo.history, 1)
	require.Equal(t, probedAt, svc.probeStates.get(8).lastPrimaryAt)

	// 退避期到期：重新真实探测。
	svc.probeStates.update(8, func(st *monitorProbeState) {
		st.lastPrimaryAt = time.Now().Add(-monitorIdleProbeInterval - time.Second)
	})
	_, err = svc.RunScheduledCheck(context.Background(), 8)
	require.NoError(t, err)
	require.NotNil(t, h.lastBody, "expired backoff must probe again")
	require.Len(t, repo.history, 2)
}

func TestManualRunCheckAlwaysProbes(t *testing.T) {
	h := &sseCaptureHandler{}
	endpoint := setupFakeSSEUpstream(t, h)
	repo := &hybridRepoStub{
		quotaModeRepoStub: quotaModeRepoStub{monitor: &ChannelMonitor{
			ID: 9, Name: "manual", Provider: MonitorProviderOpenAI, APIMode: MonitorAPIModeChatCompletions,
			Stream: true, Endpoint: endpoint, APIKey: "OLD:sk-x", PrimaryModel: "gpt-a",
			Enabled: true, IntervalSeconds: 60,
		}},
		stats: map[int64]MonitorGroupStats{9: {SuccessRequests: 20}},
	}
	svc := newHybridService(repo)

	_, err := svc.RunCheck(context.Background(), 9)
	require.NoError(t, err)
	require.NotNil(t, h.lastBody)
	require.Zero(t, repo.statsCalls, "manual check must not consult passive traffic")
}
