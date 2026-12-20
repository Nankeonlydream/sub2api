package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const zenVeoCatalogSettingKey = "zenveo_video_catalog_v1"

// ZenVeoCatalog is admin-only. The creator API projects SeedanceCatalogEntry
// and never sends the private routing fields.
type ZenVeoCatalog struct {
	Entries  []zenVeoVideoEntry `json:"entries"`
	Revision string             `json:"revision"`
}

type zenVeoSnapshot struct {
	entries []zenVeoVideoEntry
	models  map[string]zenVeoVideoEntry
}

var activeZenVeo atomic.Pointer[zenVeoSnapshot]

func currentZenVeo() *zenVeoSnapshot {
	refreshSeedanceCatalogIfStale()
	if stored := activeZenVeo.Load(); stored != nil {
		return stored
	}
	return &zenVeoSnapshot{zenVeoVideoEntries, zenVeoVideoModels}
}

func applyZenVeo(entries []zenVeoVideoEntry) {
	models := make(map[string]zenVeoVideoEntry, len(entries))
	for _, e := range entries {
		models[e.Model] = e
	}
	activeZenVeo.Store(&zenVeoSnapshot{entries, models})
}

func normalizeZenVeo(in []zenVeoVideoEntry) ([]zenVeoVideoEntry, error) {
	if in == nil {
		return nil, infraerrors.BadRequest("INVALID_ZENVEO_CATALOG", "entries must be an array")
	}
	base := make([]SeedanceCatalogEntry, len(in))
	for i, e := range in {
		base[i] = e.SeedanceCatalogEntry
	}
	normalized, err := normalizeSeedanceCatalog(base, true)
	if err != nil {
		return nil, err
	}
	seen := make(map[[2]string]bool, len(in))
	units := make(map[string]bool)
	out := make([]zenVeoVideoEntry, len(in))
	for i, e := range in {
		e.SeedanceCatalogEntry = normalized[i]
		e.UpstreamModel = strings.TrimSpace(e.UpstreamModel)
		// Older saved catalogs omit ratios. Inherit only from the same route,
		// and keep any explicit administrator selection.
		if bundled, ok := zenVeoVideoModels[e.Model]; ok && len(e.AspectRatios) == 0 &&
			e.UpstreamModel == bundled.UpstreamModel && e.Resolution == bundled.Resolution {
			e.AspectRatios = append([]string(nil), bundled.AspectRatios...)
		}
		key := [2]string{e.UpstreamModel, e.Resolution}
		if !validAPIKeyModelID(e.UpstreamModel) || strings.ContainsAny(e.UpstreamModel, "*?") || seen[key] {
			return nil, seedanceCatalogError(i, "invalid or duplicate upstream model and resolution")
		}
		if clip, exists := units[e.UpstreamModel]; exists && clip != e.PerRequest {
			return nil, seedanceCatalogError(i, "billing unit must match across resolutions")
		}
		units[e.UpstreamModel] = e.PerRequest
		seen[key] = true
		if e.Name == "" {
			return nil, seedanceCatalogError(i, "display name is required")
		}
		if e.MaxReferenceVideos < 0 || e.MaxReferenceVideos > 10 || e.MaxReferenceAudios < 0 || e.MaxReferenceAudios > 10 {
			return nil, seedanceCatalogError(i, "reference video and audio limits must be between 0 and 10")
		}
		out[i] = e
	}
	return out, nil
}

func (s *SettingService) GetZenVeoCatalog(ctx context.Context) (ZenVeoCatalog, error) {
	raw, err := s.settingRepo.GetValue(ctx, zenVeoCatalogSettingKey)
	var entries []zenVeoVideoEntry
	if errors.Is(err, ErrSettingNotFound) || (err == nil && raw == "") {
		entries = zenVeoVideoEntries
	} else if err != nil {
		return ZenVeoCatalog{}, err
	} else if err = json.Unmarshal([]byte(raw), &entries); err != nil {
		return ZenVeoCatalog{}, err
	}
	entries, err = normalizeZenVeo(entries)
	if err != nil {
		return ZenVeoCatalog{}, err
	}
	encoded, err := json.Marshal(entries)
	if err != nil {
		return ZenVeoCatalog{}, err
	}
	return ZenVeoCatalog{entries, fmt.Sprintf("%x", sha256.Sum256(encoded))}, nil
}

func (s *SettingService) SetZenVeoCatalog(ctx context.Context, req ZenVeoCatalog) (SeedanceCatalogState, error) {
	entries, err := normalizeZenVeo(req.Entries)
	if err != nil {
		return SeedanceCatalogState{}, err
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		return SeedanceCatalogState{}, err
	}
	seedanceCatalogMu.Lock()
	defer seedanceCatalogMu.Unlock()
	current, err := s.GetZenVeoCatalog(ctx)
	if err != nil {
		return SeedanceCatalogState{}, err
	}
	if current.Revision != req.Revision {
		return SeedanceCatalogState{}, infraerrors.Conflict("ZENVEO_CATALOG_CHANGED", "模型列表已更新，请重新打开后再编辑")
	}
	state, err := s.GetSeedanceCatalog(ctx)
	if err != nil {
		return SeedanceCatalogState{}, err
	}
	if err = s.settingRepo.Set(ctx, zenVeoCatalogSettingKey, string(raw)); err != nil {
		return SeedanceCatalogState{}, err
	}
	applyZenVeo(entries)
	state.ZenVeoEntries = zenVeoSeedanceCatalogEntries()
	return state, nil
}
