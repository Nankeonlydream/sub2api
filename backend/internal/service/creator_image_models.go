package service

import (
	"context"
	"regexp"
	"slices"
	"strings"
)

// Studio selects 4K through the resolution control on the base model.
var creatorFixed4K = regexp.MustCompile(`(?i)(^|[-_])4k($|[-_])`)

func creatorImageModelFilter(group *Group) func(string) bool {
	if !group.IsActive() || !group.AllowImageGeneration {
		return nil
	}
	switch group.Platform {
	case PlatformOpenAI:
		return func(id string) bool {
			return IsGPTImageGenerationModel(id) && !(strings.HasPrefix(id, "gpt-image-2") && creatorFixed4K.MatchString(id))
		}
	case PlatformGemini, PlatformAntigravity:
		return isGeminiImageOutputModel
	case PlatformGrok:
		return func(id string) bool { return isGrokImageGenerationModel(id) && id != "grok-imagine-edit" }
	}
	return nil
}

// CreatorImageModels lists concrete public IDs configured on schedulable
// accounts or their group. Provider defaults alone do not establish support.
// The caller has already checked group access, including for users without keys.
func (s *GatewayService) CreatorImageModels(ctx context.Context, group *Group, denied []string) ([]string, error) {
	matches := creatorImageModelFilter(group)
	if matches == nil {
		return nil, nil
	}
	// Use the scheduler's group snapshot when available instead of reading
	// every candidate group from the database on each Studio visit.
	var accounts []Account
	var err error
	if s.schedulerSnapshot != nil {
		accounts, _, err = s.schedulerSnapshot.ListSchedulableAccounts(ctx, &group.ID, group.Platform, false)
	} else {
		accounts, err = s.accountRepo.ListSchedulableByGroupID(ctx, group.ID)
	}
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var result []string
	for i := range accounts {
		account := &accounts[i]
		if account.Platform != group.Platform && !mixedListingAccountAllowed(group.Platform, account) {
			continue
		}
		if account.IsGrok() && !account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityGrokMediaGeneration) {
			continue
		}
		if account.IsOpenAI() && !account.SupportsOpenAIImageCapability(OpenAIImagesCapabilityBasic) {
			continue
		}
		candidates := groupAllowedConcreteModels(account, &group.ID)
		if group.ModelAllowlistEnabled() {
			candidates = append(candidates, group.ModelAllowlist.Models...)
		}
		for name, target := range asAnyModelMapping(account.Credentials["model_mapping"]) {
			if value, ok := target.(string); ok && strings.TrimSpace(value) != "" {
				candidates = append(candidates, name)
			}
		}
		for _, name := range candidates {
			id := strings.TrimPrefix(strings.TrimSpace(name), "models/")
			if seen[id] || strings.Contains(id, "*") || !matches(strings.ToLower(id)) ||
				!group.ModelAllowlist.Allows(id) || UserGroupDeniesModel(denied, id) ||
				!account.IsModelAllowedInGroup(&group.ID, id) || !account.IsModelSupported(id) {
				continue
			}
			seen[id] = true
			result = append(result, id)
		}
	}
	slices.Sort(result)
	return result, nil
}
