package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

const payload = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"issue_write","arguments":{"method":"create","owner":"octocat-lab","repo":"nhi-lab-demo"}}}`

func main() {
	direct := flag.String("direct", "", "upstream MCP URL, measured without the proxy")
	through := flag.String("through", "", "proxy URL, measured with the proxy in path")
	concurrency := flag.Int("concurrency", 1000, "concurrent in-flight requests")
	requests := flag.Int("requests", 20000, "total requests per target")
	token := flag.String("token", "gh" + "p_loadtest00000000000000000000000000", "bearer token to send")
	flag.Parse()

	if *direct == "" || *through == "" {
		fmt.Fprintln(os.Stderr, "loadtest: -direct and -through are required")
		os.Exit(2)
	}

	baseline, err := measure(*direct, *concurrency, *requests, *token)
	if err != nil {
		fmt.Fprintf(os.Stderr, "loadtest: direct: %v\n", err)
		os.Exit(1)
	}
	proxied, err := measure(*through, *concurrency, *requests, *token)
	if err != nil {
		fmt.Fprintf(os.Stderr, "loadtest: proxied: %v\n", err)
		os.Exit(1)
	}

	report("direct ", baseline)
	report("proxied", proxied)
	fmt.Printf("\nadded latency  p50 %+.3fms  p90 %+.3fms  p99 %+.3fms  mean %+.3fms\n",
		ms(proxied.p50-baseline.p50), ms(proxied.p90-baseline.p90),
		ms(proxied.p99-baseline.p99), ms(proxied.mean-baseline.mean))
	fmt.Printf("throughput     direct %.0f req/s, proxied %.0f req/s (%.1f%% of baseline)\n",
		baseline.rate, proxied.rate, 100*proxied.rate/baseline.rate)
}

type result struct {
	p50, p90, p99, mean time.Duration
	rate                float64
	errors              int64
	count               int
}

func ms(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
}

func report(label string, r result) {
	fmt.Printf("%s  n=%d errors=%d  p50 %.3fms  p90 %.3fms  p99 %.3fms  mean %.3fms  %.0f req/s\n",
		label, r.count, r.errors, ms(r.p50), ms(r.p90), ms(r.p99), ms(r.mean), r.rate)
}

func measure(url string, concurrency, requests int, token string) (result, error) {
	client := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        concurrency * 2,
			MaxIdleConnsPerHost: concurrency * 2,
			MaxConnsPerHost:     concurrency * 2,
			IdleConnTimeout:     60 * time.Second,
		},
	}

	if err := warmup(client, url, token); err != nil {
		return result{}, err
	}

	latencies := make([]time.Duration, requests)
	var (
		issued int64
		errs   int64
		wg     sync.WaitGroup
	)

	started := time.Now()
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				index := atomic.AddInt64(&issued, 1) - 1
				if index >= int64(requests) {
					return
				}
				begin := time.Now()
				if err := call(client, url, token); err != nil {
					atomic.AddInt64(&errs, 1)
				}
				latencies[index] = time.Since(begin)
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(started)

	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	var total time.Duration
	for _, d := range latencies {
		total += d
	}

	return result{
		p50:    percentile(latencies, 0.50),
		p90:    percentile(latencies, 0.90),
		p99:    percentile(latencies, 0.99),
		mean:   total / time.Duration(len(latencies)),
		rate:   float64(requests) / elapsed.Seconds(),
		errors: errs,
		count:  requests,
	}, nil
}

func percentile(sorted []time.Duration, q float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	index := int(q * float64(len(sorted)-1))
	return sorted[index]
}

func warmup(client *http.Client, url, token string) error {
	for i := 0; i < 20; i++ {
		if err := call(client, url, token); err != nil {
			return fmt.Errorf("warmup %s: %w", url, err)
		}
	}
	return nil
}

func call(client *http.Client, url, token string) error {
	request, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, bytes.NewReader([]byte(payload)))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)

	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", response.StatusCode)
	}
	return nil
}
