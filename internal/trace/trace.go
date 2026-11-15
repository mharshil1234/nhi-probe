package trace

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"sync"

	"github.com/mharshil1234/nhi-probe/internal/adapter"
	"github.com/mharshil1234/nhi-probe/internal/event"
	"github.com/mharshil1234/nhi-probe/internal/scan"
)

const (
	DefaultWorkers = 4
	DefaultBuffer  = 1024
)

type Config struct {
	Workers int
	Buffer  int
}

func (c Config) workers() int {
	if c.Workers > 0 {
		return c.Workers
	}
	return DefaultWorkers
}

func (c Config) buffer() int {
	if c.Buffer > 0 {
		return c.Buffer
	}
	return DefaultBuffer
}

type Tracer struct {
	cfg     Config
	wiring  *scan.Result
	sources []adapter.Source
}

func New(cfg Config, wiring *scan.Result, sources ...adapter.Source) *Tracer {
	if wiring == nil {
		wiring = &scan.Result{}
	}
	return &Tracer{cfg: cfg, wiring: wiring, sources: sources}
}

type shard struct {
	in       chan event.Event
	sessions map[string]*session
	events   int
}

func (t *Tracer) Run(ctx context.Context) (Graph, error) {
	workers := t.cfg.workers()
	buffer := t.cfg.buffer()

	shards := make([]*shard, workers)
	for i := range shards {
		shards[i] = &shard{
			in:       make(chan event.Event, buffer),
			sessions: make(map[string]*session),
		}
	}

	ingest := make(chan event.Event, buffer)
	ingestCtx, stopIngest := context.WithCancel(ctx)
	defer stopIngest()

	var (
		readers sync.WaitGroup
		readMu  sync.Mutex
		readErr error
	)
	for _, source := range t.sources {
		readers.Add(1)
		go func(src adapter.Source) {
			defer readers.Done()
			err := src.Events(ingestCtx, func(e event.Event) error {
				select {
				case ingest <- e:
					return nil
				case <-ingestCtx.Done():
					return ingestCtx.Err()
				}
			})
			if err != nil && !errors.Is(err, context.Canceled) {
				readMu.Lock()
				if readErr == nil {
					readErr = fmt.Errorf("source %s: %w", src.Name(), err)
				}
				readMu.Unlock()
			}
		}(source)
	}

	readersDone := make(chan struct{})
	go func() {
		defer close(readersDone)
		readers.Wait()
		close(ingest)
	}()

	dispatchDone := make(chan struct{})
	go func() {
		defer close(dispatchDone)
		defer func() {
			for _, s := range shards {
				close(s.in)
			}
		}()
		for e := range ingest {
			target := shards[shardFor(e.Session, workers)]
			select {
			case target.in <- e:
			case <-ctx.Done():
				return
			}
		}
	}()

	var accumulators sync.WaitGroup
	for _, s := range shards {
		accumulators.Add(1)
		go func(sh *shard) {
			defer accumulators.Done()
			for e := range sh.in {
				sh.events++
				current, ok := sh.sessions[e.Session]
				if !ok {
					current = newSession(e.Session)
					sh.sessions[e.Session] = current
				}
				current.observe(e)
			}
		}(s)
	}

	accumulators.Wait()
	<-dispatchDone
	stopIngest()
	<-readersDone

	final := newTable()
	sessions, events := 0, 0
	for _, s := range shards {
		local := newTable()
		for _, current := range s.sessions {
			current.resolve(t.wiring, local)
		}
		sessions += len(s.sessions)
		events += s.events
		final.mergeAll(local)
	}

	edges, bound := reconcile(final.sorted(), t.wiring)
	graph := Graph{
		Edges:      edges,
		Risks:      risks(edges, t.wiring, bound),
		Reconciled: reconciledReport(bound),
		Sessions:   sessions,
		Events:     events,
		Partial:    ctx.Err() != nil,
	}

	readMu.Lock()
	err := readErr
	readMu.Unlock()
	if err != nil && ctx.Err() == nil {
		return graph, err
	}
	return graph, nil
}

func shardFor(session string, workers int) int {
	digest := fnv.New32a()
	digest.Write([]byte(session))
	return int(digest.Sum32() % uint32(workers))
}

func reconciledReport(bound []binding) []Reconciled {
	if len(bound) == 0 {
		return nil
	}
	out := make([]Reconciled, 0, len(bound))
	for _, b := range bound {
		out = append(out, Reconciled{
			Reference:   b.env,
			Fingerprint: fingerprintPrefix + b.fingerprint,
			Agent:       b.agent,
			Server:      b.server,
		})
	}
	return out
}
