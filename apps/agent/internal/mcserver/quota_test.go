package mcserver

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWatchQuota(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a"), make([]byte, 950), 0o644)
	events := make(chan QuotaEvent, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go WatchQuota(ctx, dir, 1000, 20*time.Millisecond, func(e QuotaEvent) { events <- e })

	warn := <-events
	if warn.Exceeded || warn.UsedBytes != 950 {
		t.Fatalf("önce %%90 uyarısı bekleniyordu: %+v", warn)
	}
	os.WriteFile(filepath.Join(dir, "b"), make([]byte, 100), 0o644)
	select {
	case e := <-events:
		if !e.Exceeded {
			t.Fatalf("kota aşımı bekleniyordu: %+v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("kota aşımı algılanmadı")
	}
}
