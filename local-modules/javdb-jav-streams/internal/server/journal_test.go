package server

import (
	"javdbjav/internal/httpx"
	"os"
	"path/filepath"
	"testing"
)

func TestJournalPersistsBoundsAndRotates(t *testing.T) {
	dir := t.TempDir()
	j := NewJournal(dir)
	for i := 0; i < 250; i++ {
		j.Record(httpx.Event{Event: "http", Site: "test", Host: "a.test", Outcome: "response"})
	}
	if len(j.Result().Items) != 200 {
		t.Fatal("ring unbounded")
	}
	if len(NewJournal(dir).Result().Items) != 200 {
		t.Fatal("restart lost records")
	}
	if err := os.WriteFile(filepath.Join(dir, "requests.jsonl"), make([]byte, 1<<20), 0600); err != nil {
		t.Fatal(err)
	}
	j.Record(httpx.Event{Outcome: "rotated"})
	if _, err := os.Stat(filepath.Join(dir, "requests.jsonl.1")); err != nil {
		t.Fatal(err)
	}
}
