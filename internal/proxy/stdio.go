package proxy

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
)

const maxMessageBytes = 8 << 20

type Stdio struct {
	opts Options
}

func NewStdio(opts Options) *Stdio {
	return &Stdio{opts: opts}
}

type Streams struct {
	ClientIn    io.Reader
	ClientOut   io.Writer
	UpstreamIn  io.Writer
	UpstreamOut io.Reader
}

func (s *Stdio) Run(ctx context.Context, streams Streams) error {
	errs := make(chan error, 2)
	go func() {
		errs <- s.pump(ctx, streams.ClientIn, streams.UpstreamIn, true)
	}()
	go func() {
		errs <- s.pump(ctx, streams.UpstreamOut, streams.ClientOut, false)
	}()

	var first error
	for pending := 2; pending > 0; pending-- {
		select {
		case err := <-errs:
			if err != nil && first == nil {
				first = err
			}
		case <-ctx.Done():
			return first
		}
	}
	return first
}

func (s *Stdio) pump(ctx context.Context, from io.Reader, to io.Writer, inspect bool) error {
	reader := bufio.NewReaderSize(bufio.NewReader(from), 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		line, err := readMessage(reader)
		if len(line) > 0 {
			if inspect {
				if req, ok := parseToolCall(line); ok {
					if emitErr := s.opts.emit(s.opts.toolCallEvent(req, nil)); emitErr != nil {
						return emitErr
					}
				}
			}
			if _, writeErr := to.Write(line); writeErr != nil {
				return fmt.Errorf("forward message: %w", writeErr)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("read message: %w", err)
		}
	}
}

func readMessage(reader *bufio.Reader) ([]byte, error) {
	var out []byte
	for {
		chunk, err := reader.ReadSlice('\n')
		out = append(out, chunk...)
		if len(out) > maxMessageBytes {
			return out, fmt.Errorf("message exceeds %d bytes", maxMessageBytes)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return out, err
	}
}
