package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

// A 400/404 that only says the probe model does not exist says nothing about
// the /v1/responses endpoint: the verdict must stay inconclusive and the
// account capability must not be overwritten with "unsupported".
func TestResponsesProbeModelUnavailableIsInconclusive(t *testing.T) {
	for _, body := range []string{
		`{"error":{"message":"Model \"gpt-5.6-luna\" is not supported by any configured account in this group"}}`,
		`{"error":{"message":"Unknown provider for model gpt-5.6-luna"}}`,
		`{"error":{"type":"model_not_found","message":"Model codex-auto-review is not supported by any configured account in this group"}}`,
		`{"error":{"code":"model_not_available"}}`,
		`{"error":{"message":"The model missing does not exist"}}`,
	} {
		require.False(t, responsesProbeVerdictIsConclusive(404, []byte(body)))
		require.True(t, decideResponsesProbeSupport(404, []byte(body)))
		updates := make(chan map[string]any, 1)
		account := Account{ID: 96, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test", "base_url": "https://upstream.example"}}
		repo := &snapshotUpdateAccountRepo{stubOpenAIAccountRepo: stubOpenAIAccountRepo{accounts: []Account{account}}, updateExtraCalls: updates}
		svc := &AccountTestService{accountRepo: repo, cfg: &config.Config{}, httpUpstream: &httpUpstreamRecorder{resp: &http.Response{
			StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)),
		}}}
		svc.ProbeOpenAIAPIKeyResponsesSupport(context.Background(), account.ID)
		select {
		case <-updates:
			t.Fatal("a model failure must not overwrite the account endpoint capability")
		default:
		}
	}
	// A plain 404/405 still means the endpoint does not exist.
	require.True(t, responsesProbeVerdictIsConclusive(404, []byte("404 page not found")))
	require.False(t, decideResponsesProbeSupport(404, []byte("404 page not found")))
	require.False(t, decideResponsesProbeSupport(405, nil))
}

func TestSelectResponsesProbeModelPrefersGeneralTextModel(t *testing.T) {
	account := &Account{Credentials: map[string]any{"model_mapping": map[string]any{
		"codex-auto-review": "codex-auto-review", "gpt-image-2": "gpt-image-2", "gpt-5.5": "gpt-5.5",
	}}}
	require.Equal(t, "gpt-5.5", selectResponsesProbeModel(account))
}

func TestResponsesProbeMultiModel404(t *testing.T) {
	account := &Account{Extra: map[string]any{"openai_responses_supported": true}, Credentials: map[string]any{
		"model_mapping": map[string]any{"legacy": "gpt-5.6-luna", "sol": "gpt-6.2-sol", "primary": "gpt-6.3-astra"},
	}}
	model := selectResponsesProbeModel(account)
	require.Equal(t, "gpt-6.3-astra", model)
	generic := []byte(`{"error":{"message":"Not Found"}}`)
	require.True(t, ambiguousResponsesProbe404(account, model, 404, generic))
	require.True(t, ambiguousResponsesProbe404(account, "gpt-5.6-luna", 404, generic))
	require.False(t, ambiguousResponsesProbe404(account, model, 405, generic))
	require.False(t, ambiguousResponsesProbe404(account, model, 404, []byte("404 page not found")))
	require.False(t, ambiguousResponsesProbe404(account, model, 404, []byte("Cannot POST /v1/responses")))
	account.Extra = nil
	require.False(t, ambiguousResponsesProbe404(account, model, 404, generic))
}
