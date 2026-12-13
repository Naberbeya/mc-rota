package agent

import (
	"path/filepath"
	"testing"
	"time"
)

func TestNonceReplayRejectedAcrossRestarts(t *testing.T) {
	p := filepath.Join(t.TempDir(), "nonces.json")
	now := time.Now().UnixMilli()
	n := loadNonces(p)
	if ok, err := n.add("aa", now); !ok || err != nil {
		t.Fatalf("ilk kullanım reddedildi: %v", err)
	}
	if ok, _ := n.add("aa", now); ok {
		t.Fatal("aynı nonce ikinci kez kabul edildi")
	}
	// Ajan yeniden başlasa da kullanılmış nonce hatırlanır.
	if ok, _ := loadNonces(p).add("aa", now); ok {
		t.Fatal("yeniden başlatma sonrası tekrar kabul edildi")
	}
	// Çok eski kayıtlar temizlenir (bu komutlar zaten zaman damgasından reddedilir).
	n.add("eski", time.Now().Add(-time.Hour).UnixMilli())
	n.add("bb", now)
	if _, ok := loadNonces(p).m["eski"]; ok {
		t.Fatal("eski nonce temizlenmedi")
	}
}

func TestNonceWriteErrorIsReported(t *testing.T) {
	n := loadNonces(filepath.Join(t.TempDir(), "yok", "nonces.json"))
	ok, err := n.add("cc", time.Now().UnixMilli())
	if !ok || err == nil {
		t.Fatalf("yazma hatası bildirilmedi: ok=%v err=%v", ok, err)
	}
	if again, _ := n.add("cc", time.Now().UnixMilli()); again {
		t.Fatal("diske yazılamasa da bellekte tekrar reddedilmeli")
	}
}

func TestModURLAllowList(t *testing.T) {
	for u, want := range map[string]bool{
		"https://cdn.modrinth.com/data/AANobbMI/versions/x/sodium.jar": true,
		"http://cdn.modrinth.com/data/x.jar":                           false,
		"https://cdn.modrinth.com.evil.example/x.jar":                  false,
		"https://evil.example/https://cdn.modrinth.com/x.jar":          false,
	} {
		if isAllowedModURL(u) != want {
			t.Errorf("%s: %v bekleniyordu", u, want)
		}
	}
}
