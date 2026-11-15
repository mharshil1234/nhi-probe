package proxylog

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"sync"

	"github.com/mharshil1234/nhi-probe/internal/event"
)

const (
	sourceName   = "proxy-log"
	maxLineBytes = 8 << 20
	batchSize    = 256
)

type Source struct {
	path    string
	workers int
}

func New(path string) *Source {
	return &Source{path: path, workers: runtime.GOMAXPROCS(0)}
}

func NewWithWorkers(path string, workers int) *Source {
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	return &Source{path: path, workers: workers}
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
	stopClosing := context.AfterFunc(ctx, func() { _ = file.Close() })
	defer stopClosing()
	if err := s.decode(ctx, file, emit); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("read proxy log %s: %w", s.path, ctxErr)
		}
		return err
	}
	return nil
}

type batch struct {
	lines [][]byte
	first int
}

func (s *Source) decode(ctx context.Context, reader io.Reader, emit func(event.Event) error) error {
	if s.workers <= 1 {
		return s.decodeSerial(ctx, reader, emit)
	}

	batches := make(chan batch, s.workers*2)
	var (
		workers sync.WaitGroup
		errOnce sync.Once
		failure error
	)
	fail := func(err error) {
		errOnce.Do(func() { failure = err })
	}

	decodeCtx, stop := context.WithCancel(ctx)
	defer stop()

	for i := 0; i < s.workers; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for b := range batches {
				for offset, raw := range b.lines {
					e, err := event.Unmarshal(raw)
					if err != nil {
						fail(fmt.Errorf("decode proxy log %s line %d: %w", s.path, b.first+offset, err))
						stop()
						return
					}
					if err := emit(e); err != nil {
						fail(fmt.Errorf("emit proxy log event %s: %w", e.Span, err))
						stop()
						return
					}
				}
			}
		}()
	}

	scanner := bufio.NewScanner(bufio.NewReaderSize(reader, 1<<20))
	scanner.Buffer(make([]byte, 0, 64<<10), maxLineBytes)

	line := 0
	pending := batch{lines: make([][]byte, 0, batchSize), first: 1}
	flush := func() bool {
		if len(pending.lines) == 0 {
			return true
		}
		select {
		case batches <- pending:
			pending = batch{lines: make([][]byte, 0, batchSize), first: line + 1}
			return true
		case <-decodeCtx.Done():
			return false
		}
	}

	var readErr error
	for scanner.Scan() {
		line++
		raw := bytes.TrimSpace(scanner.Bytes())
		if len(raw) == 0 {
			continue
		}
		pending.lines = append(pending.lines, append([]byte(nil), raw...))
		if len(pending.lines) >= batchSize && !flush() {
			break
		}
	}
	if scanner.Err() != nil {
		readErr = fmt.Errorf("read proxy log %s: %w", s.path, scanner.Err())
	} else {
		flush()
	}
	close(batches)
	workers.Wait()

	if failure != nil {
		return failure
	}
	if readErr != nil {
		return readErr
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("proxy log %s: %w", s.path, err)
	}
	return nil
}

func (s *Source) decodeSerial(ctx context.Context, reader io.Reader, emit func(event.Event) error) error {
	scanner := bufio.NewScanner(bufio.NewReaderSize(reader, 1<<20))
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
	if scanner.Err() != nil {
		return fmt.Errorf("read proxy log %s: %w", s.path, scanner.Err())
	}
	return nil
}
