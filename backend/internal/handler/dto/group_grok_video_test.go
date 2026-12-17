package dto

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGrokVideoGroupAvailability(t *testing.T) {
	g := &service.Group{Platform: service.PlatformGrok, AllowImageGeneration: true, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{"grok-4.*", "grok-imagine-image*", "muse-video"}}}
	public := GroupFromService(g)
	require.True(t, public.GrokVideoDisabled)
	require.True(t, public.AllowImageGeneration)
	body, err := json.Marshal(public)
	require.NoError(t, err)
	require.NotContains(t, string(body), "model_allowlist")
	require.Contains(t, string(body), `"grok_video_disabled":true`)
	require.Equal(t, []string{"grok-4.7", "grok-imagine-image", "muse-video"}, g.ModelAllowlist.FilterForListing([]string{"grok-imagine-video", "grok-imagine-video-1.5", "TTP-grok", "grok-imagine-image", "muse-video", "grok-4.7"}))
	g.VideoModelPrices = map[string]map[string]float64{service.SeedanceVideoPriceFamily: {"ttp-grok": 0.02, "muse-video": 0.03}}
	require.True(t, g.GrokVideoDisabled())
	for _, model := range []string{"TTP-grok", "grok-imagine-video*", "grok-imagine-video-1.5"} {
		g.ModelAllowlist.Models = []string{model}
		require.False(t, g.GrokVideoDisabled())
	}
	g.ModelAllowlist = service.GroupModelAllowlist{}
	require.False(t, GroupFromService(g).GrokVideoDisabled)
}
