package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"time"

	"github.com/mharshil1234/nhi-probe/internal/adapter"
	"github.com/mharshil1234/nhi-probe/internal/event"
)

const (
	sourceName   = "codex-session"
	agentName    = "codex"
	recordItem   = "response_item"
	recordMeta   = "session_meta"
	payloadCall  = "custom_tool_call"
	maxLineBytes = 8 << 20
)

var (
	mcpCall          = regexp.MustCompile(`tools\.mcp__([A-Za-z0-9-]+)__([A-Za-z0-9_]+)\(`)
	ErrNoSessionMeta = errors.New("no session_meta record")
)

type Source struct {
	path string
}

func New(path string) *Source {
	return &Source{path: path}
}

func (s *Source) Name() string {
	return sourceName
}

type record struct {
	Timestamp time.Time       `json:"timestamp"`
	Ordinal   int             `json:"ordinal"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type meta struct {
	SessionID string `json:"session_id"`
}

type item struct {
	Type   string `json:"type"`
	Name   string `json:"name"`
	CallID string `json:"call_id"`
	Input  string `json:"input"`
}

type ordered struct {
	ordinal int
	ev      event.Event
}

func (s *Source) Events(ctx context.Context, emit func(event.Event) error) error {
	file, err := os.Open(s.path)
	if err != nil {
		return fmt.Errorf("open codex session %s: %w", s.path, err)
	}
	defer file.Close()
	stopClosing := context.AfterFunc(ctx, func() { _ = file.Close() })
	defer stopClosing()
	if err := s.decode(ctx, file, emit); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("read codex session %s: %w", s.path, ctxErr)
		}
		return err
	}
	return nil
}

func (s *Source) decode(ctx context.Context, reader io.Reader, emit func(event.Event) error) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64<<10), maxLineBytes)

	var session string
	var pending []ordered

	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("codex session %s: %w", s.path, err)
		}

		var rec record
		if err := json.Unmarshal(scanner.Bytes(), &rec); err != nil {
			return fmt.Errorf("decode codex record in %s: %w", s.path, err)
		}

		switch rec.Type {
		case recordMeta:
			var m meta
			if err := json.Unmarshal(rec.Payload, &m); err != nil {
				return fmt.Errorf("decode codex session_meta in %s: %w", s.path, err)
			}
			session = m.SessionID
		case recordItem:
			var it item
			if err := json.Unmarshal(rec.Payload, &it); err != nil {
				return fmt.Errorf("decode codex response_item in %s: %w", s.path, err)
			}
			if it.Type != payloadCall {
				continue
			}
			for _, match := range mcpCall.FindAllStringSubmatch(it.Input, -1) {
				pending = append(pending, ordered{
					ordinal: rec.Ordinal,
					ev: event.Event{
						TS:     rec.Timestamp,
						Source: sourceName,
						Span:   it.CallID,
						Agent:  agentName,
						Kind:   adapter.KindToolCall,
						Target: fmt.Sprintf("mcp:%s/%s", match[1], match[2]),
					},
				})
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read codex session %s: %w", s.path, err)
	}
	if session == "" {
		return fmt.Errorf("codex session %s: %w", s.path, ErrNoSessionMeta)
	}

	sort.SliceStable(pending, func(i, j int) bool { return pending[i].ordinal < pending[j].ordinal })
	for _, p := range pending {
		p.ev.Session = session
		if err := emit(p.ev); err != nil {
			return fmt.Errorf("emit codex event %s: %w", p.ev.Span, err)
		}
	}
	return nil
}
