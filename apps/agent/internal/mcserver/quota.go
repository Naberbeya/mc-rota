package mcserver

import (
	"context"
	"time"

	"mcrota/agent/internal/archive"
)

// QuotaEvent disk kotası denetiminin sonucu.
type QuotaEvent struct {
	UsedBytes  int64
	LimitBytes int64
	Exceeded   bool // true: kota doldu, sunucu durdurulmalı. false: %90 uyarısı.
}

// CheckQuota klasörün kullanımını ölçer.
func CheckQuota(root string, limitBytes int64) (QuotaEvent, error) {
	used, err := archive.DirSize(root)
	return QuotaEvent{UsedBytes: used, LimitBytes: limitBytes, Exceeded: used >= limitBytes}, err
}

// WatchQuota root klasörünü aralıklarla ölçer. %90'ı geçince bir kez uyarı,
// kota dolunca bir kez Exceeded olayı gönderir ve durur.
func WatchQuota(ctx context.Context, root string, limitBytes int64, every time.Duration, on func(QuotaEvent)) {
	warned := false
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		ev, err := CheckQuota(root, limitBytes)
		if err == nil {
			if ev.Exceeded {
				on(ev)
				return
			}
			if !warned && ev.UsedBytes*10 >= limitBytes*9 {
				warned = true
				on(ev)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
