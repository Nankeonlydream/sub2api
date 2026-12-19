package service

import (
	"fmt"
	"strings"
)

// Keep this namespace distinct from Seedance even when the upstream is shared.
const zenH3Prefix = "minimax-h3-zen-"

func isZenH3(model string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), zenH3Prefix)
}

func (e MiniMaxCatalogEntry) zenEntry() *zenVeoVideoEntry {
	if !isZenH3(e.Model) || e.UpstreamModel == "" {
		return nil
	}
	resolution := e.Resolution
	if resolution == "1440p" {
		resolution = "2k"
	}
	return &zenVeoVideoEntry{SeedanceCatalogEntry: SeedanceCatalogEntry{
		Model: e.Model, Resolution: resolution, MinSeconds: e.MinSeconds, MaxSeconds: e.MaxSeconds, AllowedSeconds: e.AllowedSeconds,
		MaxReferenceImages: e.MaxReferenceImages, AspectRatios: e.AspectRatios, PerRequest: e.PerRequest,
	}, UpstreamModel: e.UpstreamModel, MaxReferenceVideos: e.MaxReferenceVideos, MaxReferenceAudios: e.MaxReferenceAudios}
}

func zenH3Entries() []zenVeoVideoEntry {
	var entries []zenVeoVideoEntry
	for _, e := range CurrentMiniMaxCatalog().Entries {
		if entry := e.zenEntry(); entry != nil {
			entries = append(entries, *entry)
		}
	}
	return entries
}

func miniMaxRelayForAccount(account *Account) openAIVideosRelay {
	if !isZenVeoVideoAccount(account) || account.Platform != PlatformMiniMax {
		return miniMaxH3Relay
	}
	relay := zenVeoVideoRelay
	relay.Capability = miniMaxH3Relay.Capability
	relay.Create, relay.Status, relay.Content = miniMaxH3Relay.Create, miniMaxH3Relay.Status, miniMaxH3Relay.Content
	relay.TaskPrefix = miniMaxH3Relay.TaskPrefix
	relay.AccountRequirementErrMsg = miniMaxH3Relay.AccountRequirementErrMsg
	relay.PrepareCreate = prepareZenH3
	relay.RewriteClient = func(body []byte) []byte { return rewriteZenBody(body, zenH3Entries(), zenH3Prefix) }
	return relay
}

func prepareZenH3(account *Account, body []byte, result *OpenAIForwardResult) ([]byte, error) {
	info, err := ParseMiniMaxH3Request(body)
	if err != nil {
		return nil, err
	}
	tier, ok := lookupMiniMaxH3Tier(info.Model)
	if !ok || tier.ZenEntry == nil || !isZenVeoVideoAccount(account) || account.Platform != PlatformMiniMax ||
		account.GetModelMapping()[strings.ToLower(info.Model)] != tier.ZenEntry.UpstreamModel || tier.Resolution != info.Resolution || !tier.allows(info.DurationSeconds) {
		return nil, fmt.Errorf("MiniMax H3 model is not enabled on this ZenVeo account")
	}
	return buildZenVideoBody(body, info, *tier.ZenEntry, result)
}
