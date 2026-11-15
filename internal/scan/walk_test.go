package scan

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mharshil1234/nhi-probe/internal/redact"
)

const (
	fakeGitHubPAT = "gh" + "p_000000000000000000000000000000000001"
	fakeAWSKey    = "AK" + "IA0000000000000001"
)

func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestWalkFindsSecretsAcrossFiles(t *testing.T) {
	root := tree(t, map[string]string{
		"a/config.yaml": "token: " + fakeGitHubPAT + "\n",
		"b/deploy.tf":   "access_key = \"" + fakeAWSKey + "\"\n",
		"b/readme.md":   "nothing secret here\n",
	})

	got, stats, err := NewWalker(4).Walk(context.Background(), root)
	if err != nil {
		t.Fatalf("Walk() error = %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("secrets = %d, want 2: %+v", len(got), got)
	}
	if stats.FilesScanned != 3 {
		t.Errorf("files scanned = %d, want 3", stats.FilesScanned)
	}
	if stats.BytesScanned == 0 {
		t.Error("bytes scanned = 0, want the file contents counted")
	}
}

func TestWalkDeduplicatesByFingerprint(t *testing.T) {
	root := tree(t, map[string]string{
		"one.env":        "GITHUB_TOKEN=" + fakeGitHubPAT + "\n",
		"two.env":        "GITHUB_TOKEN=" + fakeGitHubPAT + "\n",
		"nested/three.y": "token: " + fakeGitHubPAT + "\n",
	})

	got, _, err := NewWalker(4).Walk(context.Background(), root)
	if err != nil {
		t.Fatalf("Walk() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("secrets = %d, want 1 after fingerprint dedupe: %+v", len(got), got)
	}
}

func TestWalkNeverRecordsFullSecret(t *testing.T) {
	root := tree(t, map[string]string{"c.env": "TOKEN=" + fakeGitHubPAT + "\n"})
	got, _, err := NewWalker(2).Walk(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range got {
		if s.Masked == fakeGitHubPAT {
			t.Error("Masked holds the full secret")
		}
		if s.Fingerprint == fakeGitHubPAT {
			t.Error("Fingerprint holds the full secret")
		}
		if len(s.Fingerprint) >= len(fakeGitHubPAT) {
			t.Errorf("fingerprint length %d looks like raw material", len(s.Fingerprint))
		}
	}
}

func TestWalkSkipsVendorAndGitDirectories(t *testing.T) {
	root := tree(t, map[string]string{
		".git/config":           "token: " + fakeGitHubPAT + "\n",
		"node_modules/x/key.js": "const k = \"" + fakeGitHubPAT + "\"\n",
		"vendor/y/key.go":       "const k = \"" + fakeGitHubPAT + "\"\n",
		"src/main.go":           "package main\n",
	})
	got, _, err := NewWalker(4).Walk(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("secrets = %+v, want none from skipped directories", got)
	}
}

func TestWalkSkipsBinaryContent(t *testing.T) {
	root := tree(t, map[string]string{
		"blob.dat":  "\x00\x01\x02" + fakeGitHubPAT,
		"image.png": fakeGitHubPAT,
	})
	got, _, err := NewWalker(2).Walk(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("secrets = %+v, want none from binary files", got)
	}
}

func TestWalkOutputIdenticalForAnyWorkerCount(t *testing.T) {
	files := map[string]string{"r.md": "clean\n"}
	for i := 0; i < 24; i++ {
		files[filepath.Join("d", string(rune('a'+i%24)), "f.env")] =
			"K=" + "gh" + "p_0000000000000000000000000000000000" + string(rune('a'+i%24)) + "\n"
	}
	root := tree(t, files)

	reference, _, err := NewWalker(1).Walk(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	for _, workers := range []int{2, 4, 8, 16} {
		got, _, err := NewWalker(workers).Walk(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(reference, got) {
			t.Errorf("output differs at %d workers:\n 1: %+v\n%2d: %+v", workers, reference, workers, got)
		}
	}
}

func TestWalkHonoursCancelledContext(t *testing.T) {
	root := tree(t, map[string]string{"a.env": "K=" + fakeGitHubPAT + "\n"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, _, err := NewWalker(2).Walk(ctx, root)
	if err != nil {
		t.Fatalf("Walk() error = %v, want nil with partial output", err)
	}
	if len(got) != 0 {
		t.Errorf("secrets = %+v, want none from a cancelled walk", got)
	}
}

func TestWalkCancelledMidWalkReturnsCleanly(t *testing.T) {
	files := make(map[string]string, 2000)
	for i := 0; i < 2000; i++ {
		files[filepath.Join(fmt.Sprintf("d%02d", i%40), fmt.Sprintf("f%04d.env", i))] = "K=" + fakeGitHubPAT + "\n"
	}
	root := tree(t, files)

	for _, delay := range []time.Duration{0, 100 * time.Microsecond, time.Millisecond, 5 * time.Millisecond} {
		ctx, cancel := context.WithCancel(context.Background())
		timer := time.AfterFunc(delay, cancel)
		_, _, err := NewWalker(4).Walk(ctx, root)
		timer.Stop()
		cancel()
		if err != nil {
			t.Fatalf("Walk() cancelled after %s: error = %v, want nil with partial output", delay, err)
		}
	}
}

func TestWalkMissingRoot(t *testing.T) {
	_, _, err := NewWalker(2).Walk(context.Background(), filepath.Join(t.TempDir(), "absent"))
	if err != nil {
		t.Fatalf("Walk() error = %v, want nil: an unreadable root yields no findings", err)
	}
}

func TestIsBinary(t *testing.T) {
	tests := []struct {
		name string
		head []byte
		want bool
	}{
		{name: "text", head: []byte("package main"), want: false},
		{name: "null byte", head: []byte{'a', 0x00, 'b'}, want: true},
		{name: "empty", head: nil, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isBinary(tt.head); got != tt.want {
				t.Errorf("isBinary(%q) = %v, want %v", tt.head, got, tt.want)
			}
		})
	}
}

func TestRepositoryContainsNoPlaintextSecrets(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	got, stats, err := NewWalker(4).Walk(context.Background(), root)
	if err != nil {
		t.Fatalf("Walk() error = %v", err)
	}
	if stats.FilesScanned == 0 {
		t.Fatal("files scanned = 0, want the repository walked")
	}
	for _, secret := range got {
		t.Errorf("plaintext %s secret %s at %s: build test credentials with internal/testsecret instead of writing a literal", secret.Provider, secret.Masked, secret.Path)
	}
}

func TestWalkDedupeKeepsSmallestPathRegardlessOfWorkers(t *testing.T) {
	files := map[string]string{
		"z/last.env":   "TOKEN=" + fakeGitHubPAT + "\n",
		"a/first.env":  "TOKEN=" + fakeGitHubPAT + "\n",
		"m/middle.env": "TOKEN=" + fakeGitHubPAT + "\n",
		"other.tf":     "key = \"" + fakeAWSKey + "\"\n",
	}
	root := tree(t, files)

	var baseline []Secret
	for attempt := 0; attempt < 5; attempt++ {
		for _, workers := range []int{1, 2, 4, 8, 16} {
			got, _, err := NewWalker(workers).Walk(context.Background(), root)
			if err != nil {
				t.Fatalf("Walk() error = %v", err)
			}
			if baseline == nil {
				baseline = got
				continue
			}
			if !reflect.DeepEqual(got, baseline) {
				t.Fatalf("workers=%d attempt=%d returned %+v, want %+v", workers, attempt, got, baseline)
			}
		}
	}

	if len(baseline) != 2 {
		t.Fatalf("secrets = %d, want 2", len(baseline))
	}
	for _, s := range baseline {
		if s.Fingerprint != redact.Fingerprint(fakeGitHubPAT) {
			continue
		}
		if !strings.HasSuffix(s.Path, filepath.Join("a", "first.env")) {
			t.Errorf("deduped path = %q, want the lexicographically smallest (a/first.env)", s.Path)
		}
	}
}
