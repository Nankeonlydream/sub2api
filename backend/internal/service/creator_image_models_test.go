package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCreatorImageModels(t *testing.T) {
	for _, tc := range []struct {
		name, platform, model string
		visible               bool
	}{
		{"【首选推荐】GPT 6.3 Astra", PlatformOpenAI, "gpt-6.3-astra", false},
		{"【稳定优化】GPT 6.3 Astra", PlatformOpenAI, "", false},
		{"【企业级】GPT 6.3 Astra", PlatformOpenAI, "gpt-image-2", true},
		{"New group", PlatformOpenAI, "gpt-image-1.5", true},
		{"【标准生图】GPT Image", PlatformOpenAI, "gpt-6.3-astra", false},
		{"【标准生图】GPT Image 2.6 (超分)", PlatformOpenAI, "gpt-image-2.6-sunburst", true},
		{"【官方生图】GPT Image 2.6 (1.5K)", PlatformOpenAI, "gpt-image-2", true},
		{"【原生Adobe】GPT Adobe Image (原生4K)", PlatformOpenAI, "gpt-image-2", true},
		{"【原生Adobe】fixed", PlatformOpenAI, "gpt-image-2-4k", false},
		{"【正价号池】Gemini Ultra", PlatformGemini, "gemini-4-pro", false},
		{"【正品官渠】Google Gemini", PlatformGemini, "gemini-3-pro-image-preview", true},
		{"【香蕉生图】Nano Banana", PlatformGemini, "gemini-3.1-flash-image", true},
		{"Grok images", PlatformGrok, "grok-imagine-video-1.5", false},
		{"Grok chat", PlatformGrok, "grok-4.7", false},
		{"Grok Ultra", PlatformGrok, "grok-imagine-image-quality", true},
		{"Grok no explicit catalog", PlatformGrok, "", false},
		{"Grok wildcard", PlatformGrok, "grok-imagine-image*", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			group := &Group{ID: 77, Name: tc.name, Platform: tc.platform, Status: StatusActive, AllowImageGeneration: true}
			mapping := map[string]any{}
			if tc.model != "" {
				mapping[tc.model] = tc.model
			}
			account := Account{Platform: tc.platform, Type: AccountTypeAPIKey, Credentials: map[string]any{"model_mapping": mapping}}
			repo := &modelsListAccountRepoStub{byGroup: map[int64][]Account{77: {account, account}}}
			svc := &GatewayService{accountRepo: repo}
			check := func(denied []string, want ...string) {
				t.Helper()
				got, err := svc.CreatorImageModels(t.Context(), group, denied)
				require.NoError(t, err)
				require.Equal(t, want, got)
			}
			if !tc.visible {
				check(nil)
				return
			}
			check(nil, tc.model)
			check([]string{tc.model})
			if account.IsGrok() {
				blocked := account
				blocked.Extra = map[string]any{GrokMediaEligibleExtraKey: false}
				repo.byGroup[77] = []Account{blocked}
				check(nil)
				repo.byGroup[77] = []Account{account}
			}
			group.AllowImageGeneration = false
			check(nil)
			group.AllowImageGeneration = true
			group.ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{"chat-only"}}
			check(nil)
			group.ModelAllowlist = GroupModelAllowlist{}
			account.AccountGroups = []AccountGroup{{GroupID: 77, AllowedModels: []string{"chat-only"}}}
			repo.byGroup[77] = []Account{account}
			check(nil)
			repo.byGroup[77] = nil
			check(nil)
		})
	}
}

func TestCreatorImageModelsTracksGPTCatalogChanges(t *testing.T) {
	group := &Group{ID: 77, Name: "GPT 6.3 Astra", Platform: PlatformOpenAI, Status: StatusActive, AllowImageGeneration: true}
	repo := &modelsListAccountRepoStub{byGroup: make(map[int64][]Account)}
	svc := &GatewayService{accountRepo: repo}
	check := func(mapping map[string]any, want ...string) {
		t.Helper()
		repo.byGroup[group.ID] = []Account{{
			Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
			Credentials: map[string]any{"model_mapping": mapping},
		}}
		got, err := svc.CreatorImageModels(t.Context(), group, nil)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	check(map[string]any{})
	check(map[string]any{"gpt-image-2": "gpt-image-2", "gpt-image-1": "gpt-image-1"}, "gpt-image-1", "gpt-image-2")
	check(map[string]any{"gpt-image-2": "gpt-image-2"}, "gpt-image-2")
	check(map[string]any{"gpt-6.3-astra": "gpt-6.3-astra"})
}
