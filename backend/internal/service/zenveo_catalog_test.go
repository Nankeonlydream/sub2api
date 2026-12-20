//go:build unit

package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type zenCatalogRepo struct {
	SettingRepository
	values map[string]string
}

func (r zenCatalogRepo) GetValue(_ context.Context, k string) (string, error) {
	v, ok := r.values[k]
	if !ok {
		return "", ErrSettingNotFound
	}
	return v, nil
}
func (r zenCatalogRepo) Set(_ context.Context, k, v string) error { r.values[k] = v; return nil }

func TestZenVeoSavedCatalogDefaultsToUpstreamRatiosAndPreservesOverrides(t *testing.T) {
	e := zenVeoVideoModels["zenveo-按条sd2.0-720"]
	e.AspectRatios = nil
	repo := zenCatalogRepo{values: map[string]string{}}
	s := SettingService{settingRepo: repo}
	check := func(want []string) {
		t.Helper()
		raw, err := json.Marshal([]zenVeoVideoEntry{e})
		require.NoError(t, err)
		repo.values[zenVeoCatalogSettingKey] = string(raw)
		got, err := s.GetZenVeoCatalog(context.Background())
		require.NoError(t, err)
		require.Len(t, got.Entries, 1)
		require.Equal(t, want, got.Entries[0].AspectRatios)
	}
	check([]string{"1:1", "3:4", "4:3", "16:9", "9:16", "21:9", "9:21"})
	e.AspectRatios = []string{"9:16"}
	check(e.AspectRatios)
	e.AspectRatios = nil
	e.UpstreamModel = "Different-Route"
	check([]string{"1:1", "3:4", "4:3", "16:9", "9:16", "21:9", "9:21"})
}

func TestZenVeoCatalogRenameReloadAndRetire(t *testing.T) {
	old, legacy, source, stamp := activeZenVeo.Load(), activeSeedanceCatalog.Load(), seedanceCatalogSource.Load(), seedanceCatalogSyncedAt.Load()
	t.Cleanup(func() {
		activeZenVeo.Store(old)
		activeSeedanceCatalog.Store(legacy)
		seedanceCatalogSource.Store(source)
		seedanceCatalogSyncedAt.Store(stamp)
	})
	ctx := context.Background()
	repo := zenCatalogRepo{values: map[string]string{}}
	s := SettingService{settingRepo: repo}
	orig, err := s.GetZenVeoCatalog(ctx)
	require.NoError(t, err)
	require.Len(t, orig.Entries, len(zenVeoVideoEntries))
	e := zenVeoVideoModels[zenTestModel]
	e.UpstreamModel = "New-Case"
	e.Name = "新名称"
	e.AspectRatios = []string{"9:16"}
	state, err := s.SetZenVeoCatalog(ctx, ZenVeoCatalog{[]zenVeoVideoEntry{e}, orig.Revision})
	require.NoError(t, err)
	require.False(t, state.Customized)
	require.Len(t, state.ZenVeoEntries, 1)
	raw, err := json.Marshal(state)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "New-Case")
	require.NotContains(t, string(raw), "upstream_model")
	_, err = s.SetZenVeoCatalog(ctx, orig)
	require.Error(t, err)
	activeZenVeo.Store(nil)
	require.NoError(t, s.LoadSeedanceCatalog(ctx))
	require.True(t, IsSeedanceVideoModel("00sd2.0"))
	require.False(t, zenTestAccount().IsModelSupported(zenTestModel))
	a := zenTestAccount()
	a.Credentials["model_mapping"] = map[string]any{zenTestModel: e.UpstreamModel}
	require.True(t, a.IsModelSupported(zenTestModel))
	body := []byte(`{"model":"` + zenTestModel + `","prompt":"hi","duration":5,"ratio":"9:16"}`)
	out, err := prepareZenVeoVideoCreate(a, body, &OpenAIForwardResult{})
	require.NoError(t, err)
	require.Equal(t, e.UpstreamModel, gjson.GetBytes(out, "model").String())
	price, err := QuoteSeedanceVideo(map[string]map[string]float64{"seedance": {zenTestModel: 0.02}}, zenTestModel, 5)
	require.NoError(t, err)
	require.InDelta(t, 0.1, price, 1e-9)
	latest, err := s.GetZenVeoCatalog(ctx)
	require.NoError(t, err)
	repo.values[zenVeoCatalogSettingKey] = "null"
	require.Error(t, s.syncSeedanceCatalog(ctx))
	require.True(t, IsSeedanceVideoModel(zenTestModel))
	repo.values[zenVeoCatalogSettingKey] = "[]"
	require.NoError(t, s.syncSeedanceCatalog(ctx))
	require.False(t, IsSeedanceVideoModel(zenTestModel))
	require.False(t, a.IsModelSupported(zenTestModel))
	require.NotEmpty(t, latest.Revision)
}

func TestZenVeoCatalogValidation(t *testing.T) {
	_, err := normalizeZenVeo(nil)
	require.Error(t, err)
	e := zenVeoVideoModels[zenTestModel]
	for _, change := range []func(*zenVeoVideoEntry){
		func(v *zenVeoVideoEntry) { v.UpstreamModel = "*" },
		func(v *zenVeoVideoEntry) { v.Model = "legacy" },
		func(v *zenVeoVideoEntry) { v.Model = "zenveo-*" },
		func(v *zenVeoVideoEntry) { v.MaxReferenceVideos = -1 },
		func(v *zenVeoVideoEntry) { v.MaxReferenceAudios = 11 },
		func(v *zenVeoVideoEntry) { v.Resolution = "8k" },
		func(v *zenVeoVideoEntry) { v.Model = "zenveo-duplicate-upstream" },
	} {
		v := e
		change(&v)
		if v.Model == e.Model {
			v.Model = "zenveo-new"
		}
		_, err := normalizeZenVeo([]zenVeoVideoEntry{e, v})
		require.Error(t, err)
	}
}
