package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// Only public pricing data and account-scoped IDs reach this admin response.
// A review never writes a model, account mapping or group price.
type ZenReviewRequest struct {
	GroupID   int64  `json:"group_id"`
	AccountID int64  `json:"account_id"`
	Revision  string `json:"revision"`
	Accept    string `json:"accept"`
	Model     string `json:"model"`
}
type zenAccountOption struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}
type ZenReview struct {
	Accounts  []zenAccountOption `json:"accounts"`
	AccountID int64              `json:"account_id"`
	Digest    string             `json:"digest"`
	Rows      []zenReviewRow     `json:"rows"`
}
type zenReviewRow struct {
	ID           string             `json:"id"`
	Status       string             `json:"status"`
	Model        string             `json:"model,omitempty"`
	Resolution   string             `json:"resolution,omitempty"`
	Linked       bool               `json:"linked"`
	Description  string             `json:"description"`
	Prices       map[string]float64 `json:"prices"`
	Previous     map[string]float64 `json:"previous,omitempty"`
	PreviousUnit string             `json:"previous_unit,omitempty"`
	Unit         string             `json:"unit"`
	Surcharge    bool               `json:"surcharge"`
	Changes      []string           `json:"changes"`
	Draft        *zenVeoVideoEntry  `json:"draft,omitempty"`
}
type zenPublicPrice struct {
	ID          string   `json:"model_name"`
	Category    string   `json:"display_category"`
	Description string   `json:"description"`
	Resolutions []string `json:"allowed_resolutions"`
	Endpoints   []string `json:"supported_endpoint_types"`
	Expr        string   `json:"billing_expr"`
}
type zenPriceMark struct {
	Prices  map[string]float64 `json:"prices"`
	Unit    string             `json:"unit"`
	Formula string             `json:"formula"`
	Params  string             `json:"params"`
}

var (
	zenFamily     = regexp.MustCompile(`(?i)(?:seedanc[eo]?|seadanc[eo]?|sedanco|jsadanco|dola|sd[._-]?v?[0-9])`)
	zenResolution = regexp.MustCompile(`(?i)(?:^|/|-)(480|720|768|1080|2k|4k)p?(?:/|$)`)
	zenDuration   = regexp.MustCompile(`(?:^|/)([0-9]+)[-~–]([0-9]+)秒?(?:/|$)`)
	zenRefs       = regexp.MustCompile(`^([0-9]+)图(?:([0-9]+)音)?(?:([0-9]+)视)?(?:/|$)`)
	// Only parse the provider's narrow declarative format. Never run expressions.
	zenPriceTier = regexp.MustCompile(`^tier\("(base|480p|720p|768p|1080p|2[kK]|4[kK])",\s*(?:u\("reference_video_seconds"\)\s*\*\s*([0-9.]+)\s*\+\s*)?u\("(video_count|video_seconds)"\)\s*\*\s*([0-9.]+)\)`)
	zenBranch    = regexp.MustCompile(`^u\("resolution"\)\s*==\s*"([0-9]+[pKk])"\s*\?\s*`)
)

func zenRates(p zenPublicPrice) (map[string]float64, string, bool) {
	expr := strings.TrimSpace(p.Expr)
	rates := map[string]float64{}
	unit := ""
	extra := false
	for len(expr) > 0 {
		branch := zenBranch.FindStringSubmatch(expr)
		if branch != nil {
			expr = expr[len(branch[0]):]
		}
		m := zenPriceTier.FindStringSubmatch(expr)
		if m == nil || (branch != nil && !strings.EqualFold(branch[1], m[1])) || (unit != "" && unit != m[3]) {
			return nil, "", false
		}
		tier := strings.ToLower(m[1])
		if _, dup := rates[tier]; dup || (tier == "base" && (branch != nil || len(rates) > 0)) {
			return nil, "", false
		}
		unit = m[3]
		price, err := strconv.ParseFloat(m[4], 64)
		if err != nil {
			return nil, "", false
		}
		rates[tier] = price
		if m[2] != "" {
			fee, err := strconv.ParseFloat(m[2], 64)
			if err != nil {
				return nil, "", false
			}
			extra = extra || fee > 0
		}
		expr = strings.TrimSpace(expr[len(m[0]):])
		if branch == nil {
			if expr != "" {
				return nil, "", false
			}
			break
		}
		if !strings.HasPrefix(expr, ":") {
			return nil, "", false
		}
		expr = strings.TrimSpace(expr[1:])
		if expr == "" {
			return nil, "", false
		}
	}
	if len(p.Resolutions) > 0 && rates["base"] == 0 {
		filtered := map[string]float64{}
		for _, r := range p.Resolutions {
			r = strings.ToLower(r)
			if rates[r] <= 0 {
				return nil, "", false
			}
			filtered[r] = rates[r]
		}
		rates = filtered
	}
	for _, v := range rates {
		if v <= 0 {
			return nil, "", false
		}
	}
	return rates, unit, extra
}

func zenRes(s string) string {
	m := zenResolution.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	v := strings.ToLower(m[1])
	if !strings.HasSuffix(v, "k") {
		v += "p"
	}
	return v
}
func zenFingerprint(v any) string {
	raw, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
func zenBundledMarks() map[string]zenPriceMark {
	var bundle struct {
		Entries []struct {
			ID    string  `json:"upstream_model"`
			Price float64 `json:"upstream_unit_price"`
			Clip  bool    `json:"per_request"`
		} `json:"entries"`
	}
	_ = json.Unmarshal(zenVeoCatalogJSON, &bundle)
	marks := map[string]zenPriceMark{}
	for _, e := range bundle.Entries {
		unit := "video_seconds"
		if e.Clip {
			unit = "video_count"
		}
		marks[e.ID] = zenPriceMark{Prices: map[string]float64{"base": e.Price}, Unit: unit}
	}
	return marks
}
func zenCompare(p zenPublicPrice, saved *zenVeoVideoEntry, before zenPriceMark) (zenReviewRow, zenPriceMark) {
	rates, unit, extra := zenRates(p)
	r := zenReviewRow{ID: p.ID, Status: "new", Description: p.Description, Prices: rates, Unit: unit, Surcharge: extra, Changes: []string{}}
	if saved != nil {
		r.Model = saved.Model
		r.Resolution = saved.Resolution
		r.Status = "listed"
	}
	warn := func(code string) {
		if !slices.Contains(r.Changes, code) {
			r.Changes = append(r.Changes, code)
		}
	}
	if !slices.Contains(p.Endpoints, "openai-video") || p.Category != "video" {
		warn("endpoint")
	}
	if len(rates) == 0 || unit == "" {
		warn("unknown")
	}
	if extra {
		warn("extra")
	}
	res := zenRes(p.Description)
	suffix := zenRes(p.ID)
	if res != "" && suffix != "" && res != suffix {
		warn("resolution")
	}
	if res == "" {
		res = suffix
	}
	if len(p.Resolutions) > 1 {
		if saved != nil && slices.ContainsFunc(p.Resolutions, func(v string) bool { return strings.EqualFold(v, saved.Resolution) }) && (rates[saved.Resolution] > 0 || rates["base"] > 0) {
			res = saved.Resolution
		} else {
			warn("multi")
		}
	}
	if len(p.Resolutions) == 1 {
		v := strings.ToLower(p.Resolutions[0])
		if res != "" && res != v {
			warn("resolution")
		}
		res = v
	}
	if len(p.Resolutions) <= 1 && !slices.Contains([]string{"480p", "720p", "768p", "1080p", "2k", "4k"}, res) {
		warn("resolution")
	}
	if len(rates) > 0 && rates["base"] == 0 && len(p.Resolutions) <= 1 && rates[res] == 0 {
		warn("resolution")
	}
	if saved != nil && saved.Resolution != res {
		warn("resolution")
	}
	draft := zenVeoVideoEntry{UpstreamModel: p.ID, SeedanceCatalogEntry: SeedanceCatalogEntry{
		Model: zenVeoModelPrefix + strings.ToLower(p.ID), Name: strings.ReplaceAll(zenResolution.ReplaceAllString(p.ID, ""), "按条", ""), Resolution: res, PerRequest: unit == "video_count",
	}}
	if saved != nil && draft.PerRequest != saved.PerRequest {
		warn("unit")
	}
	dur := zenDuration.FindStringSubmatch(p.Description)
	refs := zenRefs.FindStringSubmatch(p.Description)
	if dur == nil || refs == nil {
		warn("params")
	} else {
		draft.MinSeconds, _ = strconv.Atoi(dur[1])
		draft.MaxSeconds, _ = strconv.Atoi(dur[2])
		draft.MaxReferenceImages, _ = strconv.Atoi(refs[1])
		draft.MaxReferenceAudios, _ = strconv.Atoi(refs[2])
		draft.MaxReferenceVideos, _ = strconv.Atoi(refs[3])
		if saved != nil && (saved.MinSeconds < draft.MinSeconds || saved.MaxSeconds > draft.MaxSeconds || saved.MaxReferenceImages > draft.MaxReferenceImages || saved.MaxReferenceAudios > draft.MaxReferenceAudios || saved.MaxReferenceVideos > draft.MaxReferenceVideos) {
			warn("limits")
		}
	}
	if strings.Contains(p.ID, "2.6") {
		warn("family")
	}
	if _, err := normalizeZenVeo([]zenVeoVideoEntry{draft}); err != nil && len(r.Changes) == 0 {
		warn("params")
	}
	// Each upstream ID has a single baseline shared by all of its tiers.
	baselineRes := res
	if len(p.Resolutions) > 1 {
		baselineRes = zenRes(p.Description)
	}
	mark := zenPriceMark{Prices: rates, Unit: unit, Formula: zenFingerprint(p.Expr), Params: zenFingerprint([]any{baselineRes, p.Resolutions, dur, refs, p.Endpoints})}
	if before.Unit != "" && unit != "" {
		changed := before.Unit != unit || before.Formula != "" && before.Formula != mark.Formula
		if before.Formula == "" {
			v := rates["base"]
			if v == 0 {
				v = rates[res]
			}
			changed = changed || v != before.Prices["base"]
		}
		if changed {
			warn("price")
			r.Previous = before.Prices
			r.PreviousUnit = before.Unit
		}
		if before.Params != "" && before.Params != mark.Params {
			warn("paramsChanged")
		}
	}
	if saved == nil && len(r.Changes) == 0 {
		r.Draft = &draft
	}
	return r, mark
}

func (s *AccountTestService) zenReviewSource(ctx context.Context, a *Account) (map[string]bool, map[string]zenPublicPrice, error) {
	fail := infraerrors.New(502, "ZENVEO_SOURCE", "上游清单或价表不完整，未更改配置，请稍后重试")
	if !isZenVeoVideoAccount(a) || a.Platform != PlatformDeepseek {
		return nil, nil, fail
	}
	ids, err := s.zenVeoIDs(ctx, a)
	if err != nil || len(ids) == 0 {
		return nil, nil, fail
	}
	base, _ := url.Parse(strings.TrimSpace(a.GetCredential("base_url")))
	req, err := http.NewRequestWithContext(WithHTTPUpstreamRedirectsDisabled(ctx), http.MethodGet, "https://"+base.Host+"/api/pricing", nil)
	if err != nil {
		return nil, nil, fail
	}
	req.Header.Set("Accept", "application/json")
	body, err := s.readUpstreamModelsResponse(req, a)
	var payload struct {
		Success bool             `json:"success"`
		HasMore bool             `json:"has_more"`
		Next    string           `json:"next_page_token"`
		Token   string           `json:"nextPageToken"`
		Data    []zenPublicPrice `json:"data"`
	}
	if err != nil || json.Unmarshal(body, &payload) != nil || !payload.Success || payload.HasMore || payload.Next != "" || payload.Token != "" || len(payload.Data) == 0 {
		return nil, nil, fail
	}
	prices := make(map[string]zenPublicPrice)
	videos := 0
	for _, p := range payload.Data {
		if _, exists := prices[p.ID]; exists || p.ID == "" {
			return nil, nil, fail
		}
		prices[p.ID] = p
		if p.Category == "video" && ids[p.ID] {
			videos++
		}
	}
	if videos == 0 {
		return nil, nil, fail
	}
	return ids, prices, nil
}

func (s *AccountTestService) CheckZenVeo(ctx context.Context, req ZenReviewRequest, link bool) (ZenReview, error) {
	var out ZenReview
	if s == nil || s.accountRepo == nil || s.settingService == nil {
		return out, errors.New("review not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	accounts, err := s.accountRepo.ListByGroup(ctx, req.GroupID)
	if err != nil {
		return out, err
	}
	var a *Account
	for i := range accounts {
		v := &accounts[i]
		if !isZenVeoVideoAccount(v) || v.Platform != PlatformDeepseek || v.IsCredentialShadow() {
			continue
		}
		out.Accounts = append(out.Accounts, zenAccountOption{v.ID, v.Name})
		if v.ID == req.AccountID || (req.AccountID == 0 && a == nil) {
			a = v
		}
	}
	if a == nil {
		return out, infraerrors.BadRequest("ZENVEO_ACCOUNT", "当前分组没有匹配的启用中 ZenVeo 账号")
	}
	out.AccountID = a.ID
	ids, prices, err := s.zenReviewSource(ctx, a)
	if err != nil {
		return out, err
	}
	catalog, err := s.settingService.GetZenVeoCatalog(ctx)
	if err != nil {
		return out, err
	}
	stale := infraerrors.Conflict("ZENVEO_CHANGED", "账号、清单或报价有变化，请重新打开核对")
	if req.Revision != catalog.Revision {
		return out, stale
	}
	baselineKey := fmt.Sprintf("zenveo_review_v1_%d", a.ID)
	raw, err := s.settingService.settingRepo.GetValue(ctx, baselineKey)
	marks := zenBundledMarks()
	if err == nil {
		if json.Unmarshal([]byte(raw), &marks) != nil || marks == nil {
			return out, errors.New("invalid ZenVeo review baseline")
		}
	} else if !errors.Is(err, ErrSettingNotFound) {
		return out, err
	}
	saved := map[string][]*zenVeoVideoEntry{}
	mapping := rawUpstreamModelMapping(a)
	for i := range catalog.Entries {
		e := &catalog.Entries[i]
		saved[e.UpstreamModel] = append(saved[e.UpstreamModel], e)
		if !ids[e.UpstreamModel] || prices[e.UpstreamModel].ID == "" {
			status := "missing"
			if ids[e.UpstreamModel] {
				status = "noPrice"
			} else if prices[e.UpstreamModel].ID != "" {
				status = "noAccess"
			}
			out.Rows = append(out.Rows, zenReviewRow{ID: e.UpstreamModel, Model: e.Model, Resolution: e.Resolution, Status: status, Changes: []string{}})
		}
	}
	for id, p := range prices {
		if !ids[id] {
			if saved[id] == nil && p.Category == "video" && zenFamily.MatchString(id) {
				out.Rows = append(out.Rows, zenReviewRow{ID: id, Status: "noAccess", Description: p.Description, Changes: []string{}})
			}
			continue
		}
		if saved[id] == nil && (p.Category != "video" || !zenFamily.MatchString(id)) {
			continue
		}
		tiers := saved[id]
		if len(tiers) == 0 {
			tiers = []*zenVeoVideoEntry{nil}
		}
		before := marks[id]
		for _, tier := range tiers {
			r, m := zenCompare(p, tier, before)
			if r.Model != "" {
				r.Linked = mapping[r.Model] == id
			}
			if r.Draft != nil {
				for _, e := range catalog.Entries {
					if e.Model == r.Draft.Model {
						r.Draft = nil
						r.Changes = append(r.Changes, "collision")
						break
					}
				}
			}
			out.Rows = append(out.Rows, r)
			if m.Unit != "" && len(m.Prices) > 0 {
				marks[id] = m
			}
		}
	}
	for id := range ids {
		if _, priced := prices[id]; !priced && saved[id] == nil && zenFamily.MatchString(id) {
			out.Rows = append(out.Rows, zenReviewRow{ID: id, Status: "noPrice", Changes: []string{}})
		}
	}
	slices.SortFunc(out.Rows, func(a, b zenReviewRow) int {
		if a.ID == b.ID {
			return strings.Compare(a.Model, b.Model)
		}
		return strings.Compare(a.ID, b.ID)
	})
	out.Digest = zenFingerprint([]any{req.GroupID, a.ID, catalog.Revision, out.Rows, marks})
	if req.Accept != "" || link {
		if req.AccountID != a.ID || req.Accept != out.Digest {
			return out, stale
		}
		if link {
			// Add only the explicitly selected, saved mapping. Never replace an
			// existing route or drop models missing from a transient upstream response.
			repo, ok := s.accountRepo.(UpstreamModelMappingSyncRepository)
			if !ok {
				return out, errors.New("mapping persistence unavailable")
			}
			for i := range out.Rows {
				r := &out.Rows[i]
				if r.Status != "listed" || r.Model != req.Model || r.Linked || len(r.Changes) != 0 {
					continue
				}
				if _, exists := mapping[r.Model]; exists {
					return out, stale
				}
				mapping[r.Model] = r.ID
				applied, err := repo.UpdateUpstreamModelMappingIfUnchanged(ctx, a, mapping)
				if err != nil {
					return out, err
				}
				if !applied {
					return out, stale
				}
				r.Linked = true
				return out, nil
			}
			return out, stale
		}
		encoded, err := json.Marshal(marks)
		if err != nil {
			return out, err
		}
		if err = s.settingService.settingRepo.Set(ctx, baselineKey, string(encoded)); err != nil {
			return out, err
		}
	}
	return out, nil
}
