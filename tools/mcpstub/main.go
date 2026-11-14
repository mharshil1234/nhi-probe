package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func main() {
	listen := flag.String("listen", "127.0.0.1:8899", "listen address")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	server := &http.Server{Addr: *listen, Handler: http.HandlerFunc(handle)}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()

	fmt.Fprintf(os.Stderr, "mcpstub listening on %s\n", *listen)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "mcpstub: %v\n", err)
		os.Exit(1)
	}
}

func handle(writer http.ResponseWriter, httpRequest *http.Request) {
	if httpRequest.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var incoming request
	if err := json.NewDecoder(httpRequest.Body).Decode(&incoming); err != nil {
		writeJSON(writer, response{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "parse error"}})
		return
	}

	out := response{JSONRPC: "2.0", ID: incoming.ID}
	switch incoming.Method {
	case "initialize":
		out.Result = map[string]any{
			"protocolVersion": "2025-06-18",
			"serverInfo":      map[string]string{"name": "mcpstub", "version": "0.1.0"},
			"capabilities":    map[string]any{"tools": map[string]any{}},
		}
	case "tools/list":
		out.Result = map[string]any{"tools": []map[string]any{{
			"name":        "issue_write",
			"description": "create or update an issue",
			"inputSchema": map[string]any{"type": "object"},
		}}}
	case "tools/call":
		out.Result = map[string]any{"content": []map[string]string{{"type": "text", "text": "ok"}}}
	default:
		out.Error = &rpcError{Code: -32601, Message: "method not found"}
	}
	writeJSON(writer, out)
}

func writeJSON(writer http.ResponseWriter, out response) {
	body, err := json.Marshal(out)
	if err != nil {
		http.Error(writer, "encode error", http.StatusInternalServerError)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Content-Length", fmt.Sprint(len(body)))
	_, _ = writer.Write(body)
}
