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

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const zenVeoModelPrefix = "zenveo-"

var zenVeoAspectRatios = []string{"1:1", "3:4", "4:3", "16:9", "9:16", "21:9", "9:21"}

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

// ZenVeoCreatorEntry exposes reference limits without exposing the upstream route.
type ZenVeoCreatorEntry struct {
	SeedanceCatalogEntry
	MaxReferenceVideos int `json:"max_reference_videos"`
	MaxReferenceAudios int `json:"max_reference_audios"`
}

func zenVeoSeedanceCatalogEntries() []ZenVeoCreatorEntry {
	catalog := currentZenVeo()
	entries := make([]ZenVeoCreatorEntry, 0, len(catalog.entries))
	for _, entry := range catalog.entries {
		entries = append(entries, ZenVeoCreatorEntry{entry.SeedanceCatalogEntry, entry.MaxReferenceVideos, entry.MaxReferenceAudios})
	}
	return entries
}

func isZenVeoVideoModelID(model string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), zenVeoModelPrefix)
}

func isZenVeoVideoAccount(account *Account) bool {
	if account == nil || account.Type != AccountTypeAPIKey || (account.Platform != PlatformDeepseek && account.Platform != PlatformMiniMax) {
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
	if a.Platform == PlatformMiniMax {
		tier, ok := lookupMiniMaxH3Tier(model)
		return ok && tier.ZenEntry != nil && a.GetModelMapping()[model] == tier.ZenEntry.UpstreamModel
	}
	entry, ok := currentZenVeo().models[model]
	return ok && a.GetModelMapping()[model] == entry.UpstreamModel
}

// Sync has two sources: the managed video capabilities and the current
// key's live allowlist. Neither can independently enable a CatBee model.
func (s *AccountTestService) fetchZenVeoVideoModelCatalog(ctx context.Context, account *Account) (*UpstreamModelCatalog, error) {
	seen, err := s.zenVeoIDs(ctx, account)
	if err != nil {
		return nil, err
	}
	if seen == nil {
		return skippedUpstreamModelSync("unverified_catalog", nil), nil
	}
	entries := currentZenVeo().entries
	if account.Platform == PlatformMiniMax {
		entries = zenH3Entries()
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
	return &UpstreamModelCatalog{Models: slices.Compact(models), ModelMapping: mapping, DiscoverySource: "upstream"}, nil
}
func (s *AccountTestService) zenVeoIDs(ctx context.Context, account *Account) (map[string]bool, error) {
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
		Success       *bool                 `json:"success"`
		Next          string                `json:"next_page_token"`
		HasMore       bool                  `json:"has_more"`
		NextPageToken string                `json:"nextPageToken"`
	}
	if err := json.Unmarshal(body, &response); err != nil || response.Data == nil {
		return nil, newUpstreamModelSyncUpstreamError("Invalid ZenVeo model list response", err)
	}
	if (response.Success != nil && !*response.Success) || response.Next != "" || response.HasMore || response.NextPageToken != "" {
		return nil, nil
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
	return seen, nil
}

var zenVeoVideoRelay = openAIVideosRelay{
	Name: "ZenVeo", Capability: OpenAIEndpointCapabilitySeedanceVideo,
	Create: SeedanceVideoEndpointCreate, Status: SeedanceVideoEndpointStatus, Content: SeedanceVideoEndpointContent,
	TaskPrefix: "seedance-video:", AccountRequirementErrMsg: "ZenVeo video requires a DeepSeek API key account with the ZenVeo base URL",
	PrepareCreate: prepareZenVeoVideoCreate, UploadReferences: (*OpenAIGatewayService).uploadZenVeoReferences,
	DirectContent: true, RequireStatusID: true,
	StreamRedirect: func(ctx context.Context, c *gin.Context, location string) (bool, error) {
		return streamZenVeoContent(ctx, c, location, zenVeoMediaClient)
	},
	Completed: func(body []byte) bool { return zenVeoVideoState(body) == "complete" },
	State:     zenVeoVideoState, RewriteClient: rewriteZenVeoVideoBody,
}

func prepareZenVeoVideoCreate(account *Account, body []byte, result *OpenAIForwardResult) ([]byte, error) {
	parse := ParseSeedanceVideoRequest
	info, err := parse(body)
	if err != nil {
		return nil, err
	}
	model := strings.ToLower(info.Model)
	entry, ok := currentZenVeo().models[model]
	if !ok || !isZenVeoVideoAccount(account) || account.Platform != PlatformDeepseek || account.GetModelMapping()[model] != entry.UpstreamModel || entry.Resolution != info.Resolution || !entry.tier().allows(info.DurationSeconds) {
		return nil, fmt.Errorf("ZenVeo model is not enabled on this account")
	}
	return buildZenVideoBody(body, info, entry, result)
}

func buildZenVideoBody(body []byte, info GrokMediaRequestInfo, entry zenVeoVideoEntry, result *OpenAIForwardResult) ([]byte, error) {
	model := strings.ToLower(info.Model)
	fields, err := parseZenVeoVideoFields(body, entry)
	if err != nil {
		return nil, err
	}
	resolution := entry.Resolution
	if resolution == "2k" || resolution == "4k" {
		resolution = strings.ToUpper(resolution)
	}
	out := map[string]any{"model": entry.UpstreamModel, "prompt": info.Prompt, "seconds": info.DurationSeconds, "resolution": resolution}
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
	if fields.ratio != "" && (!slices.Contains(seedanceCatalogAspectRatios, fields.ratio) ||
		(len(entry.AspectRatios) > 0 && !slices.Contains(entry.AspectRatios, fields.ratio))) {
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
	inlineBytes := 0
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
				if item.Type != gjson.String {
					return fields, fmt.Errorf("invalid ZenVeo %s reference", media.name)
				}
				if strings.HasPrefix(raw, "data:") {
					if !strings.HasPrefix(strings.ToLower(raw[:min(len(raw), 16)]), "data:"+strings.TrimSuffix(media.name, "s")+"/") {
						return fields, fmt.Errorf("invalid ZenVeo %s reference type", media.name)
					}
					inlineBytes += len(raw)
					if inlineBytes > (64<<20)+8192 {
						return fields, fmt.Errorf("ZenVeo inline references exceed 48 MB")
					}
				} else if !isPublicHTTPMediaURL(raw) {
					return fields, fmt.Errorf("ZenVeo %s requires direct HTTP(S) URLs or inline references", media.name)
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
	return rewriteZenBody(body, currentZenVeo().entries, zenVeoModelPrefix)
}
func rewriteZenBody(body []byte, entries []zenVeoVideoEntry, prefix string) []byte {
	// Only the gateway content route should be exposed, never a temporary CDN URL.
	for _, path := range []string{"url", "result_url", "video_url", "download_url", "metadata.url", "result.url"} {
		if out, err := sjson.DeleteBytes(body, path); err == nil {
			body = out
		}
	}
	if model := gjson.GetBytes(body, "model").String(); model != "" {
		clientModel := prefix + strings.ToLower(model)
		resolution := gjson.GetBytes(body, "resolution").String()
		for _, e := range entries {
			if e.UpstreamModel == model && (strings.EqualFold(e.Resolution, resolution) || (prefix == zenH3Prefix && resolution == "")) {
				clientModel = e.Model
				break
			}
		}
		if out, err := sjson.SetBytes(body, "model", clientModel); err == nil {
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

func (s *OpenAIGatewayService) uploadZenVeoReference(ctx context.Context, account *Account, base, token, contentType, extension string, data []byte) (string, error) {
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	headers := textproto.MIMEHeader{}
	headers.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="reference%s"`, extension))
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
		return "", fmt.Errorf("ZenVeo reference media upload failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("ZenVeo reference media upload failed (HTTP %d)", resp.StatusCode)
	}
	const maxBody = 1 << 20
	payload, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil || len(payload) > maxBody || !gjson.ValidBytes(payload) {
		return "", fmt.Errorf("invalid ZenVeo reference media upload response")
	}
	raw := gjson.GetBytes(payload, "url").String()
	// The upload URL can be on the provider's CDN. It only goes back into the
	// create JSON; neither this server nor the caller sends credentials there.
	if !validMiniMaxH3OutputURL(raw) {
		return "", fmt.Errorf("ZenVeo reference media upload returned an invalid URL")
	}
	return raw, nil
}
