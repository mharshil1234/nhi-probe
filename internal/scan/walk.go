package scan

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/mharshil1234/nhi-probe/internal/detect"
)

const (
	DefaultWalkWorkers = 8
	maxFileBytes       = 4 << 20
	maxLineBytes       = 1 << 20
)

var skipDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
	".terraform":   true,
	"__pycache__":  true,
}

var binaryExtensions = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".ico": true,
	".pdf": true, ".zip": true, ".gz": true, ".tar": true, ".bz2": true, ".xz": true,
	".so": true, ".dylib": true, ".dll": true, ".exe": true, ".bin": true, ".o": true,
	".a": true, ".class": true, ".jar": true, ".wasm": true, ".pyc": true,
	".mp4": true, ".mp3": true, ".woff": true, ".woff2": true, ".ttf": true,
}

type Secret struct {
	Path        string `json:"path"`
	Line        int    `json:"line"`
	Provider    string `json:"provider"`
	Fingerprint string `json:"fingerprint"`
	Masked      string `json:"masked"`
}

type WalkStats struct {
	FilesSeen    int64
	FilesScanned int64
	BytesScanned int64
}

type Walker struct {
	workers int
}

func NewWalker(workers int) *Walker {
	if workers <= 0 {
		workers = DefaultWalkWorkers
	}
	return &Walker{workers: workers}
}

func (w *Walker) Walk(ctx context.Context, root string) ([]Secret, WalkStats, error) {
	paths := make(chan string, w.workers*64)

	var (
		walkErr error
		mu      sync.Mutex
		found   []Secret
		stats   WalkStats
		statsMu sync.Mutex
		workers sync.WaitGroup
	)

	producerDone := make(chan struct{})
	producer := func() {
		defer close(producerDone)
		defer close(paths)
		walkErr = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if entry.IsDir() {
				if skipDirs[entry.Name()] {
					return filepath.SkipDir
				}
				return nil
			}
			statsMu.Lock()
			stats.FilesSeen++
			statsMu.Unlock()
			if !scannable(path, entry) {
				return nil
			}
			select {
			case paths <- path:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}

	go producer()

	for i := 0; i < w.workers; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for path := range paths {
				if ctx.Err() != nil {
					return
				}
				secrets, bytesRead, err := scanFile(path)
				statsMu.Lock()
				stats.FilesScanned++
				stats.BytesScanned += bytesRead
				statsMu.Unlock()
				if err != nil || len(secrets) == 0 {
					continue
				}
				mu.Lock()
				found = append(found, secrets...)
				mu.Unlock()
			}
		}()
	}
	workers.Wait()
	<-producerDone

	if walkErr != nil && ctx.Err() == nil {
		return nil, stats, fmt.Errorf("walk %s: %w", root, walkErr)
	}
	return dedupe(found), stats, nil
}

func scannable(path string, entry fs.DirEntry) bool {
	if binaryExtensions[strings.ToLower(filepath.Ext(path))] {
		return false
	}
	info, err := entry.Info()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxFileBytes {
		return false
	}
	return true
}

func scanFile(path string) ([]Secret, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, fmt.Errorf("open %s: %w", path, err)
	}
	defer file.Close()

	reader := bufio.NewReaderSize(file, 64<<10)
	head, err := reader.Peek(512)
	if err != nil && err != io.EOF && err != bufio.ErrBufferFull {
		return nil, 0, fmt.Errorf("peek %s: %w", path, err)
	}
	if isBinary(head) {
		return nil, 0, nil
	}

	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64<<10), maxLineBytes)

	var out []Secret
	var bytesRead int64
	line := 0
	for scanner.Scan() {
		line++
		text := scanner.Text()
		bytesRead += int64(len(text)) + 1
		for _, finding := range detect.Match(text, detect.Context{}) {
			out = append(out, Secret{
				Path:        path,
				Line:        line,
				Provider:    finding.Provider,
				Fingerprint: finding.Fingerprint,
				Masked:      finding.Masked,
			})
		}
	}
	if scanner.Err() != nil {
		return out, bytesRead, nil
	}
	return out, bytesRead, nil
}

func isBinary(head []byte) bool {
	for _, b := range head {
		if b == 0 {
			return true
		}
	}
	return false
}

func dedupe(in []Secret) []Secret {
	best := make(map[string]Secret, len(in))
	for _, s := range in {
		existing, ok := best[s.Fingerprint]
		if !ok || earlier(s, existing) {
			best[s.Fingerprint] = s
		}
	}
	out := make([]Secret, 0, len(best))
	for _, s := range best {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Fingerprint != out[j].Fingerprint {
			return out[i].Fingerprint < out[j].Fingerprint
		}
		return earlier(out[i], out[j])
	})
	return out
}

func earlier(a, b Secret) bool {
	if a.Path != b.Path {
		return a.Path < b.Path
	}
	return a.Line < b.Line
}
