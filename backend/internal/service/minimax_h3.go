package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	MiniMaxH3EndpointCreate           GrokMediaEndpoint        = "minimax_h3_create"
	MiniMaxH3EndpointStatus           GrokMediaEndpoint        = "minimax_h3_status"
	MiniMaxH3EndpointContent          GrokMediaEndpoint        = "minimax_h3_content"
	OpenAIEndpointCapabilityMiniMaxH3 OpenAIEndpointCapability = "minimax_h3"
	MiniMaxH3PriceFamily                                       = "minimax-h3"
)

func (e GrokMediaEndpoint) IsMiniMaxH3() bool {
	return e == MiniMaxH3EndpointCreate || e == MiniMaxH3EndpointStatus || e == MiniMaxH3EndpointContent
}

func MiniMaxH3TaskKey(id string) string { return "minimax-h3:" + strings.TrimSpace(id) }

// miniMaxH3Tier is one relay (Zhongheng) H3 model ID. The ID fixes the
// resolution and the sold lengths; each ID has its own group price.
type miniMaxH3Tier struct {
	ZenEntry               *zenVeoVideoEntry
	Resolution             string
	MinSeconds, MaxSeconds int
	AllowedSeconds         []int
	// PerRequest tiers charge the group price once per video, others per second.
	PerRequest bool
	// The upstream fails prompt-only jobs; reject them before quoting.
	RequiresReference bool
}

// Built-in catalog: Zhongheng /v1/models?include_capabilities=1 observed
// 2026-10-30; its 2k is the 1440p class. An administrator's saved catalog
// (minimax_catalog.go) replaces it.
var miniMaxH3Tiers = map[string]miniMaxH3Tier{
	"xminimex-h3":   {Resolution: "1440p", MinSeconds: 5, MaxSeconds: 15},
	"minimaxh3-768": {Resolution: "768p", MinSeconds: 5, MaxSeconds: 15, AllowedSeconds: []int{5, 6, 7, 9, 10, 11, 12, 13, 14, 15}, PerRequest: true, RequiresReference: true},
}

func lookupMiniMaxH3Tier(model string) (miniMaxH3Tier, bool) {
	// Billing and request checks pass through here, so a catalog saved on another
	// node reaches this one even if nobody opens Creator Studio.
	refreshMiniMaxCatalogIfStale()
	key := strings.ToLower(strings.TrimSpace(model))
	if catalog := activeMiniMaxCatalog.Load(); catalog != nil {
		tier, ok := catalog.tiers[key]
		return tier, ok
	}
	tier, ok := miniMaxH3Tiers[key]
	return tier, ok
}

// IsMiniMaxH3Model reports whether model is a known MiniMax-H3 catalog ID.
func IsMiniMaxH3Model(model string) bool {
	_, ok := lookupMiniMaxH3Tier(model)
	return ok
}

func (t miniMaxH3Tier) allows(seconds int) bool {
	if len(t.AllowedSeconds) > 0 {
		return slices.Contains(t.AllowedSeconds, seconds)
	}
	return seconds >= t.MinSeconds && seconds <= t.MaxSeconds
}

func miniMaxH3IntegerField(value gjson.Result) (int, bool) {
	switch value.Type {
	case gjson.Number:
		n := int(value.Int())
		return n, float64(n) == value.Float()
	case gjson.String:
		n, err := strconv.Atoi(value.String())
		return n, err == nil && value.String() == strconv.Itoa(n)
	}
	return 0, false
}

// Relay tier models bill the seconds sent upstream: the fixed tier length, or
// the variable tier's seconds/duration (they must agree), defaulting to its
// minimum. Shared by the MiniMax-H3 and Seedance relays.
func namedVideoTierSeconds(body []byte, model string, minSeconds, maxSeconds int) (int, error) {
	duration := 0
	fields := []string{"seconds", "duration"}
	zenVeo := isZenVeoVideoModelID(model) || isZenH3(model)
	if zenVeo {
		fields = append(fields, "duration_seconds", "durationSeconds", "video_duration")
	}
	for _, field := range fields {
		value := gjson.GetBytes(body, field)
		if !value.Exists() || value.Type == gjson.Null {
			continue
		}
		n, ok := miniMaxH3IntegerField(value)
		if !ok {
			return 0, fmt.Errorf("%s must be an integer", field)
		}
		if zenVeo && n <= 0 {
			return 0, fmt.Errorf("%s must be positive", field)
		}
		if duration != 0 && duration != n {
			return 0, fmt.Errorf("seconds and duration must match")
		}
		duration = n
	}
	if duration == 0 {
		duration = minSeconds
	}
	if duration < minSeconds || duration > maxSeconds {
		if minSeconds == maxSeconds {
			return 0, fmt.Errorf("%s always outputs %d seconds", model, minSeconds)
		}
		return 0, fmt.Errorf("seconds must be an integer from %d to %d", minSeconds, maxSeconds)
	}
	return duration, nil
}

// ParseMiniMaxH3Request accepts the gateway's relay shape (seconds or
// duration, aspect_ratio or ratio) and keeps the original JSON so reference
// media and future fields survive.
func ParseMiniMaxH3Request(body []byte) (GrokMediaRequestInfo, error) {
	info := GrokMediaRequestInfo{N: 1}
	if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
		return info, fmt.Errorf("request body must be a JSON object")
	}
	model, prompt := gjson.GetBytes(body, "model"), gjson.GetBytes(body, "prompt")
	if model.Type != gjson.String || strings.TrimSpace(model.String()) == "" {
		return info, fmt.Errorf("model is required")
	}
	if prompt.Type != gjson.String || strings.TrimSpace(prompt.String()) == "" || utf8.RuneCountInString(prompt.String()) > 7000 {
		return info, fmt.Errorf("prompt must contain 1 to 7000 characters")
	}
	info.Model = strings.TrimSpace(model.String())
	tier, ok := lookupMiniMaxH3Tier(info.Model)
	if !ok {
		return info, fmt.Errorf("unsupported MiniMax-H3 model %q", info.Model)
	}
	duration, err := namedVideoTierSeconds(body, info.Model, tier.MinSeconds, tier.MaxSeconds)
	if err != nil {
		return info, err
	}
	if !tier.allows(duration) {
		return info, fmt.Errorf("%s does not support %d seconds", info.Model, duration)
	}
	// H3 creates one task/video. Reject batching fields rather than undercharge.
	if n := gjson.GetBytes(body, "n"); n.Exists() && (n.Type != gjson.Number || n.Float() != 1) {
		return info, fmt.Errorf("MiniMax-H3 supports one video per request")
	}
	info.Resolution, info.DurationSeconds, info.Prompt = tier.Resolution, duration, prompt.String()
	if tier.ZenEntry != nil {
		if r := gjson.GetBytes(body, "resolution"); r.Exists() && !strings.EqualFold(r.String(), tier.Resolution) && !strings.EqualFold(r.String(), tier.ZenEntry.Resolution) {
			return info, fmt.Errorf("%s only outputs %s", info.Model, tier.Resolution)
		}
		fields, err := parseZenVeoVideoFields(body, *tier.ZenEntry)
		if err != nil {
			return info, err
		}
		if tier.RequiresReference && len(fields.images) == 0 {
			return info, fmt.Errorf("%s requires at least one reference image", info.Model)
		}
		info.AspectRatio, info.InputImageURLs = fields.ratio, fields.images
		return info, nil
	}
	info.AspectRatio = miniMaxH3Ratio(body)
	for _, path := range []string{"images", "start_frame", "end_frame"} {
		// gjson wraps a single string (start_frame/end_frame) in a one-item array.
		for _, item := range gjson.GetBytes(body, path).Array() {
			if item.Type == gjson.String {
				info.InputImageURLs = append(info.InputImageURLs, item.String())
			}
		}
	}
	if tier.RequiresReference && len(info.InputImageURLs) == 0 {
		return info, fmt.Errorf("%s requires at least one reference image", info.Model)
	}
	return info, nil
}

func miniMaxH3Ratio(body []byte) string {
	if ratio := strings.TrimSpace(gjson.GetBytes(body, "ratio").String()); ratio != "" {
		return ratio
	}
	return strings.TrimSpace(gjson.GetBytes(body, "aspect_ratio").String())
}

// The group's versioned media JSONB holds one USD price per catalog model ID
// (per second or per request, as the catalog says). Unknown IDs are dropped
// when prices are normalized, since their billing unit is unknown.
func validMiniMaxH3TariffKey(key string) bool { return IsMiniMaxH3Model(key) }

// QuoteMiniMaxH3Model prices one video of model from its own group price.
func QuoteMiniMaxH3Model(prices map[string]map[string]float64, model string, seconds int) (float64, error) {
	tier, ok := lookupMiniMaxH3Tier(model)
	if !ok {
		return 0, fmt.Errorf("unsupported MiniMax-H3 model %q", model)
	}
	if !tier.allows(seconds) {
		return 0, fmt.Errorf("%s does not support %d seconds", model, seconds)
	}
	price, ok := prices[MiniMaxH3PriceFamily][strings.ToLower(strings.TrimSpace(model))]
	if !ok {
		return 0, fmt.Errorf("MiniMax-H3 model %s is disabled or its group price is not configured", model)
	}
	total := price
	if !tier.PerRequest {
		total *= float64(seconds)
	}
	if price < 0 || (price == 0 && tier.ZenEntry != nil) || math.IsNaN(price) || math.IsInf(total, 0) {
		return 0, fmt.Errorf("invalid MiniMax-H3 group video price")
	}
	return total, nil
}

// openAIVideosRelay describes a video family sold through a relay's JSON
// OpenAI Videos API (POST /v1/videos, GET /v1/videos/{id}[/content]). Zhongheng
// serves MiniMax-H3 and Seedance this
// way; they differ only in model tiers, account eligibility and the task-key
// prefix that isolates task ownership.
type openAIVideosRelay struct {
	Name                     string
	Capability               OpenAIEndpointCapability
	Create, Status, Content  GrokMediaEndpoint
	TaskPrefix               string
	AccountRequirementErrMsg string
	// PrepareCreate validates the client body, fills the billing fields of
	// result and returns the upstream body with the mapped model.
	PrepareCreate func(account *Account, body []byte, result *OpenAIForwardResult) ([]byte, error)
	// For Zhongheng-style relays that only take public https media: data:
	// images are uploaded to /v1/media first, and with no /content route the
	// gateway reads the video URL from the task status and downloads it
	// without the key. DeepKey needs neither.
	UploadDataImages, ContentFromStatus bool
	// Providers with a different upload envelope can supply their own uploader
	// and use the authenticated content endpoint directly (including Range).
	UploadReferences func(*OpenAIGatewayService, context.Context, *Account, string, string, []byte) ([]byte, error)
	DirectContent    bool
	StreamRedirect   func(context.Context, *gin.Context, string) (bool, error)
	// Path under /v1 (default /videos). Completed reports a billable finished
	// task (default miniMaxH3StatusCompleted); State classifies status bodies
	// for the settlement worker; RewriteClient edits JSON sent to clients.
	Path            string
	Completed       func([]byte) bool
	State           func([]byte) string
	RewriteClient   func([]byte) []byte
	RequireStatusID bool
}

func (r openAIVideosRelay) completed(body []byte) bool {
	if r.Completed != nil {
		return r.Completed(body)
	}
	return miniMaxH3StatusCompleted(body)
}

func (r openAIVideosRelay) clientBody(body []byte) []byte {
	body = maskRelayUpstreamQuotaError(body)
	if r.RewriteClient != nil {
		return r.RewriteClient(body)
	}
	return body
}

var miniMaxH3Relay = openAIVideosRelay{
	Name: "MiniMax-H3", Capability: OpenAIEndpointCapabilityMiniMaxH3,
	Create: MiniMaxH3EndpointCreate, Status: MiniMaxH3EndpointStatus, Content: MiniMaxH3EndpointContent,
	TaskPrefix:               "minimax-h3:",
	AccountRequirementErrMsg: "MiniMax-H3 requires a MiniMax pay-as-you-go API key account with a custom base URL",
	PrepareCreate: func(account *Account, body []byte, result *OpenAIForwardResult) ([]byte, error) {
		info, err := ParseMiniMaxH3Request(body)
		if err != nil {
			return nil, err
		}
		result.Model, result.BillingModel, result.UpstreamModel = info.Model, info.Model, account.GetMappedModel(info.Model)
		result.VideoResolution, result.VideoDurationSeconds = info.Resolution, info.DurationSeconds
		return prepareMiniMaxH3CreateBody(body, info, result.UpstreamModel)
	},
	// Legacy Zhongheng accounts.
	UploadDataImages: true, ContentFromStatus: true,
}

func (r openAIVideosRelay) buildURL(base string, endpoint GrokMediaEndpoint, taskID string) (string, error) {
	base = strings.TrimRight(base, "/")
	if !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	if r.Path != "" {
		base += r.Path
	} else {
		base += "/videos"
	}
	if endpoint != r.Create {
		if err := validateUpstreamPathSegment(r.Name+" task ID", taskID); err != nil || strings.TrimSpace(taskID) == "" {
			return "", fmt.Errorf("invalid %s task ID", r.Name)
		}
		base += "/" + taskID
		if endpoint == r.Content {
			base += "/content"
		}
	}
	return base, nil
}

func buildMiniMaxH3URL(base string, endpoint GrokMediaEndpoint, taskID string) (string, error) {
	return miniMaxH3Relay.buildURL(base, endpoint, taskID)
}

func validMiniMaxH3OutputURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil
}

// The requested and upstream model must be the same ID: the ID decides the
// billed resolution and seconds. Zhongheng takes duration/resolution/ratio and
// calls 1440p "2k".
func prepareMiniMaxH3CreateBody(body []byte, info GrokMediaRequestInfo, upstreamModel string) ([]byte, error) {
	if isZenH3(info.Model) || isZenVeoVideoModelID(info.Model) || !IsMiniMaxH3Model(upstreamModel) {
		return nil, fmt.Errorf("this video relay only supports MiniMax-H3 models")
	}
	if !strings.EqualFold(strings.TrimSpace(upstreamModel), info.Model) {
		return nil, fmt.Errorf("MiniMax-H3 model mapping must not change the model")
	}
	body, err := sjson.SetBytes(body, "model", strings.TrimSpace(upstreamModel))
	if err != nil {
		return nil, err
	}
	if info.Resolution == "1440p" {
		info.Resolution = "2k"
	}
	return prepareZhonghengVideoBody(body, info)
}

func isJSONContentType(value string) bool {
	mediaType, _, err := mime.ParseMediaType(value)
	return err == nil && (mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"))
}

// A completed relay task has an https output URL, or a relative
// /v1/videos/{id}/content URL that is served through this gateway's route.
func miniMaxH3StatusCompleted(body []byte) bool {
	switch gjson.GetBytes(body, "status").String() {
	case "completed", "succeeded":
	default:
		return false
	}
	for _, field := range []string{"metadata.url", "video_url", "result_url", "url"} {
		value := gjson.GetBytes(body, field).String()
		if validMiniMaxH3OutputURL(value) || isRelayRelativeContentURL(value) {
			return true
		}
	}
	return false
}

// relayStatusVideoURL picks the finished video from a status body. It must be
// on the relay's own host: the gateway downloads it server-side.
func relayStatusVideoURL(body []byte, base string) (string, bool) {
	baseURL, err := url.Parse(base)
	if err != nil {
		return "", false
	}
	for _, field := range []string{"video_url", "url", "result_url", "metadata.url"} {
		raw := gjson.GetBytes(body, field).String()
		if u, err := url.Parse(raw); err == nil && validMiniMaxH3OutputURL(raw) && strings.EqualFold(u.Hostname(), baseURL.Hostname()) {
			return raw, true
		}
	}
	return "", false
}

const relayUpstreamQuotaMessage = "上游渠道余额不足，请联系管理员"

// new-api style relays report their own balance as e.g. "user quota is not
// enough"; users read that as their own balance, so it is reworded.
var relayUpstreamQuotaMarkers = []string{"quota is not enough", "insufficient_user_quota", "pre_consume_token_quota_failed", "用户额度不足"}

func isRelayUpstreamQuotaText(s string) bool {
	s = strings.ToLower(s)
	for _, marker := range relayUpstreamQuotaMarkers {
		if strings.Contains(s, marker) {
			return true
		}
	}
	return false
}

// maskRelayUpstreamQuotaError rewrites every string in a JSON body that names
// the relay's balance; code/type fields get a stable code instead of prose.
func maskRelayUpstreamQuotaError(body []byte) []byte {
	if !isRelayUpstreamQuotaText(string(body)) {
		return body
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return body
	}
	var mask func(key string, v any) any
	mask = func(key string, v any) any {
		switch v := v.(type) {
		case map[string]any:
			for k, child := range v {
				v[k] = mask(k, child)
			}
		case []any:
			for i, child := range v {
				v[i] = mask(key, child)
			}
		case string:
			if !isRelayUpstreamQuotaText(v) {
				return v
			}
			if key == "code" || key == "type" {
				return "upstream_insufficient_quota"
			}
			return relayUpstreamQuotaMessage
		}
		return v
	}
	out, err := json.Marshal(mask("", doc))
	if err != nil {
		return body
	}
	return out
}

func isRelayRelativeContentURL(raw string) bool {
	id, ok := strings.CutSuffix(strings.TrimPrefix(raw, "/v1/videos/"), "/content")
	return ok && strings.HasPrefix(raw, "/v1/videos/") && id != "" && validateUpstreamPathSegment("video ID", id) == nil
}

func (s *OpenAIGatewayService) ForwardMiniMaxH3(ctx context.Context, c *gin.Context, account *Account, endpoint GrokMediaEndpoint, taskID string, body []byte) (*OpenAIForwardResult, error) {
	return s.forwardOpenAIVideosRelay(ctx, c, miniMaxRelayForAccount(account), account, endpoint, taskID, body)
}

func (s *OpenAIGatewayService) forwardOpenAIVideosRelay(ctx context.Context, c *gin.Context, relay openAIVideosRelay, account *Account, endpoint GrokMediaEndpoint, taskID string, body []byte) (*OpenAIForwardResult, error) {
	if err := CheckUpstreamModeration(ctx, c, account); err != nil {
		return nil, err
	}
	if (endpoint != relay.Create && endpoint != relay.Status && endpoint != relay.Content) || !account.SupportsOpenAIEndpointCapability(relay.Capability) {
		return nil, fmt.Errorf("%s", relay.AccountRequirementErrMsg)
	}
	base, err := s.validateUpstreamBaseURL(account.GetCredential("base_url"))
	if err != nil {
		return nil, err
	}
	upstreamEndpoint := endpoint
	if endpoint == relay.Content && relay.ContentFromStatus {
		upstreamEndpoint = relay.Status
	}
	target, err := relay.buildURL(base, upstreamEndpoint, strings.TrimPrefix(taskID, relay.TaskPrefix))
	if err != nil {
		return nil, err
	}
	token := strings.TrimSpace(account.GetCredential("api_key"))
	if token == "" {
		return nil, fmt.Errorf("%s account missing api_key", relay.Name)
	}
	method := http.MethodGet
	result := &OpenAIForwardResult{ResponseID: taskID}
	if endpoint == relay.Content && relay.DirectContent {
		return s.downloadRelayVideo(ctx, c, relay, account, target, token, result)
	}
	if endpoint == relay.Create {
		if body, err = relay.PrepareCreate(account, body, result); err != nil {
			return nil, err
		}
		if hooks, ok := ctx.Value(relayVideoAcceptanceKey{}).(RelayVideoAcceptance); ok && hooks.Prepare != nil {
			if err := hooks.Prepare(ctx, result); err != nil {
				return nil, fmt.Errorf("video billing admission unavailable: %w", err)
			}
		}
		if relay.UploadDataImages {
			if body, err = s.uploadRelayDataImages(ctx, relay, account, base, token, body); err != nil {
				return nil, err
			}
		}
		if relay.UploadReferences != nil {
			if body, err = relay.UploadReferences(s, ctx, account, base, token, body); err != nil {
				return nil, err
			}
		}
		method = http.MethodPost
	}
	started := time.Now()
	// Never follow credential-bearing redirects, including same-host redirects.
	req, err := http.NewRequestWithContext(WithHTTPUpstreamRedirectsDisabled(ctx), method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	account.ApplyHeaderOverridesWithContext(req.Context(), req.Header)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if endpoint == relay.Create && relay.UploadDataImages {
		// Zhongheng dedupes creates per key; each gateway create is a new order.
		req.Header.Set("Idempotency-Key", "s2a_"+randomHex(16))
	}
	proxy := relayAccountProxy(account)
	resp, err := s.httpUpstream.Do(req, proxy, account.ID, account.Concurrency)
	SetOpsLatencyMs(c, OpsUpstreamLatencyMsKey, time.Since(started).Milliseconds())
	if err != nil {
		return nil, fmt.Errorf("%s upstream transport failed", relay.Name)
	}
	defer func() { _ = resp.Body.Close() }()
	result.Duration, result.ResponseHeaders = time.Since(started), resp.Header.Clone()
	// DeepKey streams the finished MP4 from /content instead of redirecting.
	if endpoint == relay.Content && resp.StatusCode == http.StatusOK && !isJSONContentType(resp.Header.Get("Content-Type")) {
		c.Header("Cache-Control", "private, no-store")
		if err := writeGrokMediaContentResponse(c, resp); err != nil {
			return nil, err
		}
		result.VideoCount = 1
		result.VideoContentDelivered = resp.StatusCode == http.StatusOK
		return result, nil
	}
	if endpoint == relay.Content && resp.StatusCode == http.StatusFound {
		location := resp.Header.Get("Location")
		if !validMiniMaxH3OutputURL(location) {
			return nil, fmt.Errorf("%s content response has an invalid output URL", relay.Name)
		}
		result.VideoCount, result.VideoContentDelivered = 1, true
		c.Header("Location", location)
		c.Header("Cache-Control", "private, no-store")
		c.Status(http.StatusFound)
		return result, nil
	}
	responseBody, err := ReadUpstreamResponseBody(resp.Body, s.cfg, c, openAITooLargeError)
	if err != nil {
		return nil, err
	}
	// Muse answers 503 settlement_pending for a finished task whose upstream
	// charge is still being checked; clients keep polling it like processing.
	if endpoint == relay.Status && relay.State != nil && resp.StatusCode == http.StatusServiceUnavailable &&
		gjson.GetBytes(responseBody, "status").String() == "settlement_pending" {
		resp.StatusCode = http.StatusOK
	}
	// An ambiguous POST must never become an automatic account-switch retry.
	if resp.StatusCode >= 300 {
		if resp.StatusCode < 400 {
			return nil, fmt.Errorf("unexpected %s redirect", relay.Name)
		}
		writeGrokMediaResponse(c, resp, maskRelayUpstreamQuotaError(responseBody), s.responseHeaderFilter)
		return nil, fmt.Errorf("%s upstream status %d", relay.Name, resp.StatusCode)
	}
	if !gjson.ValidBytes(responseBody) || !gjson.ParseBytes(responseBody).IsObject() {
		return nil, fmt.Errorf("invalid %s response", relay.Name)
	}
	switch endpoint {
	case relay.Create:
		id := gjson.GetBytes(responseBody, "id").String()
		if relay.RequireStatusID && gjson.GetBytes(responseBody, "id").Type != gjson.String {
			return nil, fmt.Errorf("invalid %s create task ID", relay.Name)
		}
		if id == "" && !relay.RequireStatusID {
			id = gjson.GetBytes(responseBody, "task_id").String()
		}
		if _, err := relay.buildURL(base, relay.Status, id); err != nil {
			return nil, err
		}
		result.ResponseID = relay.TaskPrefix + strings.TrimSpace(id)
		if hooks, ok := ctx.Value(relayVideoAcceptanceKey{}).(RelayVideoAcceptance); ok && hooks.Accept != nil {
			saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
			saveErr := hooks.Accept(saveCtx, result)
			cancel()
			if saveErr != nil {
				// Keep the accepted task ID available; returning a retryable generation
				// failure here would encourage duplicate upstream jobs. The durable
				// submission intent and this structured error retain recovery evidence.
				c.Header("X-Sub2API-Billing-State", "pending-recovery")
				logger.L().Error("relay_video.acceptance_persist_failed", zap.String("task_id", result.ResponseID), zap.Int64("account_id", account.ID), zap.Error(saveErr))
			}
		}
	case relay.Status:
		if id := gjson.GetBytes(responseBody, "id"); relay.RequireStatusID && (id.Type != gjson.String || id.String() != strings.TrimPrefix(taskID, relay.TaskPrefix)) {
			return nil, fmt.Errorf("invalid %s status task ID", relay.Name)
		}
		if relay.completed(responseBody) {
			result.VideoCount = 1
		}
	case relay.Content:
		// Only reached with ContentFromStatus: responseBody is the task status.
		if !relay.completed(responseBody) {
			return nil, fmt.Errorf("%s video is not ready", relay.Name)
		}
		if videoURL, ok := relayStatusVideoURL(responseBody, base); ok {
			return s.downloadRelayVideo(ctx, c, relay, account, videoURL, "", result)
		}
		// A gateway relay (e.g. another sub2api) reports its supplier's video
		// host. Never fetch that host; ask the relay's own /content route,
		// which is on the account host and so may carry the key.
		contentURL, err := relay.buildURL(base, relay.Content, strings.TrimPrefix(taskID, relay.TaskPrefix))
		if err != nil {
			return nil, err
		}
		return s.downloadRelayVideo(ctx, c, relay, account, contentURL, token, result)
	}
	c.Header("Cache-Control", "private, no-store")
	clientBody := relay.clientBody(responseBody)
	// The provider can omit resolution when accepting a multi-tier model.
	if endpoint == relay.Create && relay.Name == zenVeoVideoRelay.Name && result.Model != "" {
		if out, err := sjson.SetBytes(clientBody, "model", result.Model); err == nil {
			clientBody = out
		}
	}
	writeGrokMediaResponse(c, resp, clientBody, s.responseHeaderFilter)
	return result, nil
}

func relayAccountProxy(account *Account) string {
	if account.ProxyID != nil && account.Proxy != nil {
		return account.Proxy.URL()
	}
	return ""
}

// downloadRelayVideo streams a finished relay video, passing redirects to the
// client unless a provider has a dedicated, credential-free media reader. token is set only for the relay's own
// /content route; public output URLs never receive the key or header overrides.
func (s *OpenAIGatewayService) downloadRelayVideo(ctx context.Context, c *gin.Context, relay openAIVideosRelay, account *Account, videoURL, token string, result *OpenAIForwardResult) (*OpenAIForwardResult, error) {
	req, err := http.NewRequestWithContext(WithHTTPUpstreamRedirectsDisabled(ctx), http.MethodGet, videoURL, nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		account.ApplyHeaderOverrides(req.Header)
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if rangeHeader := strings.TrimSpace(c.GetHeader("Range")); rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	resp, err := s.httpUpstream.Do(req, relayAccountProxy(account), account.ID, account.Concurrency)
	if err != nil {
		return nil, fmt.Errorf("%s video download failed", relay.Name)
	}
	defer func() { _ = resp.Body.Close() }()
	c.Header("Cache-Control", "private, no-store")
	switch {
	case (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent) && isJSONContentType(resp.Header.Get("Content-Type")):
		// A JSON body is an error or status document, never the video.
		return nil, fmt.Errorf("%s video download returned JSON", relay.Name)
	case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent:
		if err := writeGrokMediaContentResponse(c, resp); err != nil {
			return nil, err
		}
		result.VideoContentDelivered = resp.StatusCode == http.StatusOK
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		location := resp.Header.Get("Location")
		if relay.StreamRedirect != nil {
			delivered, err := relay.StreamRedirect(ctx, c, location)
			if err != nil {
				return nil, err
			}
			result.VideoCount, result.VideoContentDelivered = 1, delivered
			return result, nil
		}
		if !validMiniMaxH3OutputURL(location) {
			return nil, fmt.Errorf("%s content response has an invalid output URL", relay.Name)
		}
		c.Header("Location", location)
		c.Status(http.StatusFound)
		result.VideoContentDelivered = true
	default:
		return nil, fmt.Errorf("%s video download status %d", relay.Name, resp.StatusCode)
	}
	result.VideoCount = 1
	return result, nil
}

// zhonghengMaxUploadBytes is Zhongheng's documented per-file /v1/media limit.
const zhonghengMaxUploadBytes = 25 << 20

// uploadRelayDataImages replaces data: images in images/start_frame/end_frame
// with Zhongheng /v1/media URLs, uploaded in one multipart request.
func (s *OpenAIGatewayService) uploadRelayDataImages(ctx context.Context, relay openAIVideosRelay, account *Account, base, token string, body []byte) ([]byte, error) {
	type ref struct {
		path string
		data []byte
		mime string
	}
	decoder := &ImageResultUploader{maxDownloadBytes: zhonghengMaxUploadBytes}
	var refs []ref
	for _, field := range []string{"images", "start_frame", "end_frame"} {
		value := gjson.GetBytes(body, field)
		items := []gjson.Result{value}
		if value.IsArray() {
			items = value.Array()
		}
		for i, item := range items {
			if item.Type != gjson.String || !strings.HasPrefix(strings.ToLower(item.String()), "data:") {
				continue
			}
			data, contentType, err := decoder.decodeImageDataURL(item.String())
			if err != nil {
				return nil, fmt.Errorf("invalid %s reference image: %w", relay.Name, err)
			}
			path := field
			if value.IsArray() {
				path = fmt.Sprintf("%s.%d", field, i)
			}
			refs = append(refs, ref{path: path, data: data, mime: contentType})
		}
	}
	if len(refs) == 0 {
		return body, nil
	}
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	for i, r := range refs {
		header := textproto.MIMEHeader{}
		header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="reference-%d%s"`, i+1, imageExtension(r.mime)))
		header.Set("Content-Type", r.mime)
		part, err := writer.CreatePart(header)
		if err != nil {
			return nil, err
		}
		if _, err := part.Write(r.data); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	target := strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1") + "/v1/media"
	req, err := http.NewRequestWithContext(WithHTTPUpstreamRedirectsDisabled(ctx), http.MethodPost, target, &form)
	if err != nil {
		return nil, err
	}
	account.ApplyHeaderOverrides(req.Header)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	resp, err := s.httpUpstream.Do(req, relayAccountProxy(account), account.ID, account.Concurrency)
	if err != nil {
		return nil, fmt.Errorf("%s reference image upload failed", relay.Name)
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		// A gateway relay (e.g. another sub2api in front of Zhongheng) has no
		// /v1/media; it takes data: images inline and uploads them itself.
		return body, nil
	}
	if err != nil || resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s reference image upload failed (status %d)", relay.Name, resp.StatusCode)
	}
	uploaded := gjson.GetBytes(respBody, "data").Array()
	if len(uploaded) != len(refs) {
		return nil, fmt.Errorf("%s reference image upload returned %d of %d files", relay.Name, len(uploaded), len(refs))
	}
	baseURL, _ := url.Parse(base)
	for i, r := range refs {
		raw := uploaded[i].Get("url").String()
		u, err := url.Parse(raw)
		if err != nil || !validMiniMaxH3OutputURL(raw) || baseURL == nil || !strings.EqualFold(u.Hostname(), baseURL.Hostname()) {
			return nil, fmt.Errorf("%s reference image upload returned an invalid URL", relay.Name)
		}
		if body, err = sjson.SetBytes(body, r.path, raw); err != nil {
			return nil, err
		}
	}
	return body, nil
}

func imageExtension(contentType string) string {
	switch contentType {
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	}
	return ".jpg"
}
