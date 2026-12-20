package service

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// XinAI's muse-video sits in a Grok group but speaks its own JSON task API
// under /v1/videos (moved from /v1/media-studio/videos on 2026-12-12; the old
// path now answers 404). It is sold as a Seedance catalog entry so it shares
// the relay admission, durable settlement and Creator Studio plumbing; only
// the wire protocol differs.
const MuseVideoModel = "muse-video"

// isMuseVideoAccount reports whether the account's whitelist sells muse-video.
func isMuseVideoAccount(account *Account) bool {
	if account == nil {
		return false
	}
	for requested, upstream := range account.GetModelMapping() {
		if strings.EqualFold(strings.TrimSpace(upstream), MuseVideoModel) || strings.EqualFold(strings.TrimSpace(requested), MuseVideoModel) {
			return true
		}
	}
	return false
}

var museVideoRelay = openAIVideosRelay{
	Name: "Muse", Capability: OpenAIEndpointCapabilitySeedanceVideo,
	Create: SeedanceVideoEndpointCreate, Status: SeedanceVideoEndpointStatus, Content: SeedanceVideoEndpointContent,
	TaskPrefix:               "seedance-video:",
	Path:                     "/videos",
	AccountRequirementErrMsg: "muse video requires a Grok API key account with a custom base URL",
	PrepareCreate: func(account *Account, body []byte, result *OpenAIForwardResult) ([]byte, error) {
		info, err := ParseSeedanceVideoRequest(body)
		if err != nil {
			return nil, err
		}
		result.Model, result.BillingModel, result.UpstreamModel = info.Model, info.Model, account.GetMappedModel(info.Model)
		result.VideoResolution, result.VideoDurationSeconds = info.Resolution, info.DurationSeconds
		return prepareMuseCreateBody(body, info, result.UpstreamModel)
	},
	Completed:     museVideoSettled,
	State:         museVideoState,
	RewriteClient: rewriteMuseClientBody,
}

// The body is rebuilt from validated fields only. client_task_id is always
// generated here: the upstream scopes it per XinAI key, which every user of
// this gateway shares, so a client-chosen value could reach another user's task.
func prepareMuseCreateBody(body []byte, info GrokMediaRequestInfo, upstreamModel string) ([]byte, error) {
	if !strings.EqualFold(strings.TrimSpace(upstreamModel), MuseVideoModel) || !strings.EqualFold(info.Model, MuseVideoModel) {
		return nil, fmt.Errorf("muse model mapping must not change the model")
	}
	if info.DurationSeconds < 1 || info.DurationSeconds > 10 {
		return nil, fmt.Errorf("seconds must be an integer from 1 to 10")
	}
	if info.Resolution != "720p" {
		return nil, fmt.Errorf("muse-video only outputs 720p")
	}
	out := map[string]any{
		"model":          MuseVideoModel,
		"prompt":         info.Prompt,
		"duration":       info.DurationSeconds,
		"resolution":     "720p",
		"client_task_id": "s2a-" + randomHex(16),
	}
	ratio := miniMaxH3Ratio(body)
	if size := strings.TrimSpace(gjson.GetBytes(body, "size").String()); ratio == "" && strings.Contains(size, ":") {
		ratio = size
	}
	if ratio != "" {
		out["size"] = ratio
	}
	for _, name := range []string{"videos", "audios", "reference_videos", "reference_audios"} {
		if v := gjson.GetBytes(body, name); v.Exists() && v.Type != gjson.Null {
			return nil, fmt.Errorf("muse-video does not support %s", name)
		}
	}
	var images []string
	for _, item := range gjson.GetBytes(body, "images").Array() {
		if item.Type != gjson.String {
			return nil, fmt.Errorf("images must be an array of URLs")
		}
		raw := strings.TrimSpace(item.String())
		lower := strings.ToLower(raw)
		if !isPublicHTTPMediaURL(raw) && !strings.HasPrefix(lower, "data:image/png;base64,") &&
			!strings.HasPrefix(lower, "data:image/jpeg;base64,") && !strings.HasPrefix(lower, "data:image/webp;base64,") {
			return nil, fmt.Errorf("muse images must be http(s) URLs or PNG/JPEG/WebP data URLs")
		}
		images = append(images, raw)
	}
	// One image only: a paid check on 2026-11-14 showed XinAI uses it as the
	// first frame, and the effect of several images has not been verified.
	if len(images) > 1 {
		return nil, fmt.Errorf("muse-video accepts at most 1 image")
	}
	if len(images) > 0 {
		out["images"] = images
	}
	return json.Marshal(out)
}

// museVideoSettled is the only success signal. The /v1/videos API (paid check
// on 2026-12-12) finishes with status "done" and a result carrying the video
// URL and a 1-10 s duration, and has no billing object. If a billing object is
// present (the older media-studio shape) it must also be settled with a valid
// length and amount. progress 100 alone is never success.
func museVideoSettled(body []byte) bool {
	switch gjson.GetBytes(body, "status").String() {
	case "done", "completed":
	default:
		return false
	}
	if e := gjson.GetBytes(body, "error"); e.Exists() && e.Type != gjson.Null {
		return false
	}
	if billing := gjson.GetBytes(body, "billing"); billing.Exists() && billing.Type != gjson.Null {
		seconds, ok := miniMaxH3IntegerField(billing.Get("seconds"))
		amount := billing.Get("amount")
		return billing.Get("status").String() == "settled" && ok && seconds >= 1 && seconds <= 10 &&
			amount.Type == gjson.Number && !math.IsNaN(amount.Float()) && !math.IsInf(amount.Float(), 0) && amount.Float() >= 0
	}
	seconds, ok := miniMaxH3IntegerField(gjson.GetBytes(body, "result.duration"))
	return ok && seconds >= 1 && seconds <= 10 && strings.TrimSpace(gjson.GetBytes(body, "result.url").String()) != ""
}

// museVideoState classifies a status body for the settlement worker. Anything
// not settled or explicitly failed (unknown, submitting, settlement_pending,
// completed without billing) stays pending; it never becomes free or failed.
func museVideoState(body []byte) string {
	if museVideoSettled(body) {
		return "complete"
	}
	switch strings.ToLower(gjson.GetBytes(body, "status").String()) {
	case "failed", "error", "canceled", "cancelled", "expired", "rejected":
		return "failed"
	}
	return "pending"
}

// Upstream internals the /v1/videos status body exposes: purchase cost, the
// XinAI pool account and session, its file path and its rewritten prompt.
var museHiddenFields = []string{
	"billing", "account", "submit_intent", "upstream_session_id", "video_source",
	"api_prompt", "request.effective_prompt",
}

// rewriteMuseClientBody hides upstream internals and points result URLs at
// this gateway's authenticated content route.
func rewriteMuseClientBody(body []byte) []byte {
	if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
		return body
	}
	out := body
	for _, field := range museHiddenFields {
		if next, err := sjson.DeleteBytes(out, field); err == nil {
			out = next
		}
	}
	for _, field := range []string{"url", "result.url", "video.url"} {
		raw := gjson.GetBytes(out, field).String()
		if raw == "" {
			continue
		}
		next, err := sjson.SetBytes(out, field, museGatewayContentURL(raw))
		if err == nil {
			out = next
		}
	}
	return out
}

// museGatewayContentURL maps an upstream content path (current /v1/videos or
// old /v1/media-studio/videos) to this gateway's route. Anything else, such as
// an absolute URL on XinAI's host, is dropped so clients never see it.
func museGatewayContentURL(raw string) string {
	for _, prefix := range []string{"/v1/videos/", "/v1/media-studio/videos/"} {
		rest, found := strings.CutPrefix(raw, prefix)
		if !found {
			continue
		}
		if id, ok := strings.CutSuffix(rest, "/content"); ok && id != "" && validateUpstreamPathSegment("video ID", id) == nil {
			return "/v1/videos/" + id + "/content"
		}
	}
	return ""
}
