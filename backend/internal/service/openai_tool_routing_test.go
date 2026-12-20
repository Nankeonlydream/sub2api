//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestOpenAIToolRouteMappedAccount(t *testing.T) {
	const model = "gpt-6.3-astra"
	const cap = OpenAIEndpointCapabilityChatCompletions
	for _, tc := range []struct {
		name, body, requested, mapped string
		allowed                       bool
	}{
		{"native tools", `{"tools":[{"type":"function","name":"lookup"}]}`, model, model, false},
		{"legacy functions", `{"functions":[{"name":"lookup"}]}`, model, model, false},
		{"additional tools", `{"input":[{"type":"additional_tools","tools":[{"type":"custom","name":"exec"}]}]}`, "alias", model, false},
		{"other responses model", `{"tools":[{"type":"function"}]}`, "alias", "gpt-6.2-sol", false},
		{"mapped to chat capable model", `{"tools":[{"type":"function"}]}`, model, "gpt-4o", true},
		{"empty tools", `{"tools":[],"input":"hello"}`, model, model, true},
		{"text mentions tools", `{"input":"additional_tools"}`, model, model, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := forceChatResponsesFallbackAccount()
			a.Credentials["model_mapping"] = map[string]any{tc.requested: tc.mapped}
			ctx := WithOpenAIToolRequest(context.Background(), []byte(tc.body))
			check := func(allow bool) {
				t.Helper()
				require.Equal(t, allow, isOpenAICompatibleAccountEligibleForRequest(ctx, a, nil, PlatformOpenAI, tc.requested, false, cap))
				require.Equal(t, allow, accountSupportsOpenAICapabilitiesForRequest(ctx, a, tc.requested, cap, ""))
			}
			check(tc.allowed)
			a.Extra = map[string]any{"openai_responses_supported": false}
			check(tc.allowed)
			a.Extra["openai_responses_mode"] = "force_responses"
			check(true)
			a.Extra = nil
			check(true)
		})
	}
}

func TestOpenAIToolRouteScheduler(t *testing.T) {
	defer resetOpenAIAdvancedSchedulerSettingCacheForTest()
	const model = "gpt-6.3-astra"
	groupID := int64(10114)
	chat := rawChatCompletionsTestAccount()
	chat.Extra = map[string]any{"openai_responses_supported": false}
	native := rawChatCompletionsTestAccount()
	native.ID = chat.ID + 1
	native.Extra = map[string]any{"openai_responses_supported": true}
	for _, advanced := range []string{"false", "true"} {
		t.Run("advanced="+advanced, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Gateway.Scheduling.LoadBatchEnabled = true
			selectAccount := func(ctx context.Context, accounts []Account) (*AccountSelectionResult, error) {
				svc := &OpenAIGatewayService{
					accountRepo:        schedulerTestOpenAIAccountRepo{accounts: accounts},
					cache:              &schedulerTestGatewayCache{sessionBindings: map[string]int64{"session": chat.ID}},
					cfg:                cfg,
					rateLimitService:   newOpenAIAdvancedSchedulerRateLimitService(advanced),
					concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{}),
				}
				sel, _, err := svc.SelectAccountWithSchedulerForCapability(ctx, &groupID, "", "session", model, nil, OpenAIUpstreamTransportAny, OpenAIEndpointCapabilityChatCompletions, false, false, true, PlatformOpenAI)
				return sel, err
			}
			ctx := WithOpenAIToolRequest(context.Background(), []byte(`{"tools":[{"type":"function","name":"lookup"}]}`))
			selected, err := selectAccount(ctx, []Account{*chat, *native})
			require.NoError(t, err)
			require.NotNil(t, selected)
			require.Equal(t, native.ID, selected.Account.ID)
			selected, err = selectAccount(ctx, []Account{*chat})
			require.Error(t, err)
			require.Nil(t, selected)
			selected, err = selectAccount(WithOpenAIToolRequest(ctx, []byte(`{"input":"hello"}`)), []Account{*chat})
			require.NoError(t, err)
			require.NotNil(t, selected)
			require.Equal(t, chat.ID, selected.Account.ID)
		})
	}
}
