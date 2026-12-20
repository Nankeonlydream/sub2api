//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const zenTestModel = "zenveo-ttseadanco2.5-720"
const zenTestUpstream = "TTseadanco2.5-720"

func zenTestAccount() *Account {
	a := seedanceVideoTestAccount(zenTestModel)
	a.Credentials["base_url"] = "https://zenveo.vip/v1/"
	a.Credentials["model_mapping"] = map[string]any{zenTestModel: zenTestUpstream}
	return a
}

func TestZenVeoDiscoveryAndIsolation(t *testing.T) {
	a := zenTestAccount()
	require.True(t, a.IsModelSupported(zenTestModel))
	require.False(t, a.IsModelSupported("ttseadanco2.5-720"))
	require.False(t, seedanceVideoTestAccount(zenTestModel).IsModelSupported(zenTestModel))
	for _, base := range []string{"https://www.v6k.top.example", "https://zenveo.vip.example", "https://zenveo.vip/other", "http://zenveo.vip", "https://zenveo.vip:9999"} {
		other := zenTestAccount()
		other.Credentials["base_url"] = base
		require.False(t, other.IsModelSupported(zenTestModel))
	}
	up := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse(`{"data":[{"id":"TTseadanco2.5-720"},{"id":"unlisted"},{"id":"稳seadanco2.5-720"}]}`)}
	svc := AccountTestService{cfg: &config.Config{}, httpUpstream: up}
	catalog, err := svc.SyncUpstreamModelCatalog(context.Background(), a)
	require.NoError(t, err)
	require.Equal(t, "https://zenveo.vip/v1/models", up.request.URL.String())
	require.Equal(t, map[string]string{zenTestModel: zenTestUpstream}, catalog.ModelMapping)
	require.Equal(t, []string{zenTestUpstream}, catalog.Models)
	for _, body := range []string{`{"data":[{"id":"ttseadanco2.5-720"}]}`, `{"has_more":true,"data":[{"id":"TTseadanco2.5-720"}]}`} {
		up.response = grokMediaContentStatusResponse(body)
		got, err := svc.SyncUpstreamModelCatalog(context.Background(), a)
		require.NoError(t, err)
		require.NotEmpty(t, got.Skipped)
		require.Empty(t, got.ModelMapping)
	}
}

func TestZenVeoV6KMixedModelList(t *testing.T) {
	a := zenTestAccount()
	a.Credentials["base_url"] = "https://www.v6k.top"
	up := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse(`{"data":[{"id":"Midjourney v8.2"},{"id":"TTseadanco2.5-720"},{"id":"BBseadanco2.5-1080"}]}`)}
	svc := AccountTestService{cfg: &config.Config{}, httpUpstream: up}
	catalog, err := svc.SyncUpstreamModelCatalog(context.Background(), a)
	require.NoError(t, err)
	require.Equal(t, "https://www.v6k.top/v1/models", up.request.URL.String())
	require.Equal(t, map[string]string{zenTestModel: zenTestUpstream}, catalog.ModelMapping)
	require.True(t, a.IsModelSupported(zenTestModel))
	require.Equal(t, "ZenVeo", seedanceVideoRelayForAccount(a).Name)
}

func TestZenVeoVideoCreate(t *testing.T) {
	const image = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	body := []byte(`{"model":"zenveo-ttseadanco2.5-720","prompt":"waves","duration":6,"aspect_ratio":"9:16","images":["` + image + `","https://img.example/2.png"],"reference_videos":[{"url":"https://media.example/v.mp4"}],"metadata":{"audio_urls":["https://media.example/a.mp3"]}}`)
	up := &grokMediaContentUpstreamStub{responses: []*http.Response{grokMediaContentStatusResponse(`{"url":"https://img.example/1.png?sig=123"}`), grokMediaContentStatusResponse(`{"id":"task1","status":"queued","model":"TTseadanco2.5-720","url":"https://unready.example/"}`)}}
	svc := OpenAIGatewayService{httpUpstream: up}
	c, w := grokMediaContentTestContext(http.MethodPost, "/v1/videos", nil)
	_, err := svc.ForwardSeedanceVideo(context.Background(), c, seedanceVideoTestAccount(zenTestModel), SeedanceVideoEndpointCreate, "", body)
	require.Error(t, err)
	require.Empty(t, up.requests)
	result, err := svc.ForwardSeedanceVideo(context.Background(), c, zenTestAccount(), SeedanceVideoEndpointCreate, "", body)
	require.NoError(t, err)
	require.Len(t, up.requests, 2)
	require.Equal(t, "/v1/media", up.requests[0].URL.Path)
	f, h, err := up.requests[0].FormFile("file")
	require.NoError(t, err)
	defer f.Close()
	require.Equal(t, "image/png", h.Header.Get("Content-Type"))
	require.Equal(t, "https://zenveo.vip/v1/videos", up.request.URL.String())
	for _, req := range up.requests {
		require.Equal(t, "Bearer test-upstream-key", req.Header.Get("Authorization"))
		require.True(t, HTTPUpstreamRedirectsDisabled(req.Context()))
	}
	data, err := io.ReadAll(up.request.Body)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"TTseadanco2.5-720","prompt":"waves","seconds":6,"ratio":"9:16","resolution":"720p","images":["https://img.example/1.png?sig=123","https://img.example/2.png"],"videos":["https://media.example/v.mp4"],"audios":["https://media.example/a.mp3"]}`, string(data))
	require.Equal(t, zenTestModel, result.BillingModel)
	require.Equal(t, zenTestUpstream, result.UpstreamModel)
	require.Zero(t, result.VideoCount)
	require.Equal(t, SeedanceVideoTaskKey("task1"), result.ResponseID)
	require.JSONEq(t, `{"id":"task1","status":"queued","model":"zenveo-ttseadanco2.5-720"}`, w.Body.String())
}

func TestZenVeoCatalogPricesAndLimits(t *testing.T) {
	customSeedanceCatalog(t, SeedanceCatalogEntry{Model: "legacy", Resolution: "720p", MinSeconds: 5, MaxSeconds: 8})
	require.True(t, IsSeedanceVideoModel(zenTestModel))
	require.True(t, IsSeedanceVideoModel("legacy"))
	require.NotEmpty(t, CurrentSeedanceCatalog().ZenVeoEntries)
	_, err := QuoteSeedanceVideo(seedanceVideoTestPrices, zenTestModel, 5)
	require.Error(t, err)
	prices := NormalizeVideoModelPrices(map[string]map[string]float64{"seedance": {zenTestModel: 0.5, "zenveo-kkseadanco2.5": 2}})
	cost, err := QuoteSeedanceVideo(prices, zenTestModel, 5)
	require.NoError(t, err)
	require.Equal(t, 2.5, cost)
	cost, err = QuoteSeedanceVideo(prices, "zenveo-kkseadanco2.5", 10)
	require.NoError(t, err)
	require.Equal(t, 2.0, cost)
	for _, fields := range []string{`"seconds":0`, `"seconds":31`, `"duration":6,"duration_seconds":7`, `"ratio":"720x1280"`, `"aspect_ratio":"9:16","ratio":"16:9"`, `"images":["https://a.example/1"],"image_refs":["https://a.example/2"]`, `"resolution":"1080p"`, `"videos":["file:///v"]`, `"start_frame":"x"`, `"omni_reference_task_type":"edit"`} {
		_, err := ParseSeedanceVideoRequest([]byte(`{"model":"zenveo-ttseadanco2.5-720","prompt":"test",` + fields + `}`))
		require.Error(t, err, fields)
	}
	_, err = ParseSeedanceVideoRequest([]byte(`{"model":"zenveo-dola2.0","prompt":"test","videos":["https://media.example/a.mp4"]}`))
	require.Error(t, err)
}

func TestZenVeoAspectRatioOverrideIsScopedAndForwarded(t *testing.T) {
	const model = "zenveo-按条sd2.0-720"
	const upstreamModel = "按条sd2.0-720"
	var entry *SeedanceCatalogEntry
	for i := range zenVeoVideoEntries {
		if zenVeoVideoEntries[i].Model == model {
			entry = &zenVeoVideoEntries[i].SeedanceCatalogEntry
			break
		}
	}
	require.NotNil(t, entry)
	require.Equal(t, []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"}, entry.AspectRatios)

	account := seedanceVideoTestAccount(model)
	account.Credentials["base_url"] = "https://zenveo.vip/v1/"
	account.Credentials["model_mapping"] = map[string]any{model: upstreamModel}
	result := &OpenAIForwardResult{}
	body, err := prepareZenVeoVideoCreate(account, []byte(`{"model":"zenveo-按条sd2.0-720","prompt":"waves","duration":5,"aspect_ratio":"21:9"}`), result)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"按条sd2.0-720","prompt":"waves","seconds":5,"ratio":"21:9","resolution":"720p"}`, string(body))
	require.Equal(t, model, result.BillingModel)
	require.Equal(t, upstreamModel, result.UpstreamModel)
}

func TestZenVeoStatusContentAndSettlement(t *testing.T) {
	a := zenTestAccount()
	up := &grokMediaContentUpstreamStub{}
	svc := OpenAIGatewayService{httpUpstream: up, accountRepo: &openAIRecordUsageAccountRepoStub{account: a}}
	task := relaySettlementFixture()
	task.Pending.Model = zenTestModel
	for _, tc := range []struct{ body, state string }{
		{`{"id":"vid_123","status":"completed"}`, "complete"},
		{`{"id":"vid_123","status":"in_progress","progress":100,"url":"https://temp.example"}`, "pending"},
		{`{"id":"vid_123","status":"completed","error":{"message":"failed"}}`, "failed"},
		{`{"id":"another","status":"completed"}`, ""},
	} {
		up.response = grokMediaContentStatusResponse(tc.body)
		state, err := svc.pollRelayVideoSettlement(context.Background(), task)
		require.Equal(t, tc.state, state)
		require.Equal(t, tc.state == "", err != nil)
		up.response = grokMediaContentStatusResponse(tc.body)
		c, w := grokMediaContentTestContext(http.MethodGet, "/v1/videos/vid_123", nil)
		result, err := svc.ForwardSeedanceVideo(context.Background(), c, a, SeedanceVideoEndpointStatus, task.TaskID, nil)
		if tc.state == "" {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, tc.state == "complete", result.VideoCount == 1)
		if tc.state == "complete" {
			require.Equal(t, "/v1/videos/vid_123/content", gjson.Get(w.Body.String(), "url").String())
		} else {
			require.False(t, gjson.Get(w.Body.String(), "url").Exists())
		}
	}
	up.response = grokMediaContentStatusResponse("test")
	up.response.Header.Set("Content-Type", "video/mp4")
	up.response.StatusCode = 206
	up.response.Header.Set("Content-Range", "bytes 0-3/8")
	up.response.ContentLength = 4
	c, w := grokMediaContentTestContext(http.MethodGet, "/v1/videos/vid_123/content", map[string]string{"Range": "bytes=0-3"})
	result, err := svc.ForwardSeedanceVideo(context.Background(), c, a, SeedanceVideoEndpointContent, task.TaskID, nil)
	require.NoError(t, err)
	require.Equal(t, "/v1/videos/vid_123/content", up.request.URL.Path)
	require.Equal(t, "bytes=0-3", up.request.Header.Get("Range"))
	require.Equal(t, 206, w.Code)
	require.Equal(t, "test", w.Body.String())
	require.False(t, result.VideoContentDelivered)
}

func zenH3TestAccount() *Account {
	a := zenTestAccount()
	a.Platform = PlatformMiniMax
	a.Credentials["base_url"] = "https://www.v6k.top"
	a.Credentials["model_mapping"] = map[string]any{"zenveo-h3-768": "H3-768", "zenveo-h3-2k": "H3-2K", zenTestModel: zenTestUpstream}
	return a
}

func TestZenVeoMiniMaxCatalogAndPricing(t *testing.T) {
	a := zenH3TestAccount()
	const mixed = `{"data":[{"id":"TTseadanco2.5-720"},{"id":"H3-768"},{"id":"H3-2K"},{"id":"minimax_h3-768p"},{"id":"grok-imagine-video"}]}`
	up := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse(mixed)}
	syncer := AccountTestService{cfg: &config.Config{}, httpUpstream: up}
	catalog, err := syncer.SyncUpstreamModelCatalog(context.Background(), a)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"zenveo-h3-768": "H3-768", "zenveo-h3-2k": "H3-2K"}, catalog.ModelMapping)
	up.response = grokMediaContentStatusResponse(mixed)
	seed, err := syncer.SyncUpstreamModelCatalog(context.Background(), zenTestAccount())
	require.NoError(t, err)
	require.Equal(t, map[string]string{zenTestModel: zenTestUpstream}, seed.ModelMapping)
	require.False(t, a.IsModelSupported(zenTestModel))
	require.False(t, IsSeedanceVideoModel("zenveo-h3-768"))
	require.True(t, a.IsModelSupported("zenveo-h3-2k"))
	id := int64(6)
	require.ElementsMatch(t, []string{"zenveo-h3-768", "zenveo-h3-2k"}, availableModelsFromAccounts([]Account{*a}, &id, PlatformMiniMax))
	rates := map[string]float64{"zenveo-h3-768": 0.20, "zenveo-h3-2k": 0.26}
	key := &APIKey{GroupID: &id, Group: &Group{ID: id, Platform: PlatformMiniMax, RateMultiplier: 1, VideoModelPrices: NormalizeVideoModelPrices(map[string]map[string]float64{MiniMaxH3PriceFamily: rates})}}
	svc := &OpenAIGatewayService{billingService: &BillingService{}}
	entries := CurrentMiniMaxCatalog().ZenVeoEntries
	require.Len(t, entries, 2)
	for _, e := range entries {
		q, err := svc.CreatorVideoPricing(context.Background(), key, 1, e.Model)
		require.NoError(t, err)
		require.Nil(t, q.Prices[e.Resolution][3])
		for d := 5; d <= 15; d++ {
			require.InDelta(t, rates[e.Model]*float64(d), *q.Prices[e.Resolution][d-1], 1e-9)
		}
	}
	for _, field := range []string{`"seconds":4`, `"seconds":16`, `"seconds":5,"duration":6`, `"resolution":"2K"`, `"videos":["https://v.example/clip"]`, `"images":["https://i.example/1","https://i.example/2","https://i.example/3","https://i.example/4","https://i.example/5","https://i.example/6"]`} {
		_, err := ParseMiniMaxH3Request([]byte(`{"model":"zenveo-h3-768","prompt":"waves",` + field + `}`))
		require.Error(t, err, field)
	}
}

func TestZenVeoMiniMaxVideoFlow(t *testing.T) {
	a := zenH3TestAccount()
	up := &grokMediaContentUpstreamStub{responses: []*http.Response{grokMediaContentStatusResponse(`{"url":"https://img.example/ref.png"}`), grokMediaContentStatusResponse(`{"id":"vid_123","status":"queued","model":"H3-2K"}`)}}
	svc := OpenAIGatewayService{httpUpstream: up, accountRepo: &openAIRecordUsageAccountRepoStub{account: a}}
	c, w := grokMediaContentTestContext(http.MethodPost, "/v1/videos", nil)
	ctx := context.Background()
	body := []byte(`{"model":"zenveo-h3-2k","resolution":"1440p","prompt":"waves","seconds":8,"aspect_ratio":"9:16","images":["data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="]}`)
	legacy := zenH3TestAccount()
	legacy.Credentials["base_url"] = "https://relay.example"
	_, err := svc.ForwardMiniMaxH3(ctx, c, legacy, MiniMaxH3EndpointCreate, "", body)
	require.Error(t, err)
	require.Empty(t, up.requests)
	result, err := svc.ForwardMiniMaxH3(ctx, c, a, MiniMaxH3EndpointCreate, "", body)
	require.NoError(t, err)
	require.Len(t, up.requests, 2)
	require.Equal(t, "/v1/media", up.requests[0].URL.Path)
	data, err := io.ReadAll(up.request.Body)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"H3-2K","prompt":"waves","seconds":8,"ratio":"9:16","images":["https://img.example/ref.png"]}`, string(data))
	require.Equal(t, "zenveo-h3-2k", result.BillingModel)
	require.Equal(t, "zenveo-h3-2k", gjson.Get(w.Body.String(), "model").String())
	require.Equal(t, MiniMaxH3TaskKey("vid_123"), result.ResponseID)
	task := relaySettlementFixture()
	task.TaskID = result.ResponseID
	task.Pending.Model = result.BillingModel
	const done = `{"id":"vid_123","status":"completed"}`
	up.response = grokMediaContentStatusResponse(done)
	state, err := svc.pollRelayVideoSettlement(ctx, task)
	require.NoError(t, err)
	require.Equal(t, "complete", state)
	up.response = grokMediaContentStatusResponse(done)
	c, w = grokMediaContentTestContext(http.MethodGet, "/v1/videos/vid_123", nil)
	result, err = svc.ForwardMiniMaxH3(ctx, c, a, MiniMaxH3EndpointStatus, task.TaskID, nil)
	require.NoError(t, err)
	require.Equal(t, 1, result.VideoCount)
	require.Equal(t, "/v1/videos/vid_123/content", gjson.Get(w.Body.String(), "url").String())
	up.response = grokMediaContentStatusResponse("test")
	up.response.StatusCode = 206
	up.response.ContentLength = 4
	up.response.Header.Set("Content-Range", "bytes 0-3/8")
	up.response.Header.Set("Content-Type", "video/mp4")
	c, w = grokMediaContentTestContext(http.MethodGet, "/v1/videos/vid_123/content", map[string]string{"Range": "bytes=0-3"})
	_, err = svc.ForwardMiniMaxH3(ctx, c, a, MiniMaxH3EndpointContent, task.TaskID, nil)
	require.NoError(t, err)
	require.Equal(t, "bytes=0-3", up.request.Header.Get("Range"))
	require.Equal(t, 206, w.Code)
	require.Equal(t, "test", w.Body.String())
}
