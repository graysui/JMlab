package server

import (
	"encoding/json"
	"javdbjav/internal/httpx"
	"os"
	"path/filepath"
	"sync"
)

// Journal is a bounded, allowlisted diagnostic ring with optional rotated JSONL.
type Journal struct {
	mu         sync.Mutex
	events     []httpx.Event
	path       string
	diskFailed bool
}

func NewJournal(dir string) *Journal {
	j := &Journal{}
	if dir == "" {
		return j
	}
	if os.MkdirAll(dir, 0700) != nil {
		j.diskFailed = true
		return j
	}
	j.path = filepath.Join(dir, "requests.jsonl")
	if data, err := os.ReadFile(j.path); err == nil && len(data) <= 1<<20 {
		start := 0
		for i, b := range data {
			if b == '\n' {
				var e httpx.Event
				if json.Unmarshal(data[start:i], &e) == nil {
					j.events = append(j.events, e)
				}
				start = i + 1
			}
		}
		if len(j.events) > 200 {
			j.events = j.events[len(j.events)-200:]
		}
	}
	return j
}
func (j *Journal) Record(e httpx.Event) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.events = append(j.events, e)
	if len(j.events) > 200 {
		j.events = j.events[len(j.events)-200:]
	}
	if j.path == "" {
		return
	}
	if st, err := os.Stat(j.path); err == nil && st.Size() >= 1<<20 {
		_ = os.Remove(j.path + ".1")
		if os.Rename(j.path, j.path+".1") != nil {
			j.diskFailed = true
			return
		}
	}
	f, err := os.OpenFile(j.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		j.diskFailed = true
		return
	}
	err = json.NewEncoder(f).Encode(e)
	closeErr := f.Close()
	j.diskFailed = j.diskFailed || err != nil || closeErr != nil
}
func (j *Journal) Result() actionResult {
	j.mu.Lock()
	defer j.mu.Unlock()
	items := []map[string]any{}
	for i := len(j.events) - 1; i >= 0; i-- {
		e := j.events[i]
		items = append(items, map[string]any{"time": e.Time, "event": e.Event, "site": e.Site, "code": e.Code, "host": e.Host, "status": e.Status, "durationMs": e.DurationMS, "outcome": e.Outcome, "retrySeconds": e.RetrySeconds})
	}
	msg := "最近 200 条脱敏记录（新记录在前），磁盘日志最多保留约 2 MiB。"
	if j.diskFailed {
		msg += "磁盘写入失败，当前仅保留内存记录。"
	}
	return actionResult{Message: msg, Items: items}
}
