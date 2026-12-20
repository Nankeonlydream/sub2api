package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestClaudeProtectionBodyBoundariesAndUsage(t *testing.T) {
	c, rec := newClaudeHeaderWaitTestContext(t)
	defer WrapClaudeMessagesHeaderWait(c, true)()
	svc := newStreamingResponseTestGatewayService()
	svc.cfg.Gateway.ClaudePassthroughKeepalive = true
	svc.cfg.Gateway.StreamKeepaliveInterval = 1
	pr, pw := io.Pipe()
	defer pr.Close()
	resp := &http.Response{Header: http.Header{"Content-Type": {"text/event-stream; charset=utf-8"}}, StatusCode: 200, Body: pr}
	const first = "event: message_start\r\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":9}}}\r\n\r\n"
	const last = "event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":3}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	go func() {
		defer pw.Close()
		time.Sleep(1200 * time.Millisecond)
		_, _ = io.WriteString(pw, first[:27])
		time.Sleep(1200 * time.Millisecond)
		_, _ = io.WriteString(pw, first[27:])
		time.Sleep(1200 * time.Millisecond)
		_, _ = io.WriteString(pw, last)
	}()
	result, err := svc.relayAnthropicPayload(context.Background(), resp, c, &Account{}, true, time.Now())
	require.NoError(t, err)
	require.Contains(t, rec.Body.String(), first)
	require.Equal(t, first+last, strings.ReplaceAll(rec.Body.String(), ": keepalive\n\n", ""))
	require.GreaterOrEqual(t, strings.Count(rec.Body.String(), ": keepalive"), 2)
	require.Equal(t, len(first+last), GatewayKeepaliveAdjustedWrittenSize(c))
	require.False(t, ClaudeOnlyHeartbeats(c))
	require.GreaterOrEqual(t, *result.firstTokenMs, 1100)
	require.Equal(t, 9, result.usage.InputTokens)
	require.Equal(t, 3, result.usage.OutputTokens)
	require.True(t, result.passthroughUsage.complete())
}

func TestClaudeProtectionUpstreamTimeoutAndCancel(t *testing.T) {
	for _, cancelEarly := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		pr, pw := io.Pipe()
		count := 0
		read, stop := newClaudeIdleRead(ctx, pr, 5*time.Millisecond, 100*time.Millisecond, func() error { count++; return nil })
		if cancelEarly {
			cancel()
		}
		_, err := read(make([]byte, 10))
		stop()
		cancel()
		pw.Close()
		if cancelEarly {
			require.ErrorIs(t, err, context.Canceled)
			require.Zero(t, count)
		} else {
			require.ErrorContains(t, err, "interval timeout")
			require.Positive(t, count)
		}
	}
}

func TestClaudeProtectionStrictAndCommittedErrors(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		enabled, ping, compressed bool
		status                    int
	}{
		{"strict", false, false, false, 429}, {"fast error", true, false, false, 429}, {"queued error", true, true, false, 429}, {"unexpected gzip", true, true, true, 200}, {"preserve gzip", true, false, true, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := newClaudeHeaderWaitTestContext(t)
			if tc.ping {
				c.Header("Content-Type", "text/event-stream")
				n, err := c.Writer.WriteString("event: ping\ndata: {}\n\n")
				require.NoError(t, err)
				c.Set(GatewayQueueHeartbeatBytesKey, n)
				require.True(t, ClaudeOnlyHeartbeats(c))
			}
			defer WrapClaudeMessagesHeaderWait(c, true)()
			svc := newStreamingResponseTestGatewayService()
			svc.cfg.Gateway.ClaudePassthroughKeepalive = tc.enabled
			svc.cfg.Gateway.StreamKeepaliveInterval = 10
			require.False(t, svc.ClaudePassthroughKeepalive(false))
			hdr := http.Header{"Content-Type": {"application/json"}}
			if tc.compressed {
				hdr.Set("Content-Type", "text/event-stream")
				hdr.Set("Content-Encoding", "gzip")
			}
			resp := &http.Response{Header: hdr, StatusCode: tc.status, Body: io.NopCloser(strings.NewReader("opaque-upstream"))}
			_, err := svc.relayAnthropicPayload(context.Background(), resp, c, &Account{}, true, time.Now())
			if tc.ping {
				require.Error(t, err)
				require.Equal(t, 200, rec.Code)
				require.NotContains(t, rec.Body.String(), "opaque-upstream")
				require.Equal(t, 1, strings.Count(rec.Body.String(), "event: error"))
				require.False(t, ClaudeOnlyHeartbeats(c))
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.status, rec.Code)
				require.Equal(t, "opaque-upstream", rec.Body.String())
			}
		})
	}
}

func TestClaudeProtectionLongTimeout(t *testing.T) {
	c, _ := newClaudeHeaderWaitTestContext(t)
	svc := newStreamingResponseTestGatewayService()
	cfg := svc.cfg
	cfg.Gateway.StreamDataIntervalTimeout = 180
	cfg.Gateway.ClaudeLongStreamDataIntervalTimeout = 300
	require.Equal(t, 180*time.Second, claudeStreamIdleTimeout(c, cfg))
	c.Set(claudeLargeStreamKey, true)
	require.Equal(t, 300*time.Second, claudeStreamIdleTimeout(c, cfg))
	cfg.Gateway.StreamDataIntervalTimeout = 0
	require.Zero(t, claudeStreamIdleTimeout(c, cfg))
}

func TestClaudeProtectionBedrockHeaderAndBody(t *testing.T) {
	c, rec := newClaudeHeaderWaitTestContext(t)
	defer WrapClaudeMessagesHeaderWait(c, true)()
	svc := newStreamingResponseTestGatewayService()
	svc.cfg.Gateway.StreamKeepaliveInterval = 1
	up := &claudeSlowHeaderUpstream{delay: 1200 * time.Millisecond}
	svc.httpUpstream = up
	acc := &Account{ID: 77, Platform: PlatformAnthropic, Type: AccountTypeBedrock, Credentials: map[string]any{"auth_mode": "apikey"}}
	resp, err := svc.executeBedrockUpstream(context.Background(), c, acc, []byte(`{}`), "claude-test", "us-east-1", true, nil, "test", "")
	require.NoError(t, err)
	resp.Body.Close()
	require.True(t, ClaudeOnlyHeartbeats(c))
	require.Equal(t, 1, up.calls)
	pr, pw := io.Pipe()
	defer pr.Close()
	resp.Body = pr
	go func() { time.Sleep(1200 * time.Millisecond); pw.Close() }()
	result, err := svc.handleBedrockStreamingResponse(context.Background(), resp, c, acc, time.Now(), "claude-test")
	require.NoError(t, err)
	require.Nil(t, result.firstTokenMs)
	require.True(t, ClaudeOnlyHeartbeats(c))
	require.GreaterOrEqual(t, strings.Count(rec.Body.String(), ": keepalive"), 2)
}
