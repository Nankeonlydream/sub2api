package service

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const zenVeoModelPrefix = "zenveo-"

// The upstream ID is case-sensitive. Keep it separate from the CatBee ID and
// its price so a similarly named model at another relay is never a fallback.
type zenVeoVideoEntry struct {
	SeedanceCatalogEntry
	UpstreamModel      string `json:"upstream_model"`
	MaxReferenceVideos int    `json:"max_reference_videos"`
	MaxReferenceAudios int    `json:"max_reference_audios"`
}

//go:embed zenveo_video_catalog.json
var zenVeoCatalogJSON []byte

var zenVeoVideoEntries, zenVeoVideoModels = loadZenVeoVideoCatalog()

func loadZenVeoVideoCatalog() ([]zenVeoVideoEntry, map[string]zenVeoVideoEntry) {
	var catalog struct {
		Entries []zenVeoVideoEntry `json:"entries"`
	}
	if err := json.Unmarshal(zenVeoCatalogJSON, &catalog); err != nil {
		panic(fmt.Sprintf("invalid bundled ZenVeo video catalog: %v", err))
	}
	models := make(map[string]zenVeoVideoEntry, len(catalog.Entries))
	for _, entry := range catalog.Entries {
		if !validAPIKeyModelID(entry.Model) || entry.UpstreamModel == "" || entry.Model != zenVeoModelPrefix+strings.ToLower(entry.UpstreamModel) ||
			entry.MinSeconds < 1 || entry.MaxSeconds < entry.MinSeconds || entry.MaxSeconds > seedanceCatalogMaxSeconds ||
			!slices.Contains([]string{"480p", "720p", "768p", "1080p", "2k", "4k"}, entry.Resolution) {
			panic("invalid bundled ZenVeo model definition")
		}
		if _, duplicate := models[entry.Model]; duplicate {
			panic("duplicate bundled ZenVeo model ID")
		}
		models[entry.Model] = entry
	}
	return catalog.Entries, models
}

func zenVeoSeedanceCatalogEntries() []SeedanceCatalogEntry {
	entries := make([]SeedanceCatalogEntry, 0, len(zenVeoVideoEntries))
	for _, entry := range zenVeoVideoEntries {
		entries = append(entries, entry.SeedanceCatalogEntry)
	}
	return entries
}

func isZenVeoVideoModelID(model string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), zenVeoModelPrefix)
}

// The H3 IDs are scoped to MiniMax accounts. Their fixed resolution is
// selected by the upstream ID (2K corresponds to the studio's 1440p tier).
var zenVeoH3Entries = []zenVeoVideoEntry{
	{SeedanceCatalogEntry: SeedanceCatalogEntry{Model: "zenveo-h3-768", Name: "H3 标清版", Resolution: "768p", MinSeconds: 5, MaxSeconds: 15, MaxReferenceImages: 5}, UpstreamModel: "H3-768"},
	{SeedanceCatalogEntry: SeedanceCatalogEntry{Model: "zenveo-h3-2k", Name: "H3 高清版", Resolution: "1440p", MinSeconds: 5, MaxSeconds: 15, MaxReferenceImages: 9}, UpstreamModel: "H3-2K", MaxReferenceVideos: 3, MaxReferenceAudios: 3},
}

func zenVeoH3Catalog() []MiniMaxCatalogEntry {
	entries := make([]MiniMaxCatalogEntry, 0, len(zenVeoH3Entries))
	for _, e := range zenVeoH3Entries {
		entries = append(entries, MiniMaxCatalogEntry{Model: e.Model, Name: e.Name, Note: "ZenVeo", Resolution: e.Resolution, MinSeconds: e.MinSeconds, MaxSeconds: e.MaxSeconds, MaxReferenceImages: e.MaxReferenceImages, PerRequest: e.PerRequest})
	}
	return entries
}

func zenVeoH3Entry(model string) (zenVeoVideoEntry, bool) {
	for _, e := range zenVeoH3Entries {
		if strings.EqualFold(e.Model, model) {
			return e, true
		}
	}
	return zenVeoVideoEntry{}, false
}

func isZenVeoVideoAccount(account *Account) bool {
	if account == nil || account.Type != AccountTypeAPIKey || (account.Platform != PlatformDeepseek && (account.Platform != PlatformMiniMax || account.IsCodingPlan())) {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(account.GetCredential("base_url")))
	if err != nil || u.Scheme != "https" || u.User != nil ||
		(!strings.EqualFold(u.Hostname(), "zenveo.vip") && !strings.EqualFold(u.Hostname(), "www.v6k.top")) ||
		(u.Port() != "" && u.Port() != "443") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return false
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	return path == "" || path == "/v1"
}

func (a *Account) supportsZenVeoVideoModel(model string) bool {
	model = strings.ToLower(strings.TrimSpace(model))
	if !isZenVeoVideoAccount(a) {
		return false
	}
	entry, ok := zenVeoVideoModels[model]
	if a.Platform == PlatformMiniMax {
		entry, ok = zenVeoH3Entry(model)
	}
	return ok && a.GetModelMapping()[model] == entry.UpstreamModel
}

// Sync has two sources: the bundled, priced video capabilities and the current
// key's live allowlist. Neither can independently enable a CatBee model.
func (s *AccountTestService) fetchZenVeoVideoModelCatalog(ctx context.Context, account *Account) (*UpstreamModelCatalog, error) {
	if err := account.ValidateInitialProxy(); err != nil {
		return nil, err
	}
	key := strings.TrimSpace(account.GetCredential("api_key"))
	if key == "" || s.httpUpstream == nil {
		return nil, newUpstreamModelSyncConfigError("ZenVeo API key or upstream HTTP client is missing", nil)
	}
	base, err := s.validateUpstreamBaseURL(account.GetCredential("base_url"))
	if err != nil {
		return nil, newUpstreamModelSyncConfigError("Invalid ZenVeo base URL", err)
	}
	req, err := http.NewRequestWithContext(WithHTTPUpstreamRedirectsDisabled(ctx), http.MethodGet, buildV1ModelsURL(base), nil)
	if err != nil {
		return nil, newUpstreamModelSyncConfigError("Invalid ZenVeo model list URL", err)
	}
	account.ApplyHeaderOverrides(req.Header)
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	body, err := s.readUpstreamModelsResponse(req, account)
	if err != nil {
		return nil, err
	}
	var response struct {
		Data          []struct{ ID string } `json:"data"`
		HasMore       bool                  `json:"has_more"`
		NextPageToken string                `json:"nextPageToken"`
	}
	if err := json.Unmarshal(body, &response); err != nil || response.Data == nil {
		return nil, newUpstreamModelSyncUpstreamError("Invalid ZenVeo model list response", err)
	}
	if response.HasMore || response.NextPageToken != "" {
		return skippedUpstreamModelSync("unverified_catalog", nil), nil
	}
	seen := make(map[string]bool, len(response.Data))
	for _, row := range response.Data {
		// Other categories may contain spaces (e.g. Midjourney v8.2).
		// Only exact matches with our validated video catalog are exposed.
		if strings.TrimSpace(row.ID) == "" || seen[row.ID] {
			return nil, newUpstreamModelSyncUpstreamError("Invalid ZenVeo model list entry", nil)
		}
		seen[row.ID] = true
	}
	entries := zenVeoVideoEntries
	if account.Platform == PlatformMiniMax {
		entries = zenVeoH3Entries
	}
	models := make([]string, 0, len(entries))
	mapping := make(map[string]string)
	for _, entry := range entries {
		if seen[entry.UpstreamModel] {
			models = append(models, entry.UpstreamModel)
			mapping[entry.Model] = entry.UpstreamModel
		}
	}
	if len(mapping) == 0 {
		// An empty replacement must not leave a DeepSeek account with its
		// generic model defaults or hide every model after a Key scope change.
		return skippedUpstreamModelSync("empty", nil), nil
	}
	slices.Sort(models)
	return &UpstreamModelCatalog{Models: models, ModelMapping: mapping, DiscoverySource: "upstream"}, nil
}

var zenVeoVideoRelay = openAIVideosRelay{
	Name: "ZenVeo", Capability: OpenAIEndpointCapabilitySeedanceVideo,
	Create: SeedanceVideoEndpointCreate, Status: SeedanceVideoEndpointStatus, Content: SeedanceVideoEndpointContent,
	TaskPrefix: "seedance-video:", AccountRequirementErrMsg: "ZenVeo video requires a DeepSeek API key account with the ZenVeo base URL",
	PrepareCreate: prepareZenVeoVideoCreate, UploadImages: (*OpenAIGatewayService).uploadZenVeoDataImages,
	DirectContent: true, RequireStatusID: true,
	Completed: func(body []byte) bool { return zenVeoVideoState(body) == "complete" },
	State:     zenVeoVideoState, RewriteClient: rewriteZenVeoVideoBody,
}

func miniMaxH3RelayForAccount(account *Account) openAIVideosRelay {
	if !isZenVeoVideoAccount(account) || account.Platform != PlatformMiniMax {
		return miniMaxH3Relay
	}
	relay := zenVeoVideoRelay
	relay.Capability = OpenAIEndpointCapabilityMiniMaxH3
	relay.Create, relay.Status, relay.Content = MiniMaxH3EndpointCreate, MiniMaxH3EndpointStatus, MiniMaxH3EndpointContent
	relay.TaskPrefix = miniMaxH3Relay.TaskPrefix
	relay.AccountRequirementErrMsg = miniMaxH3Relay.AccountRequirementErrMsg
	return relay
}

func prepareZenVeoVideoCreate(account *Account, body []byte, result *OpenAIForwardResult) ([]byte, error) {
	parse := ParseSeedanceVideoRequest
	if account.Platform == PlatformMiniMax {
		parse = ParseMiniMaxH3Request
	}
	info, err := parse(body)
	if err != nil {
		return nil, err
	}
	model := strings.ToLower(info.Model)
	if !account.supportsZenVeoVideoModel(model) {
		return nil, fmt.Errorf("ZenVeo model is not enabled on this account")
	}
	entry := zenVeoVideoModels[model]
	if account.Platform == PlatformMiniMax {
		entry, _ = zenVeoH3Entry(model)
	}
	fields, err := parseZenVeoVideoFields(body, entry)
	if err != nil {
		return nil, err
	}
	resolution := info.Resolution
	if resolution == "2k" || resolution == "4k" {
		resolution = strings.ToUpper(resolution)
	}
	out := map[string]any{"model": entry.UpstreamModel, "prompt": info.Prompt, "seconds": info.DurationSeconds, "resolution": resolution}
	// ZenVeo documents that some fixed-resolution models reject resolution.
	if account.Platform == PlatformMiniMax {
		delete(out, "resolution")
	}
	if fields.ratio != "" {
		out["ratio"] = fields.ratio
	}
	for name, values := range map[string][]string{"images": fields.images, "videos": fields.videos, "audios": fields.audios} {
		if len(values) > 0 {
			out[name] = values
		}
	}
	result.Model, result.BillingModel, result.UpstreamModel = model, model, entry.UpstreamModel
	result.VideoResolution, result.VideoDurationSeconds = info.Resolution, info.DurationSeconds
	return json.Marshal(out)
}

type zenVeoVideoFields struct {
	ratio                  string
	images, videos, audios []string
}

func parseZenVeoVideoFields(body []byte, entry zenVeoVideoEntry) (zenVeoVideoFields, error) {
	fields := zenVeoVideoFields{ratio: miniMaxH3Ratio(body)}
	if fields.ratio != "" && !slices.Contains(seedanceCatalogAspectRatios, fields.ratio) && fields.ratio != "9:21" {
		return fields, fmt.Errorf("invalid ZenVeo aspect ratio")
	}
	if ratio := strings.TrimSpace(gjson.GetBytes(body, "aspect_ratio").String()); ratio != "" && ratio != fields.ratio {
		return fields, fmt.Errorf("ratio and aspect_ratio must match")
	}
	if mode := gjson.GetBytes(body, "omni_reference_task_type"); mode.Exists() && mode.String() != "reference" {
		return fields, fmt.Errorf("ZenVeo gateway supports reference generation, not video editing or extension")
	}
	for _, field := range []string{"input_reference", "start_frame", "end_frame", "size", "generate_audio"} {
		if v := gjson.GetBytes(body, field); v.Exists() && v.Type != gjson.Null {
			return fields, fmt.Errorf("ZenVeo gateway does not support %s", field)
		}
	}
	for _, media := range []struct {
		name  string
		limit int
		paths []string
		urls  *[]string
	}{
		{"images", entry.MaxReferenceImages, []string{"images", "reference_images", "reference_image_urls", "image_refs", "references.images", "references.image"}, &fields.images},
		{"videos", entry.MaxReferenceVideos, []string{"videos", "reference_videos", "reference_video_urls", "video_refs", "metadata.video_urls", "metadata.videos"}, &fields.videos},
		{"audios", entry.MaxReferenceAudios, []string{"audios", "reference_audios", "reference_audio_urls", "audio_refs", "metadata.audio_urls", "metadata.audios"}, &fields.audios},
	} {
		for _, path := range media.paths {
			field := gjson.GetBytes(body, path)
			if !field.Exists() || field.Type == gjson.Null {
				continue
			}
			if len(*media.urls) > 0 {
				return fields, fmt.Errorf("use only one ZenVeo %s field", media.name)
			}
			if !field.IsArray() {
				return fields, fmt.Errorf("ZenVeo %s must be an array of URLs", path)
			}
			for _, item := range field.Array() {
				if item.IsObject() {
					item = item.Get("url")
				}
				raw := strings.TrimSpace(item.String())
				if item.Type != gjson.String || !(isPublicHTTPMediaURL(raw) || media.name == "images" && strings.HasPrefix(strings.ToLower(raw), "data:")) {
					return fields, fmt.Errorf("ZenVeo %s requires direct HTTP(S) URLs or inline reference images", path)
				}
				*media.urls = append(*media.urls, raw)
				if len(*media.urls) > media.limit {
					return fields, fmt.Errorf("ZenVeo model %s accepts at most %d %s", entry.Model, media.limit, media.name)
				}
			}
		}
	}
	return fields, nil
}

func zenVeoVideoState(body []byte) string {
	if v := gjson.GetBytes(body, "error"); v.Exists() && v.Type != gjson.Null {
		return "failed"
	}
	switch gjson.GetBytes(body, "status").String() {
	case "completed":
		return "complete" // ZenVeo's status schema makes url optional.
	case "failed", "canceled", "cancelled", "expired", "rejected":
		return "failed"
	default:
		return "pending"
	}
}

func rewriteZenVeoVideoBody(body []byte) []byte {
	// Only the gateway content route should be exposed, never a temporary CDN URL.
	for _, path := range []string{"url", "result_url", "video_url", "download_url", "metadata.url", "result.url"} {
		if out, err := sjson.DeleteBytes(body, path); err == nil {
			body = out
		}
	}
	if model := gjson.GetBytes(body, "model").String(); model != "" {
		if out, err := sjson.SetBytes(body, "model", zenVeoModelPrefix+strings.ToLower(model)); err == nil {
			body = out
		}
	}
	if zenVeoVideoState(body) == "complete" {
		id := gjson.GetBytes(body, "id").String()
		if validateUpstreamPathSegment("ZenVeo task ID", id) == nil {
			if out, err := sjson.SetBytes(body, "url", "/v1/videos/"+id+"/content"); err == nil {
				body = out
			}
		}
	}
	return body
}

func (s *OpenAIGatewayService) uploadZenVeoDataImages(ctx context.Context, account *Account, base, token string, body []byte) ([]byte, error) {
	decoder := &ImageResultUploader{maxDownloadBytes: 25 << 20} // gateway-side per-file cap
	for i, image := range gjson.GetBytes(body, "images").Array() {
		if !strings.HasPrefix(strings.ToLower(image.String()), "data:") {
			continue
		}
		data, contentType, err := decoder.decodeImageDataURL(image.String())
		if err != nil {
			return nil, fmt.Errorf("invalid ZenVeo reference image: %w", err)
		}
		if !slices.Contains([]string{"image/png", "image/jpeg", "image/webp"}, contentType) || detectedImageContentType(data) != contentType {
			return nil, fmt.Errorf("ZenVeo reference images must be PNG, JPEG or WebP")
		}
		raw, err := s.uploadZenVeoImage(ctx, account, base, token, contentType, data)
		if err != nil {
			return nil, err
		}
		body, err = sjson.SetBytes(body, fmt.Sprintf("images.%d", i), raw)
		if err != nil {
			return nil, err
		}
	}
	return body, nil
}

func (s *OpenAIGatewayService) uploadZenVeoImage(ctx context.Context, account *Account, base, token, contentType string, data []byte) (string, error) {
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	headers := textproto.MIMEHeader{}
	headers.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="reference%s"`, imageExtension(contentType)))
	headers.Set("Content-Type", contentType)
	part, err := writer.CreatePart(headers)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(data); err != nil {
		return "", err
	}
	if err := writer.Close(); err != nil {
		return "", err
	}
	target := strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1") + "/v1/media"
	req, err := http.NewRequestWithContext(WithHTTPUpstreamRedirectsDisabled(ctx), http.MethodPost, target, &form)
	if err != nil {
		return "", err
	}
	account.ApplyHeaderOverrides(req.Header)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	resp, err := s.httpUpstream.Do(req, relayAccountProxy(account), account.ID, account.Concurrency)
	if err != nil {
		return "", fmt.Errorf("ZenVeo reference image upload failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("ZenVeo reference image upload failed (HTTP %d)", resp.StatusCode)
	}
	const maxBody = 1 << 20
	payload, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil || len(payload) > maxBody || !gjson.ValidBytes(payload) {
		return "", fmt.Errorf("invalid ZenVeo reference image upload response")
	}
	raw := gjson.GetBytes(payload, "url").String()
	// The upload URL can be on the provider's CDN. It only goes back into the
	// create JSON; neither this server nor the caller sends credentials there.
	if !validMiniMaxH3OutputURL(raw) {
		return "", fmt.Errorf("ZenVeo reference image upload returned an invalid URL")
	}
	return raw, nil
}
