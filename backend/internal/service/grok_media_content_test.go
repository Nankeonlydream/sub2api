//go:build unit

package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type grokMediaContentUpstreamStub struct {
	request   *http.Request
	requests  []*http.Request
	response  *http.Response
	responses []*http.Response
}

func (s *grokMediaContentUpstreamStub) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	s.request = req
	s.requests = append(s.requests, req)
	if len(s.responses) > 0 {
		resp := s.responses[0]
		s.responses = s.responses[1:]
		return resp, nil
	}
	return s.response, nil
}

func (s *grokMediaContentUpstreamStub) DoWithTLS(req *http.Request, proxyURL string, accountID int64, accountConcurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return s.Do(req, proxyURL, accountID, accountConcurrency)
}

func grokMediaContentTestAccount() *Account {
	return &Account{
		ID:       9,
		Platform: PlatformGrok,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":  "upstream-key",
			"base_url": "https://relay.example/v1",
		},
	}
}

func grokMediaContentTestContext(method, target string, headers map[string]string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(method, target, nil)
	for name, value := range headers {
		c.Request.Header.Set(name, value)
	}
	return c, recorder
}

func grokMediaContentStatusResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestForwardGrokMediaImagesPreservesRelayPixelSizeAndBillsRequestedResolution(t *testing.T) {
	for _, endpoint := range []GrokMediaEndpoint{GrokMediaEndpointImagesGenerations, GrokMediaEndpointImagesEdits} {
		for _, baseURL := range []string{"https://relay.example/v1", "https://api.x.ai/v1", "https://us-west-2.api.x.ai/v1"} {
			t.Run(string(endpoint)+"/"+baseURL, func(t *testing.T) {
				encoded := encodeOpenAIImageTestPNG(t, 1248, 832)
				upstream := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse(fmt.Sprintf(`{"data":[{"b64_json":%q,"size":"1K"}]}`, encoded))}
				account := grokMediaContentTestAccount()
				account.Credentials["base_url"] = baseURL
				svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
				c, _ := grokMediaContentTestContext(http.MethodPost, "https://local.example/v1/images/generations", nil)
				result, err := svc.ForwardGrokMedia(context.Background(), c, account, endpoint, "", []byte(`{"model":"grok-imagine-image-2.0","prompt":"test","size":"1024x688","resolution":"1k","aspect_ratio":"3:2"}`), "application/json")
				require.NoError(t, err)
				forwarded, err := io.ReadAll(upstream.request.Body)
				require.NoError(t, err)
				require.Equal(t, "1k", gjson.GetBytes(forwarded, "resolution").String())
				require.Equal(t, "3:2", gjson.GetBytes(forwarded, "aspect_ratio").String())
				if baseURL == "https://relay.example/v1" {
					require.Equal(t, "1024x688", gjson.GetBytes(forwarded, "size").String())
				} else {
					require.False(t, gjson.GetBytes(forwarded, "size").Exists())
				}
				require.Equal(t, "1024x688", result.ImageInputSize)
				require.Equal(t, []string{"1248x832"}, result.ImageOutputSizes)
				ApplyOpenAIImageBillingResolution(result)
				require.Equal(t, ImageBillingSize1K, result.ImageSize)
				require.Equal(t, ImageSizeSourceInput, result.ImageSizeSource)
				require.Equal(t, "1248x832", result.ImageOutputSize)
				require.Nil(t, result.ImageSizeBreakdown)
			})
		}
	}
}

func TestForwardGrokMediaImagesCompatibleAccountKeepsRequestedBillingTier(t *testing.T) {
	for _, tier := range []string{"1k", "2k"} {
		for _, multipartBody := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/multipart=%t", tier, multipartBody), func(t *testing.T) {
				body := []byte(fmt.Sprintf(`{"model":"grok-imagine-image-2.0","prompt":"test","size":"1024x688","resolution":%q}`, tier))
				contentType := "application/json"
				path := "/v1/images/generations"
				if multipartBody {
					var buffer bytes.Buffer
					writer := multipart.NewWriter(&buffer)
					require.NoError(t, writer.WriteField("model", "grok-imagine-image-2.0"))
					require.NoError(t, writer.WriteField("prompt", "test"))
					require.NoError(t, writer.WriteField("size", "1024x688"))
					require.NoError(t, writer.WriteField("resolution", tier))
					part, err := writer.CreateFormFile("image", "reference.png")
					require.NoError(t, err)
					_, err = part.Write([]byte{137, 80, 78, 71, 13, 10, 26, 10})
					require.NoError(t, err)
					require.NoError(t, writer.Close())
					body, contentType, path = buffer.Bytes(), writer.FormDataContentType(), "/v1/images/edits"
				}
				upstream := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse(`{"data":[{"url":"https://image.example/test.png","size":"1248x832"}]}`)}
				svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
				c, _ := grokMediaContentTestContext(http.MethodPost, "https://local.example"+path, nil)
				c.Request.Header.Set("Content-Type", contentType)
				parsed, err := svc.ParseOpenAIImagesRequest(c, body)
				require.NoError(t, err)
				account := &Account{ID: 9, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test-key", "base_url": "https://relay.example/v1"}}
				result, err := svc.ForwardImages(context.Background(), c, account, body, parsed, "")
				require.NoError(t, err)
				require.Equal(t, tier, result.ImageRequestedResolution)
				ApplyOpenAIImageBillingResolution(result)
				require.Equal(t, strings.ToUpper(tier), result.ImageSize)
				require.Equal(t, "1248x832", result.ImageOutputSize)
				require.Equal(t, ImageSizeSourceInput, result.ImageSizeSource)
			})
		}
	}
}

func TestForwardGrokMediaContentUsesUpstreamCredentialAndStreamsRange(t *testing.T) {
	upstream := &grokMediaContentUpstreamStub{
		responses: []*http.Response{grokMediaContentStatusResponse(`{"status":"completed"}`), {
			StatusCode: http.StatusPartialContent,
			Header: http.Header{
				"Content-Type":   []string{"video/mp4"},
				"Content-Length": []string{"13"},
				"Content-Range":  []string{"bytes 0-12/100"},
				"Accept-Ranges":  []string{"bytes"},
				"Content-Disposition": []string{
					`attachment; filename="task-1.mp4"`,
				},
			},
			Body: io.NopCloser(strings.NewReader("video-payload")),
		}},
	}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	c, recorder := grokMediaContentTestContext(http.MethodGet, "https://api.example/v1/videos/task-1/content", map[string]string{
		"Range": "bytes=0-12",
	})

	result, err := svc.ForwardGrokMedia(
		context.Background(), c, grokMediaContentTestAccount(),
		GrokMediaEndpointVideoContent, "task-1", nil, "",
	)

	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, http.StatusPartialContent, recorder.Code)
	require.Equal(t, "video-payload", recorder.Body.String())
	require.Len(t, upstream.requests, 2)
	require.Equal(t, "https://relay.example/v1/videos/task-1", upstream.requests[0].URL.String())
	require.Equal(t, "Bearer upstream-key", upstream.requests[0].Header.Get("Authorization"))
	require.Equal(t, "https://relay.example/v1/videos/task-1/content", upstream.requests[1].URL.String())
	require.Equal(t, "Bearer upstream-key", upstream.requests[1].Header.Get("Authorization"))
	require.Equal(t, "bytes=0-12", upstream.requests[1].Header.Get("Range"))
	require.Equal(t, "*/*", upstream.requests[1].Header.Get("Accept"))
	require.Equal(t, "video/mp4", recorder.Header().Get("Content-Type"))
	require.Equal(t, "13", recorder.Header().Get("Content-Length"))
	require.Equal(t, "bytes 0-12/100", recorder.Header().Get("Content-Range"))
	require.Equal(t, "bytes", recorder.Header().Get("Accept-Ranges"))
	require.Equal(t, `attachment; filename="task-1.mp4"`, recorder.Header().Get("Content-Disposition"))
	require.True(t, IsResponseCommitted(c))
}

func TestForwardGrokMediaContentStreamsFullResponseWithSafeDefaults(t *testing.T) {
	upstream := &grokMediaContentUpstreamStub{
		responses: []*http.Response{grokMediaContentStatusResponse(`{"status":"completed"}`), {
			StatusCode:    http.StatusOK,
			Header:        http.Header{"Set-Cookie": []string{"secret=upstream"}, "X-Upstream-Secret": []string{"hidden"}},
			Body:          io.NopCloser(strings.NewReader("full-video")),
			ContentLength: -1,
		}},
	}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	c, recorder := grokMediaContentTestContext(http.MethodGet, "https://api.example/v1/videos/task-1/content", nil)

	_, err := svc.ForwardGrokMedia(
		context.Background(), c, grokMediaContentTestAccount(),
		GrokMediaEndpointVideoContent, "task-1", nil, "",
	)

	require.NoError(t, err)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, "full-video", recorder.Body.String())
	require.Len(t, upstream.requests, 2)
	require.Empty(t, upstream.requests[1].Header.Get("Range"))
	require.Equal(t, "application/octet-stream", recorder.Header().Get("Content-Type"))
	require.Empty(t, recorder.Header().Get("Content-Length"))
	require.Empty(t, recorder.Header().Get("Set-Cookie"))
	require.Empty(t, recorder.Header().Get("X-Upstream-Secret"))
	require.True(t, IsResponseCommitted(c))
}

func TestForwardGrokMediaContentPreservesRangeNotSatisfiable(t *testing.T) {
	upstream := &grokMediaContentUpstreamStub{
		responses: []*http.Response{grokMediaContentStatusResponse(`{"status":"completed"}`), {
			StatusCode: http.StatusRequestedRangeNotSatisfiable,
			Header: http.Header{
				"Content-Type":   []string{"text/plain"},
				"Content-Length": []string{"11"},
				"Content-Range":  []string{"bytes */100"},
				"Accept-Ranges":  []string{"bytes"},
			},
			Body: io.NopCloser(strings.NewReader("bad-range!!")),
		}},
	}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	c, recorder := grokMediaContentTestContext(http.MethodGet, "https://api.example/v1/videos/task-1/content", map[string]string{
		"Range": "bytes=500-600",
	})

	_, err := svc.ForwardGrokMedia(
		context.Background(), c, grokMediaContentTestAccount(),
		GrokMediaEndpointVideoContent, "task-1", nil, "",
	)

	require.NoError(t, err)
	require.Equal(t, http.StatusRequestedRangeNotSatisfiable, recorder.Code)
	require.Equal(t, "bad-range!!", recorder.Body.String())
	require.Len(t, upstream.requests, 2)
	require.Equal(t, "bytes=500-600", upstream.requests[1].Header.Get("Range"))
	require.Equal(t, "bytes */100", recorder.Header().Get("Content-Range"))
	require.Equal(t, "bytes", recorder.Header().Get("Accept-Ranges"))
	require.True(t, IsResponseCommitted(c))
}

func TestForwardGrokMediaContentDoesNotBillFailedDelivery(t *testing.T) {
	for _, tc := range []struct {
		name, contentType, body string
		status, expectedLength  int
		readError               bool
	}{
		{name: "empty", contentType: "video/mp4", status: http.StatusOK},
		{name: "json error", contentType: "application/json", body: `{"error":"render failed"}`, status: http.StatusOK},
		{name: "html error", contentType: "text/html", body: "upstream unavailable", status: http.StatusOK},
		{name: "truncated", contentType: "video/mp4", body: "short", status: http.StatusOK, expectedLength: 100},
		{name: "unexpected partial", contentType: "video/mp4", body: "short", status: http.StatusPartialContent},
		{name: "interrupted body", contentType: "video/mp4", body: "partial", status: http.StatusOK, readError: true},
		{name: "http error", contentType: "application/json", body: `{"error":"download failed"}`, status: http.StatusBadGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content := io.Reader(strings.NewReader(tc.body))
			if tc.readError {
				content = io.MultiReader(content, iotest.ErrReader(io.ErrUnexpectedEOF))
			}
			upstream := &grokMediaContentUpstreamStub{responses: []*http.Response{
				grokMediaContentStatusResponse(`{"status":"done","video":{"url":"https://vidgen.x.ai/task.mp4","duration":8}}`),
				{StatusCode: tc.status, Header: http.Header{"Content-Type": []string{tc.contentType}},
					Body: io.NopCloser(content), ContentLength: int64(tc.expectedLength)},
			}}
			svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
			c, _ := grokMediaContentTestContext(http.MethodGet, "https://api.example/v1/videos/task/content", nil)
			result, err := svc.ForwardGrokMedia(context.Background(), c, grokMediaContentTestAccount(), GrokMediaEndpointVideoContent, "task", nil, "")
			require.Error(t, err)
			require.Nil(t, result, "failed delivery must not reach usage billing")
		})
	}
}

func TestForwardGrokMediaContentMarksFullDeliveryForBilling(t *testing.T) {
	upstream := &grokMediaContentUpstreamStub{responses: []*http.Response{
		grokMediaContentStatusResponse(`{"status":"done","video":{"url":"https://vidgen.x.ai/task.mp4","duration":8}}`),
		{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"video/mp4"}},
			Body: io.NopCloser(strings.NewReader("full-video")), ContentLength: 10},
	}}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	c, recorder := grokMediaContentTestContext(http.MethodGet, "https://api.example/v1/videos/task/content", nil)
	result, err := svc.ForwardGrokMedia(context.Background(), c, grokMediaContentTestAccount(), GrokMediaEndpointVideoContent, "task", nil, "")
	require.NoError(t, err)
	require.Equal(t, "full-video", recorder.Body.String())
	require.Equal(t, 1, result.VideoCount)
	require.True(t, result.VideoContentDelivered)
}

func TestForwardGrokMediaContentRangeErrorDoesNotBill(t *testing.T) {
	upstream := &grokMediaContentUpstreamStub{responses: []*http.Response{
		grokMediaContentStatusResponse(`{"status":"done","video":{"url":"https://vidgen.x.ai/task.mp4","duration":8}}`),
		{StatusCode: http.StatusRequestedRangeNotSatisfiable, Header: http.Header{"Content-Type": []string{"text/plain"}},
			Body: io.NopCloser(strings.NewReader("bad range"))},
	}}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	c, recorder := grokMediaContentTestContext(http.MethodGet, "https://api.example/v1/videos/task/content", map[string]string{"Range": "bytes=500-600"})
	result, err := svc.ForwardGrokMedia(context.Background(), c, grokMediaContentTestAccount(), GrokMediaEndpointVideoContent, "task", nil, "")
	require.NoError(t, err)
	require.Equal(t, http.StatusRequestedRangeNotSatisfiable, recorder.Code)
	require.Zero(t, result.VideoCount)
	require.False(t, result.VideoContentDelivered)
}

func TestForwardGrokMediaContentFetchesValidatedSignedURLWithoutCredentials(t *testing.T) {
	upstream := &grokMediaContentUpstreamStub{
		responses: []*http.Response{
			grokMediaContentStatusResponse(`{"status":"done","video":{"url":"https://vidgen.x.ai/signed-token/xai-video-task-1.mp4"}}`),
			{
				StatusCode: http.StatusPartialContent,
				Header: http.Header{
					"Content-Type":   []string{"video/mp4"},
					"Content-Length": []string{"13"},
					"Content-Range":  []string{"bytes 0-12/100"},
				},
				Body: io.NopCloser(strings.NewReader("video-payload")),
			},
		},
	}
	account := grokMediaContentTestAccount()
	account.Credentials[credKeyHeaderOverrideEnabled] = true
	account.Credentials[credKeyHeaderOverrides] = map[string]any{"user-agent": "private-agent"}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	c, recorder := grokMediaContentTestContext(http.MethodGet, "https://api.example/v1/videos/task-1/content", map[string]string{
		"Range": "bytes=0-12",
	})

	_, err := svc.ForwardGrokMedia(
		context.Background(), c, account,
		GrokMediaEndpointVideoContent, "task-1", nil, "",
	)

	require.NoError(t, err)
	require.Equal(t, http.StatusPartialContent, recorder.Code)
	require.Equal(t, "video-payload", recorder.Body.String())
	require.Len(t, upstream.requests, 2)
	require.Equal(t, "https://relay.example/v1/videos/task-1", upstream.requests[0].URL.String())
	require.Equal(t, "Bearer upstream-key", upstream.requests[0].Header.Get("Authorization"))
	require.Equal(t, "private-agent", upstream.requests[0].Header.Get("User-Agent"))
	require.True(t, HTTPUpstreamRedirectsDisabled(upstream.requests[0].Context()))
	require.Equal(t, "https://vidgen.x.ai/signed-token/xai-video-task-1.mp4", upstream.requests[1].URL.String())
	require.Empty(t, upstream.requests[1].Header.Get("Authorization"))
	require.Empty(t, upstream.requests[1].Header.Get("User-Agent"))
	require.Equal(t, "bytes=0-12", upstream.requests[1].Header.Get("Range"))
	require.True(t, HTTPUpstreamRedirectsDisabled(upstream.requests[1].Context()))
}

func TestForwardGrokMediaContentFollowsAuthenticatedSub2APIRelay(t *testing.T) {
	for _, statusURL := range []string{
		`/v1/videos/task-1/content`,
		`https://relay.example/v1/videos/task-1/content`,
	} {
		t.Run(statusURL, func(t *testing.T) {
			upstream := &grokMediaContentUpstreamStub{
				responses: []*http.Response{
					grokMediaContentStatusResponse(`{"status":"completed","video":{"url":"` + statusURL + `"}}`),
					{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"video/mp4"}},
						Body:       io.NopCloser(strings.NewReader("video-payload")),
					},
				},
			}
			svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
			c, recorder := grokMediaContentTestContext(http.MethodGet, "https://api.example/v1/videos/task-1/content", nil)

			_, err := svc.ForwardGrokMedia(
				context.Background(), c, grokMediaContentTestAccount(),
				GrokMediaEndpointVideoContent, "task-1", nil, "",
			)

			require.NoError(t, err)
			require.Equal(t, http.StatusOK, recorder.Code)
			require.Equal(t, "video-payload", recorder.Body.String())
			require.Len(t, upstream.requests, 2)
			require.Equal(t, "https://relay.example/v1/videos/task-1/content", upstream.requests[1].URL.String())
			require.Equal(t, "Bearer upstream-key", upstream.requests[1].Header.Get("Authorization"))
		})
	}
}

func TestForwardGrokMediaContentRejectsUntrustedSignedURL(t *testing.T) {
	upstream := &grokMediaContentUpstreamStub{
		responses: []*http.Response{
			grokMediaContentStatusResponse(`{"status":"done","video":{"url":"http://169.` + `254.169.254/latest/meta-data"}}`),
		},
	}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	c, _ := grokMediaContentTestContext(http.MethodGet, "https://api.example/v1/videos/task-1/content", nil)

	_, err := svc.ForwardGrokMedia(
		context.Background(), c, grokMediaContentTestAccount(),
		GrokMediaEndpointVideoContent, "task-1", nil, "",
	)

	require.ErrorContains(t, err, "unsupported video content URL")
	require.Len(t, upstream.requests, 1)
}

func TestForwardCompatibleGrokVideoStatusKeepsOutputBehindContentRoute(t *testing.T) {
	upstream := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse(`{"id":"request-1","object":"video","status":"completed","model":"grok-imagine-video","video_url":"https://media.example/output.mp4","metadata":{"url":"https://relay.example/v1/videos/generations/request-1/content"}}`)}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	c, recorder := grokMediaContentTestContext(http.MethodGet, "https://api.example/v1/videos/request-1", nil)
	result, err := svc.ForwardGrokMedia(context.Background(), c, grokMediaContentTestAccount(), GrokMediaEndpointVideoStatus, "request-1", nil, "")
	require.NoError(t, err)
	require.Equal(t, 1, result.VideoCount)
	require.Equal(t, "request-1", result.ResponseID)
	for _, field := range []string{"video.url", "video_url", "metadata.url"} {
		require.Equal(t, "/v1/videos/request-1/content", gjson.Get(recorder.Body.String(), field).String())
	}
	require.Equal(t, "completed", gjson.Get(recorder.Body.String(), "status").String())
	require.NotContains(t, recorder.Body.String(), "media.example")
	require.NotContains(t, recorder.Body.String(), "relay.example")
}

func TestForwardCompatibleGrokVideoContentUsesConfiguredAccount(t *testing.T) {
	upstream := &grokMediaContentUpstreamStub{responses: []*http.Response{
		grokMediaContentStatusResponse(`{"id":"task-1","object":"video","status":"completed","model":"grok-imagine-video","video_url":"https://media.example/output.mp4","metadata":{"url":"https://relay.example/v1/videos/generations/task-1/content"}}`),
		{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"video/mp4"}}, Body: io.NopCloser(strings.NewReader("video-payload"))},
	}}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	c, recorder := grokMediaContentTestContext(http.MethodGet, "https://api.example/v1/videos/task-1/content", nil)
	result, err := svc.ForwardGrokMedia(context.Background(), c, grokMediaContentTestAccount(), GrokMediaEndpointVideoContent, "task-1", nil, "")
	require.NoError(t, err)
	require.Equal(t, "video-payload", recorder.Body.String())
	require.Equal(t, 1, result.VideoCount)
	require.Len(t, upstream.requests, 2)
	require.Equal(t, "https://relay.example/v1/videos/task-1/content", upstream.requests[1].URL.String())
	require.Equal(t, "Bearer upstream-key", upstream.requests[1].Header.Get("Authorization"))
}

func TestGrokMediaSignedVideoContentURLRejectsDeceptiveOrigins(t *testing.T) {
	for _, rawURL := range []string{
		"https://vidgen.x.ai.attacker.invalid/video.mp4",
		"https://vidgen.x.ai" + "@attacker.invalid/video.mp4",
		"https://vidgen.x.ai:444/video.mp4",
		"http://vidgen.x.ai/video.mp4",
	} {
		t.Run(rawURL, func(t *testing.T) {
			_, err := grokMediaSignedVideoContentURL([]byte(`{"video":{"url":"`+rawURL+`"}}`), "task-1")
			require.ErrorContains(t, err, "unsupported video content URL")
		})
	}
}

func TestGrokMediaSignedVideoContentURLRejectsDifferentRelayTask(t *testing.T) {
	_, err := grokMediaSignedVideoContentURL(
		[]byte(`{"video":{"url":"/v1/videos/task-2/content"}}`),
		"task-1",
	)

	require.ErrorContains(t, err, "unsupported video content URL")
}

func TestForwardGrokVideoStatusRewritesOnlyProtectedContentURL(t *testing.T) {
	statusBody := `{"id":"task-1","status":"completed","url":"https://relay.example/v1/videos/task-1/content","download_url":"/v1/videos/task-1/content","video_url":"https://vidgen.x.ai/task-1.mp4","counter":9007199254740993}`
	upstream := &grokMediaContentUpstreamStub{
		response: &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(statusBody)),
		},
	}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	c, recorder := grokMediaContentTestContext(http.MethodGet, "https://api.example/v1/videos/task-1", map[string]string{
		"X-Forwarded-Host":  "malicious.invalid",
		"X-Forwarded-Proto": "https",
	})

	_, err := svc.ForwardGrokMedia(
		context.Background(), c, grokMediaContentTestAccount(),
		GrokMediaEndpointVideoStatus, "task-1", nil, "",
	)

	require.NoError(t, err)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, "/v1/videos/task-1/content", gjson.Get(recorder.Body.String(), "url").String())
	require.Equal(t, "/v1/videos/task-1/content", gjson.Get(recorder.Body.String(), "download_url").String())
	require.Equal(t, "https://vidgen.x.ai/task-1.mp4", gjson.Get(recorder.Body.String(), "video_url").String())
	require.Equal(t, "9007199254740993", gjson.Get(recorder.Body.String(), "counter").String())
	require.NotContains(t, recorder.Body.String(), "malicious.invalid")
}

type grokVideoSourceURLSettingRepoStub struct {
	grokBaseURLSettingRepoStub
	lookups int
}

func (r *grokVideoSourceURLSettingRepoStub) GetValue(ctx context.Context, key string) (string, error) {
	r.lookups++
	return r.grokBaseURLSettingRepoStub.GetValue(ctx, key)
}

func forwardGrokVideoStatusForSourceURLTest(t *testing.T, settings map[string]string, statusBody string) (string, *grokVideoSourceURLSettingRepoStub) {
	t.Helper()
	upstream := &grokMediaContentUpstreamStub{response: grokMediaContentStatusResponse(statusBody)}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	var repo *grokVideoSourceURLSettingRepoStub
	if settings != nil {
		repo = &grokVideoSourceURLSettingRepoStub{grokBaseURLSettingRepoStub: grokBaseURLSettingRepoStub{values: settings}}
		svc.settingService = NewSettingService(repo, nil)
	}
	c, recorder := grokMediaContentTestContext(http.MethodGet, "https://api.example/v1/videos/request-1", nil)

	_, err := svc.ForwardGrokMedia(
		context.Background(), c, grokMediaContentTestAccount(),
		GrokMediaEndpointVideoStatus, "request-1", nil, "",
	)

	require.NoError(t, err)
	require.Equal(t, http.StatusOK, recorder.Code)
	return recorder.Body.String(), repo
}

func TestForwardGrokVideoStatusAddsSourceURLWhenEnabled(t *testing.T) {
	body, _ := forwardGrokVideoStatusForSourceURLTest(t,
		map[string]string{SettingKeyGrokVideoSourceURLEnabled: "true"},
		`{"status":"done","video":{"url":"https://vidgen.x.ai/xai-vidgen-bucket/xai-video-request-1.mp4","duration":5}}`,
	)

	require.Equal(t, "/v1/videos/request-1/content", gjson.Get(body, "video.url").String())
	require.Equal(t, "https://vidgen.x.ai/xai-vidgen-bucket/xai-video-request-1.mp4", gjson.Get(body, "video.source_url").String())
	require.Equal(t, "5", gjson.Get(body, "video.duration").String())
}

func TestForwardGrokVideoStatusOmitsSourceURLWhenDisabledOrUnset(t *testing.T) {
	statusBody := `{"status":"done","video":{"url":"https://vidgen.x.ai/xai-vidgen-bucket/xai-video-request-1.mp4","duration":5}}`
	for name, settings := range map[string]map[string]string{
		"disabled":         {SettingKeyGrokVideoSourceURLEnabled: "false"},
		"missing":          {},
		"no setting store": nil,
	} {
		t.Run(name, func(t *testing.T) {
			body, _ := forwardGrokVideoStatusForSourceURLTest(t, settings, statusBody)

			require.Equal(t, "/v1/videos/request-1/content", gjson.Get(body, "video.url").String())
			require.False(t, gjson.Get(body, "video.source_url").Exists())
			require.NotContains(t, body, "vidgen.x.ai")
		})
	}
}

func TestForwardGrokVideoStatusStripsRelayedSourceURLWhenDisabled(t *testing.T) {
	body, _ := forwardGrokVideoStatusForSourceURLTest(t,
		map[string]string{SettingKeyGrokVideoSourceURLEnabled: "false"},
		`{"status":"done","video":{"url":"/v1/videos/request-1/content","source_url":"https://vidgen.x.ai/xai-vidgen-bucket/xai-video-request-1.mp4"}}`,
	)

	require.Equal(t, "/v1/videos/request-1/content", gjson.Get(body, "video.url").String())
	require.False(t, gjson.Get(body, "video.source_url").Exists())
}

func TestForwardGrokVideoStatusForwardsValidatedRelaySourceURL(t *testing.T) {
	body, _ := forwardGrokVideoStatusForSourceURLTest(t,
		map[string]string{SettingKeyGrokVideoSourceURLEnabled: "true"},
		`{"status":"done","video":{"url":"https://relay.example/v1/videos/request-1/content","source_url":"https://vidgen.x.ai/xai-vidgen-bucket/xai-video-request-1.mp4"}}`,
	)

	require.Equal(t, "/v1/videos/request-1/content", gjson.Get(body, "video.url").String())
	require.Equal(t, "https://vidgen.x.ai/xai-vidgen-bucket/xai-video-request-1.mp4", gjson.Get(body, "video.source_url").String())
}

func TestForwardGrokVideoStatusDropsUntrustedSourceURL(t *testing.T) {
	for _, sourceURL := range []string{
		"https://vidgen.x.ai.attacker.invalid/video.mp4",
		"https://vidgen.x.ai" + "@attacker.invalid/video.mp4",
		"http://vidgen.x.ai/video.mp4",
		"https://relay.example/v1/videos/request-1/content",
	} {
		t.Run(sourceURL, func(t *testing.T) {
			body, _ := forwardGrokVideoStatusForSourceURLTest(t,
				map[string]string{SettingKeyGrokVideoSourceURLEnabled: "true"},
				`{"status":"done","video":{"url":"/v1/videos/request-1/content","source_url":"`+sourceURL+`"}}`,
			)

			require.Equal(t, "/v1/videos/request-1/content", gjson.Get(body, "video.url").String())
			require.False(t, gjson.Get(body, "video.source_url").Exists())
		})
	}
}

func TestForwardGrokVideoStatusSkipsSettingLookupWithoutMediaURL(t *testing.T) {
	statusBody := `{"status":"pending","progress":40}`
	body, repo := forwardGrokVideoStatusForSourceURLTest(t,
		map[string]string{SettingKeyGrokVideoSourceURLEnabled: "true"},
		statusBody,
	)

	require.JSONEq(t, statusBody, body)
	require.Zero(t, repo.lookups)
}

func TestRewriteGrokMediaVideoContentURLsPreservesOtherIDsAndHandlesNestedEscapedID(t *testing.T) {
	body := []byte(`{"nested":[{"url":"https://relay.example/v1/videos/task%2Fone/content"},{"url":"https://relay.example/v1/videos/task-two/content"}]}`)

	rewritten := rewriteGrokMediaVideoContentURLs(body, "task/one", "/v1/videos/task%2Fone/content")

	require.Equal(t, "/v1/videos/task%2Fone/content", gjson.GetBytes(rewritten, "nested.0.url").String())
	require.Equal(t, "https://relay.example/v1/videos/task-two/content", gjson.GetBytes(rewritten, "nested.1.url").String())
}

func TestRewriteGrokMediaVideoContentURLsRewritesSignedVideoURL(t *testing.T) {
	body := []byte(`{"status":"done","video":{"url":"https://vidgen.x.ai/signed-token/xai-video-request-1.mp4","duration":8}}`)

	rewritten := rewriteGrokMediaVideoContentURLs(body, "request-1", "/v1/videos/request-1/content")

	require.Equal(t, "/v1/videos/request-1/content", gjson.GetBytes(rewritten, "video.url").String())
	require.Equal(t, "8", gjson.GetBytes(rewritten, "video.duration").String())
	require.Equal(t, "done", gjson.GetBytes(rewritten, "status").String())
}

func TestForwardGrokMediaContentFallsBackToRelayPublicVideoURL(t *testing.T) {
	upstream := &grokMediaContentUpstreamStub{responses: []*http.Response{
		grokMediaContentStatusResponse(`{"status":"done","video":{"url":"/v1/videos/task-1/content","duration":8},"video_url":"https://cdn.example.com/m/abc"}`),
		{StatusCode: http.StatusBadGateway, Header: http.Header{"Content-Type": []string{"text/plain"}},
			Body: io.NopCloser(strings.NewReader("error code: 502"))},
		{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"video/mp4"}},
			Body: io.NopCloser(strings.NewReader("full-video")), ContentLength: 10},
	}}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
	c, recorder := grokMediaContentTestContext(http.MethodGet, "https://api.example/v1/videos/task-1/content", nil)
	result, err := svc.ForwardGrokMedia(context.Background(), c, grokMediaContentTestAccount(), GrokMediaEndpointVideoContent, "task-1", nil, "")
	require.NoError(t, err)
	require.Equal(t, "full-video", recorder.Body.String())
	require.True(t, result.VideoContentDelivered)
	require.Len(t, upstream.requests, 3)
	fallback := upstream.requests[2]
	require.Equal(t, "https://cdn.example.com/m/abc", fallback.URL.String())
	require.Empty(t, fallback.Header.Get("Authorization"), "public CDN fetch must not leak the upstream key")
	require.True(t, HTTPUpstreamPublicHostsOnly(fallback.Context()))
	require.True(t, HTTPUpstreamRedirectsDisabled(fallback.Context()))
}

func TestForwardGrokMediaContentFallbackRejectsUnsafeOrFailedPublicURL(t *testing.T) {
	for _, tc := range []struct {
		name, videoURL string
		fallback       *http.Response
		wantRequests   int
	}{
		{name: "http scheme", videoURL: "http://cdn.example.com/m/abc", wantRequests: 2},
		{name: "private host", videoURL: "https://127.0.0.1/m/abc", wantRequests: 2},
		{name: "metadata host", videoURL: "https://169.254.169.254/latest", wantRequests: 2},
		{name: "fallback error", videoURL: "https://cdn.example.com/m/abc", wantRequests: 3,
			fallback: &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("nope"))}},
		{name: "fallback not video", videoURL: "https://cdn.example.com/m/abc", wantRequests: 3,
			fallback: &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/html"}}, Body: io.NopCloser(strings.NewReader("<html>"))}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			responses := []*http.Response{
				grokMediaContentStatusResponse(`{"status":"done","video":{"url":"/v1/videos/task-1/content","duration":8},"video_url":"` + tc.videoURL + `"}`),
				{StatusCode: http.StatusBadGateway, Header: http.Header{"Content-Type": []string{"text/plain"}},
					Body: io.NopCloser(strings.NewReader("error code: 502"))},
			}
			if tc.fallback != nil {
				responses = append(responses, tc.fallback)
			}
			upstream := &grokMediaContentUpstreamStub{responses: responses}
			svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
			c, _ := grokMediaContentTestContext(http.MethodGet, "https://api.example/v1/videos/task-1/content", nil)
			result, err := svc.ForwardGrokMedia(context.Background(), c, grokMediaContentTestAccount(), GrokMediaEndpointVideoContent, "task-1", nil, "")
			require.Error(t, err)
			require.Nil(t, result, "failed delivery must not reach usage billing")
			require.Len(t, upstream.requests, tc.wantRequests)
		})
	}
}
