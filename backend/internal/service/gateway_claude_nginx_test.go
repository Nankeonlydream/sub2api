//go:build claude_nginx

package service

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// This test uses Docker Desktop's host.docker.internal to reach a loopback-only
// test server. All provider requests go to an in-memory fake. Run from backend:
// go test -tags claude_nginx ./internal/service -run '^TestLocalNginxClaude$' -v -count=1
type localDelayedClaude struct {
	anthropicHTTPUpstreamRecorder
	delay time.Duration
}

func (u *localDelayedClaude) DoWithTLS(r *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	select {
	case <-r.Context().Done():
		return nil, r.Context().Err()
	case <-time.After(u.delay):
	}
	return u.Do(r, "", 0, 0)
}

func TestLocalNginxClaude(t *testing.T) {
	const events = `event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":9}}}

event: message_delta
data: {"type":"message_delta","usage":{"output_tokens":3}}

event: message_stop
data: {"type":"message_stop"}

`
	const message = `{"type":"message","model":"claude-test","content":[],"usage":{"input_tokens":9,"output_tokens":3}}`
	cases := map[string]time.Duration{"jsonHeaders": 150 * time.Second, "jsonBody": 150 * time.Second, "fast": time.Second, "headers150": 150 * time.Second, "body210": 210 * time.Second, "headers300": 300 * time.Second}
	router := gin.New()
	router.POST("/v1/messages", func(c *gin.Context) {
		name := c.Query("case")
		delay, ok := cases[name]
		if !ok {
			c.Status(http.StatusBadRequest)
			return
		}
		cfg := &config.Config{Gateway: config.GatewayConfig{
			ClaudeJSONKeepalive: true, ClaudePassthroughKeepalive: true, StreamKeepaliveInterval: 10,
			StreamDataIntervalTimeout: 180, ClaudeLongStreamDataIntervalTimeout: 300,
		}}
		up := &localDelayedClaude{delay: delay}
		up.resp = &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(events))}
		ctx := c.Request.Context()
		account := newAnthropicAPIKeyAccountForTest()
		stream := !strings.HasPrefix(name, "json")
		payload := events
		if !stream {
			account.Extra = nil
			payload = message
			up.resp.Header.Set("Content-Type", "application/json")
			up.resp.Body = io.NopCloser(strings.NewReader(message))
		}
		if name == "body210" || name == "jsonBody" {
			up.delay = 0
			pr, pw := io.Pipe()
			up.resp.Body = pr
			go func() {
				defer pw.Close()
				select {
				case <-ctx.Done():
				case <-time.After(delay):
					_, _ = io.WriteString(pw, payload)
				}
			}()
		}
		svc := &GatewayService{cfg: cfg, httpUpstream: up, rateLimitService: &RateLimitService{}, responseHeaderFilter: compileResponseHeaderFilter(cfg), deferredService: &DeferredService{}}
		defer WrapClaudeMessagesHeaderWait(c, stream)()
		if !stream {
			defer svc.WrapClaudeMessagesJSON(c, "claude-test", time.Now())()
		}
		body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 512<<10))
		if err != nil {
			t.Error(err)
			return
		}
		res, err := svc.Forward(ctx, c, account, &ParsedRequest{Body: NewRequestBodyRef(body), Model: "claude-test", Stream: stream})
		// First-token timing starts inside the gateway, after request parsing and
		// account selection. Allow a small margin before comparing with an upstream
		// delay that starts at the test handler's ingress boundary.
		if err != nil || res == nil || (stream && (res.FirstTokenMs == nil || *res.FirstTokenMs+1000 < int(delay.Milliseconds()))) || res.Usage.InputTokens != 9 || res.Usage.OutputTokens != 3 {
			t.Errorf("%s result=%+v err=%v", name, res, err)
		}
	})
	origin := httptest.NewServer(router)
	t.Cleanup(origin.Close)
	conf := fmt.Sprintf(`server {
 listen 8080;
 location = /v1/messages {
  proxy_pass %s;
  proxy_http_version 1.1;
  proxy_buffering off;
  proxy_cache off;
  gzip off;
  proxy_read_timeout 120s;
 }
}`, strings.Replace(origin.URL, "127.0.0.1", "host.docker.internal", 1))
	path := filepath.Join(t.TempDir(), "default.conf")
	require.NoError(t, os.WriteFile(path, []byte(conf), 0644))
	out, err := exec.Command("docker", "run", "-d", "--rm", "-p", "127.0.0.1::8080", "-v", path+":/etc/nginx/conf.d/default.conf:ro", "nginx:alpine").Output()
	require.NoError(t, err)
	id := strings.TrimSpace(string(out))
	t.Cleanup(func() {
		if err := exec.Command("docker", "rm", "-f", id).Run(); err != nil {
			t.Error(err)
		}
	})
	addr, err := exec.Command("docker", "port", id, "8080/tcp").Output()
	require.NoError(t, err)
	endpoint := "http://" + strings.TrimSpace(string(addr)) + "/v1/messages"
	probe := http.Client{Timeout: time.Second}
	require.Eventually(t, func() bool {
		r, err := probe.Post(endpoint, "application/json", nil)
		if err != nil {
			return false
		}
		r.Body.Close()
		return r.StatusCode == http.StatusBadRequest
	}, 15*time.Second, 200*time.Millisecond)
	for name, delay := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := `{"model":"claude-test","stream":true,"messages":[{"role":"user","content":"` + strings.Repeat("a", 300000) + `"}]}`
			if strings.HasPrefix(name, "json") {
				body = strings.Replace(body, `"stream":true`, `"stream":false`, 1)
			}
			client := http.Client{Timeout: delay + 20*time.Second}
			last := time.Now()
			resp, err := client.Post(endpoint+"?case="+name, "application/json", strings.NewReader(body))
			require.NoError(t, err)
			defer resp.Body.Close()
			require.Equal(t, 200, resp.StatusCode)
			require.Contains(t, resp.Header.Get("Cache-Control"), "no-transform")
			sc := bufio.NewScanner(resp.Body)
			var got strings.Builder
			var maxGap time.Duration
			for sc.Scan() {
				now := time.Now()
				if gap := now.Sub(last); gap > maxGap {
					maxGap = gap
				}
				last = now
				got.WriteString(sc.Text() + "\n")
			}
			require.NoError(t, sc.Err())
			if strings.HasPrefix(name, "json") {
				require.JSONEq(t, message, got.String())
				require.Contains(t, resp.Header.Get("Content-Type"), "application/json")
				beats := strings.Count(got.String(), " \n")
				t.Logf("delay=%v JSON beats=%d maxGap=%v", delay, beats, maxGap)
				require.GreaterOrEqual(t, beats, 5)
				require.Less(t, maxGap, 65*time.Second)
				return
			}
			beats := strings.Count(got.String(), ": keepalive\n\n")
			t.Logf("delay=%v beats=%d maxGap=%v", delay, beats, maxGap)
			require.Equal(t, events, strings.ReplaceAll(got.String(), ": keepalive\n\n", ""))
			require.Less(t, maxGap, 15*time.Second)
			if name == "fast" {
				require.Zero(t, beats)
			} else {
				require.GreaterOrEqual(t, beats, int(delay/(10*time.Second))-1)
			}
		})
	}
}
