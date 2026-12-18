package service

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// Only native, buffered Claude JSON can accept leading whitespace. In
// particular, do not change byte-for-byte passthrough or streaming routes.
func (s *GatewayService) WrapClaudeMessagesJSON(c *gin.Context, model string, start time.Time) func() {
	if s == nil || s.cfg == nil || !s.cfg.Gateway.ClaudeJSONKeepalive || c == nil || c.Request == nil || c.Request.URL.Path != "/v1/messages" || !strings.HasPrefix(strings.ToLower(model), "claude-") || c.Writer.Written() {
		return func() {}
	}
	w := &claudeJSONWriter{ResponseWriter: c.Writer, c: c, next: start.Add(time.Minute), interval: 15 * time.Second}
	c.Writer = w
	return func() {
		if c.Writer == w {
			if w.committed && !w.sent && c.Request.Context().Err() == nil {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write(gatewayTransportFailoverBody)
			}
			c.Writer = w.ResponseWriter
		}
	}
}

type claudeJSONWriter struct {
	gin.ResponseWriter
	c               *gin.Context
	next            time.Time
	interval        time.Duration
	committed, sent bool
	failure         int
	writeErr        error
}

func ClaudeJSONCommitted(c *gin.Context) bool {
	w, ok := c.Writer.(*claudeJSONWriter)
	return ok && w.committed
}

func (w *claudeJSONWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *claudeJSONWriter) WriteHeader(status int) {
	if !w.committed {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	if status >= 400 {
		w.failure = status
	}
}
func (w *claudeJSONWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }
func (w *claudeJSONWriter) Write(p []byte) (int, error) {
	if !w.committed {
		return w.ResponseWriter.Write(p)
	}
	if w.writeErr != nil {
		return 0, w.writeErr
	}
	if w.sent {
		return len(p), nil
	}
	// This path uses c.Data/c.JSON, each writing one complete JSON document.
	// Do not append a raw 400 page, SSE frame, or a second fallback error.
	n := len(p)
	if !json.Valid(p) || !gjson.ParseBytes(p).IsObject() || (w.failure != 0 && (gjson.GetBytes(p, "type").String() != "error" || !gjson.GetBytes(p, "error").IsObject())) {
		p = gatewayTransportFailoverBody
		if w.failure == 0 {
			w.failure = http.StatusBadGateway
		}
	}
	if w.failure != 0 {
		MarkOpsStreamFailure(w.c, gjson.GetBytes(p, "error.type").String(), "", gjson.GetBytes(p, "error.message").String(), w.failure)
	}
	w.sent = true
	_, w.writeErr = w.ResponseWriter.Write(p)
	if w.writeErr != nil {
		return 0, w.writeErr
	}
	return n, nil
}

// Start only around blocking transport calls and reads. The caller joins the
// timer before touching Gin again. The next deadline survives reads and retries.
func (w *claudeJSONWriter) wait() func() {
	if w.sent || w.writeErr != nil || w.c.Writer != w || (!w.committed && w.Written()) {
		return func() {}
	}
	done := make(chan struct{})
	stop := make(chan struct{})
	timer := time.AfterFunc(time.Until(w.next), func() {
		defer close(done)
		ctx := w.c.Request.Context()
		for ctx.Err() == nil {
			if !w.committed {
				h := w.Header()
				if h.Get("Content-Encoding") != "" || w.Status() != http.StatusOK {
					return
				}
				h.Del("Content-Length")
				h.Set("Content-Type", "application/json; charset=utf-8")
				h.Set("Cache-Control", "no-store, no-transform")
				h.Set("X-Accel-Buffering", "no")
			}
			n, err := w.ResponseWriter.WriteString(" \n")
			if w.Status() != http.StatusOK {
				return
			}
			w.committed = true
			recordOpenAIStreamKeepaliveBytes(w.c, n)
			if err == nil {
				err = FlushGatewayResponse(w.ResponseWriter)
			}
			if err != nil {
				w.writeErr = err
				return
			}
			w.next = time.Now().Add(w.interval)
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-time.After(w.interval):
			}
		}
	})
	return func() {
		if !timer.Stop() {
			close(stop)
			<-done
		}
	}
}

type claudeJSONBody struct {
	io.ReadCloser
	writer *claudeJSONWriter
}

func (b *claudeJSONBody) Read(p []byte) (int, error) {
	defer b.writer.wait()()
	return b.ReadCloser.Read(p)
}
