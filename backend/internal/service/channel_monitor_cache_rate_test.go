package service

import "testing"

func TestCacheRatePercent(t *testing.T) {
	if got := cacheRatePercent(MonitorGroupStats{}); got != nil {
		t.Fatalf("empty window should be nil, got %v", *got)
	}
	got := cacheRatePercent(MonitorGroupStats{CacheReadTokens: 14696, PromptTokenTotal: 22049})
	if got == nil || *got < 66.6 || *got > 66.7 {
		t.Fatalf("unexpected rate: %v", got)
	}
	if got := cacheRatePercent(MonitorGroupStats{CacheReadTokens: 0, PromptTokenTotal: 100}); got == nil || *got != 0 {
		t.Fatalf("zero cache read should be 0%%, got %v", got)
	}
}

func TestPassiveAvailabilityPercent(t *testing.T) {
	if got := passiveAvailabilityPercent(MonitorGroupStats{}); got != nil {
		t.Fatalf("no requests should be nil, got %v", *got)
	}
	got := passiveAvailabilityPercent(MonitorGroupStats{SuccessRequests: 95, ErrorRequests: 5})
	if got == nil || *got != 95 {
		t.Fatalf("unexpected availability: %v", got)
	}
	if got := passiveAvailabilityPercent(MonitorGroupStats{ErrorRequests: 3}); got == nil || *got != 0 {
		t.Fatalf("all errors should be 0%%, got %v", got)
	}
}
