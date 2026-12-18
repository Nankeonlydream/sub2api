package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestClaudeJSONFastAndDisabled(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		c, rec := newClaudeHeaderWaitTestContext(t)
		original := c.Writer
		svc := newStreamingResponseTestGatewayService()
		svc.cfg.Gateway.ClaudeJSONKeepalive = enabled
		restore := svc.WrapClaudeMessagesJSON(c, "claude-test", time.Now())
		if enabled {
			c.Writer.(*claudeJSONWriter).wait()()
		} else {
			require.Same(t, original, c.Writer)
		}
		c.JSON(429, claudeErrorJSON("rate_limit_error", "slow down"))
		restore()
		require.Same(t, original, c.Writer)
		require.Equal(t, 429, rec.Code)
		require.False(t, rec.Flushed)
		require.True(t, strings.HasPrefix(rec.Body.String(), "{"))
	}
}

func TestClaudeJSONAfterHeartbeat(t *testing.T) {
	for _, kind := range []string{"retry", "error", "empty", "html", "gzip", "tooLarge"} {
		t.Run(kind, func(t *testing.T) {
			c, rec := newClaudeHeaderWaitTestContext(t)
			signal := &headerWaitFlushSignalWriter{ResponseWriter: c.Writer, flushed: make(chan struct{}, 2)}
			c.Writer = signal
			svc := newStreamingResponseTestGatewayService()
			svc.cfg.Gateway.ClaudeJSONKeepalive = true
			restore := svc.WrapClaudeMessagesJSON(c, "claude-test", time.Now().Add(-time.Minute))
			w := c.Writer.(*claudeJSONWriter)
			stop := w.wait()
			waitHeaderWaitBeat(t, signal.flushed)
			stop()
			require.True(t, ClaudeJSONCommitted(c))
			require.Equal(t, -1, GatewayKeepaliveAdjustedWrittenSize(c))
			require.Equal(t, " \n", rec.Body.String())
			require.Equal(t, "no", rec.Header().Get("X-Accel-Buffering"))
			const success = `{"type":"message","usage":{"input_tokens":9,"output_tokens":3}}`
			want := string(gatewayTransportFailoverBody)
			status := 502
			switch kind {
			case "retry":
				next := w.next
				w.wait()()
				require.Equal(t, next, w.next)
				svc.responseHeaderFilter = compileResponseHeaderFilter(svc.cfg)
				usage, err := svc.handleNonStreamingResponse(context.Background(), &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(success))}, c, newAnthropicAPIKeyAccountForTest(), "claude-test", "claude-test")
				require.NoError(t, err)
				require.Equal(t, 9, usage.InputTokens)
				require.Equal(t, 3, usage.OutputTokens)
				require.Equal(t, len(success), GatewayKeepaliveAdjustedWrittenSize(c))
				want = success
				status = 0
			case "error":
				c.JSON(429, claudeErrorJSON("rate_limit_error", "slow down"))
				status = 429
				want = `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`
			case "html":
				c.Data(400, "text/html", []byte("<body>rejected</body>"))
				status = 400
			case "gzip":
				c.Data(400, "application/json", []byte{0x1f, 0x8b, 0x08})
				status = 400
			case "tooLarge":
				_, err := handleAnthropicRequestTooLarge(c, &http.Response{StatusCode: 413})
				require.Error(t, err)
				status = 413
				want = `{"type":"error","error":{"type":"request_too_large","message":"` + anthropicRequestTooLargeMessage + `"}}`
			}
			if kind != "empty" {
				c.JSON(502, claudeErrorJSON("api_error", "duplicate"))
			}
			restore()
			require.Equal(t, 200, rec.Code)
			require.JSONEq(t, want, rec.Body.String())
			ops, ok := GetOpsStreamError(c)
			require.Equal(t, status != 0, ok)
			require.Equal(t, status, ops.IntendedStatus)
		})
	}
}

func TestClaudeJSONCancelAndPassthrough(t *testing.T) {
	for _, passthrough := range []bool{true, false} {
		c, rec := newClaudeHeaderWaitTestContext(t)
		svc := newStreamingResponseTestGatewayService()
		svc.cfg.Gateway.ClaudeJSONKeepalive = true
		svc.httpUpstream = &claudeSlowHeaderUpstream{delay: 20 * time.Millisecond}
		account := newAnthropicAPIKeyAccountForTest()
		ctx, cancel := context.WithCancel(c.Request.Context())
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		if !passthrough {
			account.Extra = nil
			cancel()
		}
		restore := svc.WrapClaudeMessagesJSON(c, "claude-test", time.Now().Add(-time.Minute))
		req := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		resp, err := svc.doClaudeUpstreamWithHeaderWaitKeepalive(c, false, req, "", account, nil)
		require.NoError(t, err)
		resp.Body.Close()
		restore()
		require.Empty(t, rec.Body.String())
		if passthrough {
			require.Empty(t, req.Header.Get("Accept-Encoding"))
		} else {
			require.Equal(t, "identity", req.Header.Get("Accept-Encoding"))
		}
	}
}
