//go:build unit

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type zenReviewRepo struct{ *upstreamModelMappingRepoStub }

func (r zenReviewRepo) ListByGroup(_ context.Context, id int64) ([]Account, error) {
	if id != 17 {
		return nil, nil
	}
	return []Account{*r.account}, nil
}
func zenReviewFixture(t *testing.T) (*AccountTestService, *grokMediaContentUpstreamStub, zenReviewRepo, ZenReviewRequest) {
	a := zenTestAccount()
	a.ID = 44
	a.Credentials["model_mapping"] = map[string]any{"old": "keep"}
	repo := zenReviewRepo{&upstreamModelMappingRepoStub{account: a}}
	entry := zenVeoVideoModels[zenTestModel]
	raw, err := json.Marshal([]zenVeoVideoEntry{entry})
	require.NoError(t, err)
	svc := &SettingService{settingRepo: zenCatalogRepo{values: map[string]string{zenVeoCatalogSettingKey: string(raw)}}}
	cat, err := svc.GetZenVeoCatalog(context.Background())
	require.NoError(t, err)
	up := &grokMediaContentUpstreamStub{}
	return &AccountTestService{accountRepo: repo, settingService: svc, cfg: &config.Config{}, httpUpstream: up}, up, repo, ZenReviewRequest{GroupID: 17, AccountID: 44, Revision: cat.Revision}
}

func TestSeedanceZenVeoReview(t *testing.T) {
	s, up, repo, req := zenReviewFixture(t)
	const models = `{"data":[{"id":"TTseadanco2.5-720"},{"id":"sd2.5-480"},{"id":"kling"},{"id":"seedance-image"}]}`
	p := zenPublicPrice{ID: zenTestUpstream, Category: "video", Endpoints: []string{"openai-video"}, Expr: `tier("base", u("video_seconds") * 0.052)`, Description: "30图10音10视/720P/5-30秒/"}
	check := func(body string, link bool) (ZenReview, error) {
		other := p
		other.ID = "sd2.5-480"
		other.Description = "9图3音/480P/5-15/管链"
		raw, _ := json.Marshal(map[string]any{"success": true, "data": []zenPublicPrice{p, other, {ID: "kling", Category: "video"}, {ID: "seedance-image", Category: "image"}, {ID: "seedance-unavailable", Category: "video"}}})
		up.responses = []*http.Response{grokMediaContentStatusResponse(body), grokMediaContentStatusResponse(string(raw))}
		return s.CheckZenVeo(context.Background(), req, link)
	}
	first, err := check(models, false)
	require.NoError(t, err)
	require.Len(t, first.Rows, 3)
	require.Equal(t, "noAccess", first.Rows[2].Status)
	require.Nil(t, first.Rows[2].Draft)
	require.Equal(t, []string{"price"}, first.Rows[0].Changes)
	require.NotNil(t, first.Rows[1].Draft)
	require.Equal(t, "480p", first.Rows[1].Draft.Resolution)
	require.Equal(t, "https://zenveo.vip/api/pricing", up.request.URL.String())
	require.Empty(t, up.request.Header.Get("Authorization"))
	encoded, _ := json.Marshal(first)
	require.NotContains(t, string(encoded), "test-upstream-key")
	require.Len(t, s.settingService.settingRepo.(zenCatalogRepo).values, 1)
	req.Accept = first.Digest
	_, err = check(models, false)
	require.NoError(t, err)
	req.Accept = ""
	second, err := check(models, false)
	require.NoError(t, err)
	require.Empty(t, second.Rows[0].Changes)
	req.Model = zenTestModel
	req.Accept = second.Digest
	p.Expr = strings.ReplaceAll(p.Expr, "0.052", "0.055")
	_, err = check(models, true)
	require.Error(t, err)
	require.Zero(t, repo.applyCalls)
	p.Expr = strings.ReplaceAll(p.Expr, "0.055", "0.052")
	_, err = check(models, true)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"old": "keep", zenTestModel: zenTestUpstream}, repo.mapping)
	req.Accept = ""
	for _, body := range []string{`{"data":[]}`, `{"success":false,"data":[{"id":"sd2.5-480"}]}`, `{"has_more":true,"data":[{"id":"sd2.5-480"}]}`, `{"data":[{"id":"x"},{"id":"x"}]}`} {
		_, err = check(body, false)
		require.Error(t, err)
	}
	out, err := check(`{"data":[{"id":"sd2.5-480"}]}`, false)
	require.NoError(t, err)
	require.Equal(t, "noAccess", out.Rows[0].Status)
	req.AccountID = 99
	_, err = check(models, false)
	require.Error(t, err)
	require.Equal(t, 1, repo.applyCalls)
}
func TestSeedanceZenVeoAnomalies(t *testing.T) {
	p := zenPublicPrice{ID: "稳seadanco2.5-720", Category: "video", Endpoints: []string{"openai-video"}, Description: "30图10音/720P/5-30秒/", Resolutions: []string{"480p"}, Expr: `tier("base", u("video_count") * 0.5)`}
	row, _ := zenCompare(p, nil, zenPriceMark{})
	require.Contains(t, row.Changes, "resolution")
	require.Nil(t, row.Draft)
	p.Resolutions = []string{"720p"}
	p.Expr = `u("resolution") == "480p" ? tier("480p", u("video_count") * 0) : tier("720p", u("reference_video_seconds") * 0.03 + u("video_count") * 0.36)`
	row, _ = zenCompare(p, nil, zenPriceMark{})
	require.Contains(t, row.Changes, "extra")
	require.Nil(t, row.Draft)
	require.Equal(t, 0.36, row.Prices["720p"])
	p.Expr += ` + u("other")`
	row, _ = zenCompare(p, nil, zenPriceMark{})
	require.Contains(t, row.Changes, "unknown")
	require.Nil(t, row.Draft)
}

func TestZenVeoManualReviewOnly(t *testing.T) {
	s, up, repo, req := zenReviewFixture(t)
	ctx := context.Background()
	req.GroupID = 18
	_, err := s.CheckZenVeo(ctx, req, false)
	require.Error(t, err)
	repo.account.Status, repo.account.Schedulable = StatusActive, true
	result, err := s.SyncUpstreamModelCatalogWithOptions(ctx, repo.account, UpstreamModelSyncOptions{Apply: true, Automatic: true})
	require.NoError(t, err)
	require.Equal(t, "account_policy", result.Skipped)
	require.Zero(t, repo.claimCalls)
	require.Zero(t, repo.applyCalls)
	require.Nil(t, up.request)
	up.response = grokMediaContentStatusResponse(`{"data":[{"id":"TTseadanco2.5-720"}]}`)
	result, err = s.SyncUpstreamModelCatalogWithOptions(ctx, repo.account, UpstreamModelSyncOptions{Apply: true, WhitelistOnly: true})
	require.NoError(t, err)
	require.True(t, result.Applied)
	require.Equal(t, zenTestUpstream, repo.mapping[zenTestModel])
	for _, prices := range []map[string]float64{nil, {zenTestModel: 0}} {
		_, err = QuoteSeedanceVideo(map[string]map[string]float64{"seedance": prices}, zenTestModel, 5)
		require.Error(t, err)
	}
}

func TestZenVeoResolutionVariants(t *testing.T) {
	s, up, repo, req := zenReviewFixture(t)
	ctx := context.Background()
	p := zenPublicPrice{ID: "seedance2.5", Category: "video", Endpoints: []string{"openai-video"}, Resolutions: []string{"720p", "1080p", "4k"}, Description: "30图10音/5-30秒/", Expr: `u("resolution") == "720p" ? tier("720p", u("video_count") * 1) : u("resolution") == "1080p" ? tier("1080p", u("video_count") * 2) : tier("4K", u("video_count") * 3)`}
	var entries []zenVeoVideoEntry
	mapping := map[string]any{}
	for _, res := range p.Resolutions {
		e := zenVeoVideoModels[zenTestModel]
		e.UpstreamModel = p.ID
		e.Model = "zenveo-fast-" + res
		e.Resolution = res
		e.PerRequest = true
		e.MaxReferenceVideos = 0
		entries = append(entries, e)
		mapping[e.Model] = p.ID
	}
	_, err := normalizeZenVeo(entries)
	require.NoError(t, err)
	dup := entries[0]
	dup.Model = "zenveo-duplicate"
	_, err = normalizeZenVeo(append(entries, dup))
	require.Error(t, err)
	repo.account.Credentials["model_mapping"] = mapping
	raw, _ := json.Marshal(entries)
	s.settingService.settingRepo.(zenCatalogRepo).values[zenVeoCatalogSettingKey] = string(raw)
	cat, err := s.settingService.GetZenVeoCatalog(ctx)
	require.NoError(t, err)
	req.Revision = cat.Revision
	prices, _ := json.Marshal(map[string]any{"success": true, "data": []zenPublicPrice{p}})
	check := func() ZenReview {
		up.responses = []*http.Response{grokMediaContentStatusResponse(`{"data":[{"id":"seedance2.5"}]}`), grokMediaContentStatusResponse(string(prices))}
		out, err := s.CheckZenVeo(ctx, req, false)
		require.NoError(t, err)
		require.Len(t, out.Rows, 3)
		for _, r := range out.Rows {
			require.True(t, r.Linked)
			require.Equal(t, "zenveo-fast-"+r.Resolution, r.Model)
			require.Empty(t, r.Changes)
		}
		return out
	}
	first := check()
	req.Accept = first.Digest
	check()
	req.Accept = ""
	require.Equal(t, first.Digest, check().Digest)
}
