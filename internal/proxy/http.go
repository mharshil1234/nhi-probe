package proxy

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
)

var hopByHop = map[string]bool{
	"Connection":         true,
	"Keep-Alive":         true,
	"Proxy-Authenticate": true,
	"Transfer-Encoding":  true,
	"Upgrade":            true,
	"Proxy-Connection":   true,
	"Te":                 true,
	"Trailer":            true,
}

const copyBufferBytes = 32 << 10

var copyBuffers = sync.Pool{New: func() any {
	buffer := make([]byte, copyBufferBytes)
	return &buffer
}}

type HTTP struct {
	opts     Options
	upstream *url.URL
	client   *http.Client
}

func NewHTTP(opts Options, upstream string, client *http.Client) (*HTTP, error) {
	parsed, err := url.Parse(upstream)
	if err != nil {
		return nil, fmt.Errorf("parse upstream %s: %w", upstream, err)
	}
	if client == nil {
		client = http.DefaultClient
	}
	return &HTTP{opts: opts, upstream: parsed, client: client}, nil
}

func (h *HTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "read request body", http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	if req, ok := parseToolCall(body); ok {
		if emitErr := h.opts.emit(h.opts.toolCallEvent(req, r.Header)); emitErr != nil {
			http.Error(w, "record tool call", http.StatusInternalServerError)
			return
		}
	}

	target := *h.upstream
	if target.Path == "" {
		target.Path = r.URL.Path
	}
	target.RawQuery = r.URL.RawQuery

	outbound, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), bytes.NewReader(body))
	if err != nil {
		http.Error(w, "build upstream request", http.StatusInternalServerError)
		return
	}
	copyHeaders(outbound.Header, r.Header)
	outbound.Header.Del("Host")

	response, err := h.client.Do(outbound)
	if err != nil {
		http.Error(w, "upstream request failed", http.StatusBadGateway)
		return
	}
	defer response.Body.Close()

	copyHeaders(w.Header(), response.Header)
	w.WriteHeader(response.StatusCode)
	flusher, canFlush := w.(http.Flusher)
	if canFlush {
		flusher.Flush()
	}

	pooled := copyBuffers.Get().(*[]byte)
	defer copyBuffers.Put(pooled)
	buffer := *pooled
	for {
		n, readErr := response.Body.Read(buffer)
		if n > 0 {
			if _, writeErr := w.Write(buffer[:n]); writeErr != nil {
				return
			}
			if canFlush {
				flusher.Flush()
			}
		}
		if readErr != nil {
			return
		}
	}
}

func copyHeaders(dst, src http.Header) {
	for name, values := range src {
		if hopByHop[http.CanonicalHeaderKey(name)] {
			continue
		}
		for _, value := range values {
			dst.Add(name, value)
		}
	}
}
