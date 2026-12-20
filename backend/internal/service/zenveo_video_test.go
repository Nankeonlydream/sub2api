//go:build unit

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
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

func TestZenVeoContentProxiesSignedVideoOnly(t *testing.T) {
	const location = "https://0123456789abcdef0123456789abcdef.r2.cloudflarestorage.com/video?sig=private"
	for _, tc := range []struct {
		name, location, kind, header string
		status                       int
		wantError                    bool
	}{
		{"complete", location, "video/mp4", "", 200, false},
		{"range", location, "video/mp4", "bytes=0-3", 206, false},
		{"unexpected partial", location, "video/mp4", "", 206, true},
		{"expired", location, "text/html", "", 403, true},
		{"second redirect", location, "video/mp4", "", 302, true},
		{"invalid body", location, "application/json", "", 200, true},
		{"untrusted", "https://example.com/file", "video/mp4", "", 0, true},
		{"private", "https://127.0.0.1/file", "video/mp4", "", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse("")}
			up.response.StatusCode = 307
			up.response.Header.Set("Location", tc.location)
			svc := OpenAIGatewayService{httpUpstream: up}
			relay := zenVeoVideoRelay
			client := NewVideoTaskMediaClient()
			calls := 0
			client.Transport = videoMediaRoundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				require.Equal(t, location, r.URL.String())
				require.Equal(t, tc.header, r.Header.Get("Range"))
				for _, h := range []string{"Cookie", "Authorization", "X-Sub2API-Creator"} {
					require.Empty(t, r.Header.Get(h))
				}
				resp := grokMediaContentStatusResponse("data")
				resp.StatusCode = tc.status
				resp.ContentLength = 4
				resp.Header.Set("Content-Type", tc.kind)
				if tc.status == 302 {
					resp.Header.Set("Location", "https://elsewhere.example")
				}
				if tc.status == 206 {
					resp.Header.Set("Content-Range", "bytes 0-3/8")
				}
				return resp, nil
			})
			relay.StreamRedirect = func(ctx context.Context, c *gin.Context, loc string) (bool, error) {
				return streamZenVeoContent(ctx, c, loc, client)
			}
			c, w := grokMediaContentTestContext(http.MethodGet, "/v1/videos/vid_123/content", map[string]string{"Range": tc.header, "Authorization": "Bearer client", "X-Sub2API-Creator": "video", "Cookie": "client"})
			res, err := svc.forwardOpenAIVideosRelay(context.Background(), c, relay, zenTestAccount(), SeedanceVideoEndpointContent, "seedance-video:vid_123", nil)
			require.Equal(t, tc.status != 0, calls == 1)
			require.Empty(t, w.Header().Get("Location"))
			require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
			if tc.wantError {
				require.Error(t, err)
				require.NotContains(t, err.Error(), "sig=")
				require.Nil(t, res)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.status, w.Code)
			require.Equal(t, "data", w.Body.String())
			require.Equal(t, tc.status == 200, res.VideoContentDelivered)
		})
	}
}

func TestZenVeoReferenceMediaRelay(t *testing.T) {
	// Signatures from locally generated MP4 and WAV files.
	const video = "data:video/mp4;base64,AAAAIGZ0eXBpc29tAAACAGlzb21pc28yYXZjMW1wNDEAAAAIZnJlZQAAA2RtZGF0"
	const audio = "data:audio/wav;base64,UklGRhaKAABXQVZFZm10IBAAAAABAAEARKwAAIhYAQACABAATElTVBoAAABJTkZP"
	const image = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	const prefix = `{"model":"` + zenTestModel + `","prompt":"test","seconds":6,"images":["` + image + `"],`
	body := []byte(prefix + `"videos":["` + video + `"],"audios":["` + audio + `"]}`)
	up := &grokMediaContentUpstreamStub{responses: []*http.Response{
		grokMediaContentStatusResponse(`{"url":"https://cdn.example/1"}`),
		grokMediaContentStatusResponse(`{"url":"https://cdn.example/2"}`),
		grokMediaContentStatusResponse(`{"url":"https://cdn.example/3"}`),
		grokMediaContentStatusResponse(`{"id":"test","status":"queued"}`),
	}}
	send := func(payload []byte) error {
		c, _ := grokMediaContentTestContext(http.MethodPost, "/v1/videos", nil)
		svc := OpenAIGatewayService{httpUpstream: up}
		_, err := svc.ForwardSeedanceVideo(context.Background(), c, zenTestAccount(), SeedanceVideoEndpointCreate, "", payload)
		return err
	}
	require.NoError(t, send(body))
	require.Len(t, up.requests, 4)
	data, err := io.ReadAll(up.request.Body)
	require.NoError(t, err)
	for i, tt := range []struct{ field, mime, ext, url string }{
		{"images", "image/png", ".png", "https://cdn.example/1"},
		{"videos", "video/mp4", ".mp4", "https://cdn.example/2"},
		{"audios", "audio/wav", ".wav", "https://cdn.example/3"},
	} {
		r := up.requests[i]
		require.Equal(t, "/v1/media", r.URL.Path)
		f, h, err := r.FormFile("file")
		require.NoError(t, err)
		require.NoError(t, f.Close())
		require.Equal(t, "reference"+tt.ext, h.Filename)
		require.Equal(t, tt.mime, h.Header.Get("Content-Type"))
		require.Equal(t, tt.url, gjson.GetBytes(data, tt.field+".0").String())
	}
	require.NotContains(t, string(data), "base64")
	up = &grokMediaContentUpstreamStub{}
	for _, invalid := range []string{
		`"audios":["` + video + `"]`,
		`"videos":["data:video/mp4;base64,UklGRhaKAABXQVZFZm10IBAAAAABAAEARKwAAIhYAQACABAATElTVBoAAABJTkZP"]`,
		`"audios":["data:audio/wav;base64,AAAA"]`,
		`"videos":[` + strings.Repeat(`"https://cdn.example/1",`, 10) + `"https://cdn.example/2"]`,
	} {
		require.Error(t, send([]byte(prefix+invalid+"}")))
		require.Empty(t, up.requests)
	}
	up.response = grokMediaContentStatusResponse(`{"error":"failed"}`)
	require.ErrorIs(t, send(body), ErrZenVeoReferenceUpload)
	require.Len(t, up.requests, 1)
	require.Equal(t, "/v1/media", up.request.URL.Path)
	entries, err := json.Marshal(CurrentSeedanceCatalog().ZenVeoEntries)
	require.NoError(t, err)
	require.NotContains(t, string(entries), "upstream_model")
	require.Contains(t, string(entries), "max_reference_videos")
	require.Contains(t, string(entries), "max_reference_audios")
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
	require.Equal(t, []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9", "9:21"}, entry.AspectRatios)

	account := seedanceVideoTestAccount(model)
	account.Credentials["base_url"] = "https://zenveo.vip/v1/"
	account.Credentials["model_mapping"] = map[string]any{model: upstreamModel}
	result := &OpenAIForwardResult{}
	body, err := prepareZenVeoVideoCreate(account, []byte(`{"model":"zenveo-按条sd2.0-720","prompt":"waves","duration":5,"aspect_ratio":"21:9"}`), result)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"按条sd2.0-720","prompt":"waves","seconds":5,"ratio":"21:9","resolution":"720p"}`, string(body))
	body, err = prepareZenVeoVideoCreate(account, []byte(`{"model":"zenveo-按条sd2.0-720","prompt":"waves","duration":5,"aspect_ratio":"9:21"}`), result)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"按条sd2.0-720","prompt":"waves","seconds":5,"ratio":"9:21","resolution":"720p"}`, string(body))
	require.Equal(t, model, result.BillingModel)
	require.Equal(t, upstreamModel, result.UpstreamModel)
}
