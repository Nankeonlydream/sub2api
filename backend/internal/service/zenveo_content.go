package service

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/gin-gonic/gin"
)

// ZenVeo issues a short-lived R2 URL. A browser redirect also forwards
// Creator-specific headers, which fail the storage host's CORS preflight.
var zenVeoStorageHost = regexp.MustCompile(`^[a-f0-9]{32}\.r2\.cloudflarestorage\.com$`)

var zenVeoMediaClient = func() *http.Client {
	client := NewVideoTaskMediaClient()
	client.Timeout = 5 * time.Minute // stream large videos without buffering in memory
	return client
}()

func streamZenVeoContent(ctx context.Context, c *gin.Context, location string, client *http.Client) (bool, error) {
	u, err := videoMediaURL(location)
	if err != nil || !zenVeoStorageHost.MatchString(u.Hostname()) {
		return false, errVideoTaskMedia
	}
	// Never copy account credentials, overrides, cookies or browser headers.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
	if err != nil {
		return false, errVideoTaskMedia
	}
	if h := c.GetHeader("Range"); h != "" {
		req.Header.Set("Range", h)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, errVideoTaskMedia
	} // URL may contain a signature
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return false, errVideoTaskMedia
	}
	if resp.Header.Get("Content-Type") == "" {
		return false, errVideoTaskMedia
	}
	if err = writeGrokMediaContentResponse(c, resp); err != nil {
		return false, errors.New("ZenVeo video stream invalid or incomplete")
	}
	return resp.StatusCode == http.StatusOK, nil
}
