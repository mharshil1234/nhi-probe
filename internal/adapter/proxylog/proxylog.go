package proxylog

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"

	"github.com/mharshil1234/nhi-probe/internal/event"
)

const (
	sourceName   = "proxy-log"
	maxLineBytes = 8 << 20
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

func (s *Source) Events(ctx context.Context, emit func(event.Event) error) error {
	file, err := os.Open(s.path)
	if err != nil {
		return fmt.Errorf("open proxy log %s: %w", s.path, err)
	}
	defer file.Close()
	return s.decode(ctx, file, emit)
}

func (s *Source) decode(ctx context.Context, reader io.Reader, emit func(event.Event) error) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64<<10), maxLineBytes)

	line := 0
	for scanner.Scan() {
		line++
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("proxy log %s: %w", s.path, err)
		}
		raw := bytes.TrimSpace(scanner.Bytes())
		if len(raw) == 0 {
			continue
		}
		e, err := event.Unmarshal(raw)
		if err != nil {
			return fmt.Errorf("decode proxy log %s line %d: %w", s.path, line, err)
		}
		if err := emit(e); err != nil {
			return fmt.Errorf("emit proxy log event %s: %w", e.Span, err)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read proxy log %s: %w", s.path, err)
	}
	return nil
}
