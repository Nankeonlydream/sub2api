package service

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
)

const (
	GatewayQueueHeartbeatBytesKey = "gateway_stream_heartbeat_bytes"
	claudeLargeStreamKey          = "claude_large_stream"
)

func claudeStreamIdleTimeout(c *gin.Context, cfg *config.Config) time.Duration {
	if cfg == nil || cfg.Gateway.StreamDataIntervalTimeout <= 0 {
		return 0
	}
	seconds := cfg.Gateway.StreamDataIntervalTimeout
	if c != nil && c.GetBool(claudeLargeStreamKey) {
		seconds = max(seconds, cfg.Gateway.ClaudeLongStreamDataIntervalTimeout)
	}
	return time.Duration(seconds) * time.Second
}

func (s *GatewayService) ClaudePassthroughKeepalive(stream bool) bool {
	return stream && s != nil && s.cfg != nil && s.cfg.Gateway.ClaudePassthroughKeepalive && s.cfg.Gateway.StreamKeepaliveInterval > 0
}

// Only a queue ping or a previous attempt's prelude may precede a new POST.
func ClaudeOnlyHeartbeats(c *gin.Context) bool {
	if c == nil || c.Writer == nil || !isSSECommitted(c.Writer) || c.Writer.Size() <= 0 {
		return false
	}
	size := GatewayKeepaliveAdjustedWrittenSize(c)
	return size == -1 || (size > 0 && size == c.GetInt(GatewayQueueHeartbeatBytesKey))
}

var errClaudeStreamIdle = errors.New("Claude passthrough stream data interval timeout")

func writeClaudeHeartbeat(c *gin.Context) error {
	n, err := c.Writer.WriteString(": keepalive\n\n")
	recordOpenAIStreamKeepaliveBytes(c, n)
	if err != nil {
		return err
	}
	return FlushGatewayResponse(c.Writer)
}

func writeClaudePassthroughFailure(c *gin.Context, status int) {
	if status < 400 {
		status = http.StatusBadGateway
	}
	// The installed Claude writer converts this to a single SSE error. Never
	// forward a compressed body, an HTML error page or partial JSON into SSE.
	c.Writer.WriteHeader(status)
	_, _ = c.Writer.WriteString(`{"type":"error","error":{"type":"api_error","message":"Upstream streaming request failed"}}`)
}

func isPlainClaudeStream(resp *http.Response) bool {
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	enc := strings.TrimSpace(resp.Header.Get("Content-Encoding"))
	return resp.StatusCode == http.StatusOK && err == nil && media == "text/event-stream" && (enc == "" || strings.EqualFold(enc, "identity"))
}

// The request goroutine owns all writes. The reader can have at most one
// outstanding Read and cannot reuse the buffer until the next call. Closing
// the response body on exit interrupts a pending read.
func newClaudeIdleRead(ctx context.Context, body io.ReadCloser, interval, timeout time.Duration, beat func() error) (func([]byte) (int, error), func()) {
	type result struct {
		n   int
		err error
	}
	requests := make(chan []byte)
	results := make(chan result)
	done := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		for {
			select {
			case <-done:
				return
			case p := <-requests:
				n, err := body.Read(p)
				select {
				case <-done:
					return
				case results <- result{n, err}:
				}
			}
		}
	}()
	// A comment is only safe after a complete blank line, never after a
	// transport chunk ending inside a field, UTF-8 codepoint or tool argument.
	boundary, lineEmpty := true, true
	beatTimer := time.NewTimer(interval)
	var idleTimer *time.Timer
	var idle <-chan time.Time
	if timeout > 0 {
		idleTimer = time.NewTimer(timeout)
		idle = idleTimer.C
	}
	read := func(p []byte) (int, error) {
		requests <- p
		for {
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-idle:
				if boundary && ctx.Err() == nil {
					return 0, errClaudeStreamIdle
				}
				return 0, errors.New("Claude passthrough stalled inside an SSE event")
			case <-beatTimer.C:
				if boundary && ctx.Err() == nil {
					if err := beat(); err != nil {
						return 0, err
					}
				}
				beatTimer.Reset(interval)
			case r := <-results:
				if r.n > 0 {
					for _, b := range p[:r.n] {
						if b == '\n' {
							boundary, lineEmpty = lineEmpty, true
						} else {
							boundary = false
							if b != '\r' {
								lineEmpty = false
							}
						}
					}
					beatTimer.Reset(interval)
					if idleTimer != nil {
						idleTimer.Reset(timeout)
					}
				}
				return r.n, r.err
			}
		}
	}
	return read, func() {
		beatTimer.Stop()
		if idleTimer != nil {
			idleTimer.Stop()
		}
		close(done)
		_ = body.Close()
		<-exited
	}
}
