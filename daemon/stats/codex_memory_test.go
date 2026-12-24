package stats

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Every request a Codex session ever made has a context of its own, and the
// collector keeps them all, for every session on the machine: what one costs is
// what the daemon's memory grows by. It was about 500 bytes, with 24 empty hours
// in each, and a second copy as JSON.
func TestACodexRequestContextCostsLittleMemory(t *testing.T) {
	const requests = 20000
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	var log strings.Builder
	total := 0
	for i := range requests {
		input := 1000 + i
		total += input
		fmt.Fprintf(&log, `{"timestamp":"2026-09-07T00:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"total_tokens":%d},"last_token_usage":{"input_tokens":%d,"total_tokens":%d}}}}`+"\n", total, total, input, input)
	}
	if err := os.WriteFile(path, []byte(log.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	log.Reset()
	c := NewCollector()
	c.usageCacheDir = t.TempDir()
	heap := func() int64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	before := heap()
	byDate, err := c.readCodexUsageByDate(path, time.UTC)
	if err != nil || len(byDate["2026-09-07"].byContext) != requests {
		t.Fatalf("contexts = %d, err %v", len(byDate["2026-09-07"].byContext), err)
	}
	byDate = nil
	each := (heap() - before) / requests
	runtime.KeepAlive(c)
	t.Logf("%d bytes kept for each context", each)
	if each > 160 {
		t.Fatalf("%d bytes kept for each request context, want at most 160", each)
	}
}

// The cache files on disk outlive an update. One written before contexts had a
// type of their own must still be read, or the first start after the update
// reads every rollout again.
func TestACodexUsageCacheFromBeforeContextsHadTheirOwnTypeIsRead(t *testing.T) {
	const written = `{"Total":441,"Input":300,"Output":30,"Reasoning":5,"Cache":106,` +
		`"Context":{"-1":{"Total":220,"Input":200,"Output":20,"Reasoning":0,"Cache":0,"Context":null},` +
		`"101":{"Total":221,"Input":100,"Output":10,"Reasoning":5,"Cache":106,"Context":null}},` +
		`"Hours":[{"Tokens":441,"Minutes":7}]}`
	var usage codexUsage
	if err := json.Unmarshal([]byte(written), &usage); err != nil {
		t.Fatal(err)
	}
	if usage.totalTokens != 441 || usage.hours[0] != (codexHour{441, 7}) || len(usage.byContext) != 2 ||
		usage.byContext[-1] != (codexContextUse{Total: 220, Input: 200, Output: 20}) ||
		usage.byContext[101] != (codexContextUse{Total: 221, Input: 100, Output: 10, Reasoning: 5, Cache: 106}) {
		t.Fatalf("read as %+v", usage)
	}
}
