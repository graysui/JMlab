package jmlab

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"javsites/pkg/httpx"
)

const (
	journalMaxEntries = 200
	journalMaxBytes   = 1 << 20
)

// Journal 维护最近 200 条白名单脱敏日志，并在提供数据目录时轮转写入 requests.jsonl。
type Journal struct {
	mu         sync.Mutex
	events     []httpx.Event
	path       string
	diskFailed bool
}

// NewJournal 创建日志记录器；dir 为空时仅使用内存环。
func NewJournal(dir string) *Journal {
	j := &Journal{}
	if dir == "" {
		return j
	}
	if os.MkdirAll(dir, 0o700) != nil {
		j.diskFailed = true
		return j
	}
	j.path = filepath.Join(dir, "requests.jsonl")
	if data, err := os.ReadFile(j.path); err == nil && len(data) <= journalMaxBytes {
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
		if start < len(data) {
			var e httpx.Event
			if json.Unmarshal(data[start:], &e) == nil {
				j.events = append(j.events, e)
			}
		}
		if len(j.events) > journalMaxEntries {
			j.events = j.events[len(j.events)-journalMaxEntries:]
		}
	}
	return j
}

// Record 追加一条脱敏事件。
func (j *Journal) Record(e httpx.Event) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.events = append(j.events, e)
	if len(j.events) > journalMaxEntries {
		j.events = j.events[len(j.events)-journalMaxEntries:]
	}
	if j.path == "" {
		return
	}
	if st, err := os.Stat(j.path); err == nil && st.Size() >= journalMaxBytes {
		_ = os.Remove(j.path + ".1")
		if os.Rename(j.path, j.path+".1") != nil {
			j.diskFailed = true
			return
		}
	}
	f, err := os.OpenFile(j.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		j.diskFailed = true
		return
	}
	err = json.NewEncoder(f).Encode(e)
	closeErr := f.Close()
	j.diskFailed = j.diskFailed || err != nil || closeErr != nil
}

// Result 返回按时间倒序排列的 logs 动作响应。
func (j *Journal) Result() ActionResult {
	j.mu.Lock()
	defer j.mu.Unlock()
	items := make([]map[string]any, 0, len(j.events))
	for i := len(j.events) - 1; i >= 0; i-- {
		e := j.events[i]
		items = append(items, map[string]any{
			"time":         e.Time,
			"event":        e.Event,
			"site":         e.Site,
			"code":         e.Code,
			"host":         e.Host,
			"status":       e.Status,
			"durationMs":   e.DurationMS,
			"outcome":      e.Outcome,
			"retrySeconds": e.RetrySeconds,
		})
	}
	msg := "最近 200 条脱敏记录（新记录在前），磁盘日志最多保留约 2 MiB。"
	if j.diskFailed {
		msg += "磁盘写入失败，当前仅保留内存记录。"
	}
	return ActionResult{Message: msg, Items: items}
}
