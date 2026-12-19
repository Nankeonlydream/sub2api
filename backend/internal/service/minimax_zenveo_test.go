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

func TestMiniMaxZenVeoVideo(t *testing.T) {
	const model = "minimax-h3-zen-h3-2k"
	entry := MiniMaxCatalogEntry{Model: model, UpstreamModel: "H3-2K", Name: "MiniMax H3", Resolution: "2K", MinSeconds: 5, MaxSeconds: 15, MaxReferenceImages: 9, MaxReferenceVideos: 3, MaxReferenceAudios: 3, AspectRatios: []string{"16:9", "9:16"}}
	entries, err := NormalizeMiniMaxCatalog([]MiniMaxCatalogEntry{entry})
	require.NoError(t, err)
	defer activeMiniMaxCatalog.Store(activeMiniMaxCatalog.Load())
	applyMiniMaxCatalogState(MiniMaxCatalogState{Customized: true, Entries: entries})
	require.False(t, IsSeedanceVideoModel(model))
	require.False(t, zenTestAccount().IsModelSupported(model))
	a := miniMaxH3TestAccount()
	a.Credentials["model_mapping"] = map[string]any{model: "H3-2K"}
	require.False(t, a.IsModelSupported(model))
	a.Credentials["base_url"] = "https://www.v6k.top"
	require.True(t, a.IsModelSupported(model))
	require.False(t, a.IsModelSupported(zenTestModel))
	require.False(t, a.IsModelSupported("H3-2K"))
	up := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse(`{"data":[{"id":"H3-2K"},{"id":"TTseadanco2.5-720"}]}`)}
	catalog, err := (&AccountTestService{cfg: &config.Config{}, httpUpstream: up}).SyncUpstreamModelCatalog(context.Background(), a)
	require.NoError(t, err)
	require.Equal(t, map[string]string{model: "H3-2K"}, catalog.ModelMapping)
	body := []byte(`{"model":"minimax-h3-zen-h3-2k","prompt":"waves","seconds":6,"aspect_ratio":"9:16","images":["https://media.example/i.png"],"videos":["https://media.example/v.mp4"],"audios":["https://media.example/a.mp3"]}`)
	up.response = grokMediaContentStatusResponse(`{"id":"v1","model":"H3-2K","status":"queued"}`)
	svc := OpenAIGatewayService{httpUpstream: up, accountRepo: &openAIRecordUsageAccountRepoStub{account: a}}
	c, w := grokMediaContentTestContext(http.MethodPost, "/v1/videos", nil)
	result, err := svc.ForwardMiniMaxH3(context.Background(), c, a, MiniMaxH3EndpointCreate, "", body)
	require.NoError(t, err)
	require.Equal(t, "https://www.v6k.top/v1/videos", up.request.URL.String())
	data, err := io.ReadAll(up.request.Body)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"H3-2K","prompt":"waves","seconds":6,"resolution":"2K","ratio":"9:16","images":["https://media.example/i.png"],"videos":["https://media.example/v.mp4"],"audios":["https://media.example/a.mp3"]}`, string(data))
	require.Equal(t, model, gjson.Get(w.Body.String(), "model").String())
	require.Equal(t, model, result.BillingModel)
	require.Equal(t, "minimax-h3:v1", result.ResponseID)
	require.Zero(t, result.VideoCount)
	task := relaySettlementFixture()
	task.TaskID = result.ResponseID
	task.Pending.Model = model
	up.response = grokMediaContentStatusResponse(`{"id":"v1","status":"completed"}`)
	state, err := svc.pollRelayVideoSettlement(context.Background(), task)
	require.NoError(t, err)
	require.Equal(t, "complete", state)
	require.Equal(t, "/v1/videos/v1", up.request.URL.Path)
	require.True(t, miniMaxRelayForAccount(a).DirectContent)
	for _, field := range []string{`"n":2`, `"duration_seconds":8`, `"resolution":"768p"`, `"ratio":"1:1"`, `"videos":["https://a.com/1","https://a.com/2","https://a.com/3","https://a.com/4"]`} {
		_, err = ParseMiniMaxH3Request([]byte(`{"model":"minimax-h3-zen-h3-2k","prompt":"waves","seconds":6,` + field + `}`))
		require.Error(t, err, field)
	}
	for _, rate := range []float64{0, .26} {
		quote, err := QuoteMiniMaxH3Model(map[string]map[string]float64{MiniMaxH3PriceFamily: {model: rate}}, model, 6)
		if rate == 0 {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
			require.InDelta(t, 1.56, quote, 1e-9)
		}
	}
	entry.MaxReferenceVideos = 11
	_, err = NormalizeMiniMaxCatalog([]MiniMaxCatalogEntry{entry})
	require.Error(t, err)
}
