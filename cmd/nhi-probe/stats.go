package main

import (
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"time"
)

type runStats struct {
	started time.Time
}

func startStats() runStats {
	return runStats{started: time.Now()}
}

func (s runStats) report(label string, units int, unitName string) {
	elapsed := time.Since(s.started)
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	fmt.Fprintf(os.Stderr, "%s: %s", label, elapsed.Round(time.Millisecond))
	if units > 0 && elapsed > 0 {
		fmt.Fprintf(os.Stderr, ", %.0f %s/s", float64(units)/elapsed.Seconds(), unitName)
	}
	fmt.Fprintf(os.Stderr, ", heap alloc %.0f MiB, go sys %.0f MiB",
		float64(mem.Alloc)/(1<<20), float64(mem.Sys)/(1<<20))
	if peak, ok := peakRSS(); ok {
		fmt.Fprintf(os.Stderr, ", peak RSS %.0f MiB", peak)
	}
	fmt.Fprintln(os.Stderr)
}

func peakRSS() (float64, bool) {
	raw, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "VmHWM:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0, false
		}
		kb, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			return 0, false
		}
		return kb / 1024, true
	}
	return 0, false
}

func startCPUProfile(path string) (func(), error) {
	file, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("create cpu profile %s: %w", path, err)
	}
	if err := pprof.StartCPUProfile(file); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("start cpu profile: %w", err)
	}
	return func() {
		pprof.StopCPUProfile()
		_ = file.Close()
	}, nil
}

func writeHeapProfile(path string) error {
	file, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create heap profile %s: %w", path, err)
	}
	defer file.Close()
	runtime.GC()
	if err := pprof.WriteHeapProfile(file); err != nil {
		return fmt.Errorf("write heap profile: %w", err)
	}
	return nil
}
