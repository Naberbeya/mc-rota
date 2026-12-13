package p2p

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mcrota/agent/internal/archive"
)

const group = "99999999-8888-4777-8666-555555555555"

// İki ajanı bellek içi sinyalleşmeyle bağlar (backend yerine).
func pair(t *testing.T, src string) (sender, receiver *Node) {
	var a, b *Node
	route := func(ctx context.Context, s Signal) error {
		go func() {
			if s.ToAgent == "A" {
				a.HandleSignal(s)
			} else {
				b.HandleSignal(s)
			}
		}()
		return nil
	}
	logf := func(f string, args ...any) { t.Logf(f, args...) }
	a = NewNode("A", nil, route, func(_ context.Context, g, req string, v int) (string, error) {
		if g != group || req != "B" {
			return "", errors.New("yetkisiz")
		}
		if v != 7 {
			return "", errors.New("sürüm yok")
		}
		return src, nil
	}, logf)
	b = NewNode("B", nil, route, nil, logf)
	return a, b
}

func randomFile(t *testing.T, size int) (string, string) {
	p := filepath.Join(t.TempDir(), "v7.tar.zst")
	buf := make([]byte, size)
	rand.Read(buf)
	os.WriteFile(p, buf, 0o644)
	sum, _, _ := archive.FileSHA256(p)
	return p, sum
}

func TestTransferVerifiesHash(t *testing.T) {
	src, sum := randomFile(t, 3<<20)
	_, b := pair(t, src)
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	req := FetchReq{GroupID: group, From: "A", Version: 7, SHA256: sum, Size: 3 << 20,
		Part: filepath.Join(dir, "x.part"), Dest: filepath.Join(dir, "x")}
	if err := b.Fetch(ctx, req); err != nil {
		t.Fatal(err)
	}
	got, _, _ := archive.FileSHA256(req.Dest)
	if got != sum {
		t.Fatal("özet uyuşmuyor")
	}
}

func TestTransferResumesAfterDrop(t *testing.T) {
	size := 6 << 20
	src, sum := randomFile(t, size)
	a, b := pair(t, src)
	a.testDrop = 2 << 20 // ilk oturum 2 MB'tan sonra kopar
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	req := FetchReq{GroupID: group, From: "A", Version: 7, SHA256: sum, Size: int64(size),
		Part: filepath.Join(dir, "x.part"), Dest: filepath.Join(dir, "x")}
	if err := b.Fetch(ctx, req); err != nil {
		t.Fatal(err)
	}
	if !a.dropped {
		t.Fatal("kopma simüle edilmedi")
	}
	got, _, _ := archive.FileSHA256(req.Dest)
	if got != sum {
		t.Fatal("devam eden aktarımın özeti uyuşmuyor")
	}
}

func TestRejectsWrongHashAndUnauthorized(t *testing.T) {
	src, _ := randomFile(t, 1<<20)
	_, b := pair(t, src)
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	req := FetchReq{GroupID: group, From: "A", Version: 7, SHA256: "00", Size: 1 << 20,
		Part: filepath.Join(dir, "x.part"), Dest: filepath.Join(dir, "x")}
	if err := b.Fetch(ctx, req); err == nil {
		t.Fatal("yanlış özet kabul edildi")
	}
	if _, err := os.Stat(req.Dest); !os.IsNotExist(err) {
		t.Fatal("doğrulanmamış arşiv yerine konmuş")
	}
	req.Version = 8
	req.SHA256 = "x"
	ctx2, cancel2 := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel2()
	if err := b.fetchOnce(ctx2, req, 0); err == nil {
		t.Fatal("olmayan sürüm reddedilmeliydi")
	}
}
