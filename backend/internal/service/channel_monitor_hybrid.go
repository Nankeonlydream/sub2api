package service

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// V1 调度固定使用主动探测。历史上这里曾采用“被动优先、主动兜底”的混合策略，
// 但 V1 页面展示的是主动探测延迟和端点 PING，被动记录没有 ping_latency_ms，
// 会导致卡片显示空值。因此 V1 的定时检测必须和手动 RunCheck 一样真实请求上游。
const (
	// monitorPassiveMinRequests 被动判定所需的最少成功请求数。
	monitorPassiveMinRequests = 3
	// monitorPassiveMinWindow 被动统计窗口下限（窗口 = max(检测间隔, 本值)），避免短间隔时样本过少。
	monitorPassiveMinWindow = 5 * time.Minute
	// monitorIdleProbeInterval 无流量且上次正常时的退避探测间隔。
	monitorIdleProbeInterval = 15 * time.Minute
	// monitorExtraProbeInterval 主模型走被动判定时，附加模型的低频探测间隔。
	monitorExtraProbeInterval = 30 * time.Minute
)

// monitorProbeState 单个监控的调度内存状态。进程重启后为空，首轮会真实探测一次。
type monitorProbeState struct {
	lastPrimaryStatus string
	lastPrimaryAt     time.Time
	lastExtraProbeAt  time.Time
}

// monitorProbeStates 并发安全的状态表（runner 与手动检测可能同时写）。
type monitorProbeStates struct {
	mu sync.Mutex
	m  map[int64]monitorProbeState
}

func (s *monitorProbeStates) get(id int64) monitorProbeState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[id]
}

func (s *monitorProbeStates) update(id int64, fn func(*monitorProbeState)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = make(map[int64]monitorProbeState)
	}
	st := s.m[id]
	fn(&st)
	s.m[id] = st
}

// scheduledCheckPlan 本轮调度要做的事。三者都为空/false 表示本轮跳过（不写记录）。
type scheduledCheckPlan struct {
	passive      *CheckResult // 主模型按真实流量得出的结果
	probePrimary bool
	probeExtras  bool
}

// planScheduledCheck 纯函数：由真实流量统计和内存状态决定本轮动作。
// stats 为 nil 表示无法取得被动数据（key 非本站 / 查询失败），按无流量处理。
func planScheduledCheck(m *ChannelMonitor, stats *MonitorGroupStats, st monitorProbeState, now time.Time) scheduledCheckPlan {
	hasExtras := len(m.ExtraModels) > 0
	extrasDue := hasExtras && now.Sub(st.lastExtraProbeAt) >= monitorExtraProbeInterval
	probeAll := scheduledCheckPlan{probePrimary: true, probeExtras: hasExtras}

	if stats != nil {
		total := stats.SuccessRequests + stats.ErrorRequests
		if total >= monitorPassiveMinRequests {
			th := DefaultChannelMonitorV2HealthThresholds()
			errRate := float64(stats.ErrorRequests) / float64(total)
			if errRate >= th.CriticalErrorRate {
				return probeAll
			}
			if stats.SuccessRequests >= monitorPassiveMinRequests {
				return scheduledCheckPlan{
					passive:     passiveCheckResult(m.PrimaryModel, stats, errRate, th.WarningErrorRate, now),
					probeExtras: extrasDue,
				}
			}
		}
	}

	if st.lastPrimaryStatus == MonitorStatusOperational && now.Sub(st.lastPrimaryAt) < monitorIdleProbeInterval {
		// 空闲且最近一次真实判定正常：本轮不探测也不写记录。
		// 卡片显示「近 18 次有采样」，只取真实采样，空档不会变成灰格。
		return scheduledCheckPlan{probeExtras: extrasDue}
	}
	return probeAll
}

// passiveCheckResult 把真实流量统计转成一条主模型检测结果；首 Token P50 记为延迟。
func passiveCheckResult(model string, stats *MonitorGroupStats, errRate, warningRate float64, now time.Time) *CheckResult {
	res := &CheckResult{Model: model, Status: MonitorStatusOperational, CheckedAt: now}
	if stats.TTFTP50Ms != nil {
		ms := int(*stats.TTFTP50Ms)
		res.LatencyMs = &ms
	}
	if errRate >= warningRate {
		res.Status = MonitorStatusDegraded
		total := stats.SuccessRequests + stats.ErrorRequests
		res.Message = truncateMessage(fmt.Sprintf("traffic error rate %.1f%% (%d/%d)",
			errRate*100, stats.ErrorRequests, total))
	}
	return res
}

// RunScheduledCheck 定时调度入口。V1 每轮都执行主动探测，确保
// latency_ms 和 ping_latency_ms 同时产生。quota 模式仍不消耗模型 token。
func (s *ChannelMonitorService) RunScheduledCheck(ctx context.Context, id int64) ([]*CheckResult, error) {
	rt := s.probeRuntime(ctx)
	if !rt.Enabled {
		return nil, ErrChannelMonitorDisabled
	}
	if !rt.ActiveProbesAllowed() {
		return nil, ErrChannelMonitorActiveProbesRetired
	}
	m, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	checkMode := defaultCheckMode(m.CheckMode)
	if checkMode == MonitorCheckModeQuota {
		return s.RunCheck(ctx, id)
	}
	if m.APIKeyDecryptFailed {
		return nil, ErrChannelMonitorAPIKeyDecryptFailed
	}

	results := s.runChecksConcurrent(ctx, m)
	if checkMode == MonitorCheckModeQuotaProbe && results[0].Model == m.PrimaryModel {
		attachQuotaSnapshot(results, s.fetchQuotaSnapshot(ctx, m))
	}
	s.persistCheckResults(ctx, m, results)
	s.noteCheckResults(m, results)
	return results, nil
}

// passiveStats 取主模型近一个窗口的真实流量；取不到返回 nil（调用方按无流量处理）。
func (s *ChannelMonitorService) passiveStats(ctx context.Context, m *ChannelMonitor, now time.Time) *MonitorGroupStats {
	if m.APIKey == "" || m.PrimaryModel == "" {
		return nil
	}
	window := time.Duration(m.IntervalSeconds) * time.Second
	if window < monitorPassiveMinWindow {
		window = monitorPassiveMinWindow
	}
	target := MonitorGroupStatsTarget{MonitorID: m.ID, APIKey: m.APIKey, Model: m.PrimaryModel}
	statsByID, err := s.repo.ComputeGroupStats(ctx, []MonitorGroupStatsTarget{target}, now.Add(-window))
	if err != nil {
		slog.Warn("channel_monitor: passive stats failed, fall back to probe",
			"monitor_id", m.ID, "error", err)
		return nil
	}
	stats, ok := statsByID[m.ID]
	if !ok {
		return nil
	}
	return &stats
}

// noteCheckResults 用本次结果（被动或探测）刷新调度状态。
func (s *ChannelMonitorService) noteCheckResults(m *ChannelMonitor, results []*CheckResult) {
	s.probeStates.update(m.ID, func(st *monitorProbeState) {
		for _, r := range results {
			if r == nil {
				continue
			}
			if r.Model == m.PrimaryModel {
				st.lastPrimaryStatus = r.Status
				st.lastPrimaryAt = r.CheckedAt
			} else {
				st.lastExtraProbeAt = r.CheckedAt
			}
		}
	})
}
