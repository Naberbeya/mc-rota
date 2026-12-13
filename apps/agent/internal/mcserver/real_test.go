//go:build mc

// Gerçek Minecraft sunucusu testleri. İnternet ve ~500 MB indirme gerektirir:
//
//	go test -tags mc -run . -v ./internal/mcserver/
package mcserver

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"mcrota/agent/internal/java"
)

func testCache(t *testing.T) string {
	d := os.Getenv("MCROTA_TEST_CACHE")
	if d == "" {
		d = filepath.Join(os.TempDir(), "mcrota-test-cache")
	}
	os.MkdirAll(d, 0o755)
	return d
}

func freePort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func TestRealFabricServer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	logf := func(f string, a ...any) { t.Logf(f, a...) }

	javaBin, err := java.Ensure(ctx, testCache(t), java.FeatureFor("1.21.1"), logf)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	p := Profile{MCVersion: "1.21.1", Loader: "fabric", MaxPlayers: 4}
	inst, err := Ensure(ctx, dir, testCache(t), javaBin, p, logf)
	if err != nil {
		t.Fatal(err)
	}
	if inst.LoaderVersion == "" {
		t.Fatal("Fabric loader sürümü çözülmedi")
	}
	if err := WriteEula(dir, time.Now()); err != nil {
		t.Fatal(err)
	}
	port := freePort(t)
	if err := WriteProperties(dir, ServerProperties(p, port)); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var log []string
	srv, err := Start(dir, javaBin, inst, 1024, func(l string) {
		mu.Lock()
		log = append(log, l)
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-srv.Ready():
	case <-srv.Exited():
		t.Fatalf("sunucu açılmadan kapandı: %v\n%s", srv.ExitErr(), strings.Join(log, "\n"))
	case <-time.After(8 * time.Minute):
		srv.Kill()
		t.Fatal("sunucu 8 dakikada açılmadı")
	}

	// RAM sınırı JVM tarafından gerçekten uygulanıyor mu?
	mu.Lock()
	joined := strings.Join(log, "\n")
	mu.Unlock()
	if !strings.Contains(joined, "-XX:MaxHeapSize=1073741824") {
		t.Fatalf("JVM yığın sınırı 1024 MB değil:\n%s", joined[:min(len(joined), 2000)])
	}
	// Sunucu gerçekten TCP portunu dinliyor mu?
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 3*time.Second)
	if err != nil {
		t.Fatalf("sunucu portu dinlemiyor: %v", err)
	}
	conn.Close()

	// Konsol komutu ile blok koy ve doğrula.
	if _, err := srv.ConsoleWait("setblock 0 100 0 minecraft:diamond_block", regexp.MustCompile(`Changed the block|Could not set`), 30*time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.ConsoleWait("execute if block 0 100 0 minecraft:diamond_block", regexp.MustCompile(`Test passed`), 30*time.Second); err != nil {
		t.Fatal(err)
	}

	stopCtx, stopCancel := context.WithTimeout(ctx, 3*time.Minute)
	defer stopCancel()
	if err := srv.Stop(stopCtx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "world", "level.dat")); err != nil {
		t.Fatalf("dünya kaydedilmedi: %v", err)
	}
	t.Logf("Fabric %s ile Minecraft 1.21.1 açıldı, blok koyuldu ve sunucu temiz kapandı", inst.LoaderVersion)
}

// Disk kotası dolunca çalışan gerçek sunucu kaydedilip durdurulur.
func TestRealServerStopsOnDiskQuota(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	logf := func(f string, a ...any) { t.Logf(f, a...) }
	javaBin, err := java.Ensure(ctx, testCache(t), 21, logf)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	p := Profile{MCVersion: "1.21.1", Loader: "fabric", MaxPlayers: 4}
	inst, err := Ensure(ctx, dir, testCache(t), javaBin, p, logf)
	if err != nil {
		t.Fatal(err)
	}
	WriteEula(dir, time.Now())
	WriteProperties(dir, ServerProperties(p, freePort(t)))
	srv, err := Start(dir, javaBin, inst, 1024, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	<-srv.Ready()

	used, _ := CheckQuota(dir, 1)
	limit := used.UsedBytes + 50<<20 // mevcut kullanım + 50 MB
	exceeded := make(chan QuotaEvent, 1)
	go WatchQuota(ctx, dir, limit, 200*time.Millisecond, func(e QuotaEvent) {
		if e.Exceeded {
			exceeded <- e
		}
	})
	// Kotayı doldur (ör. büyüyen dünya yerine).
	if err := os.WriteFile(filepath.Join(dir, "filler.bin"), make([]byte, 60<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-exceeded:
		t.Logf("kota doldu: %d / %d bayt", e.UsedBytes, e.LimitBytes)
	case <-time.After(30 * time.Second):
		t.Fatal("kota aşımı algılanmadı")
	}
	if err := srv.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-srv.Exited():
	default:
		t.Fatal("sunucu durmadı")
	}
}

// NeoForge ve Forge: gerçek yükleyici indirilir (SHA-1), --installServer çalışır,
// sunucu @unix_args.txt ile açılır ve temiz kapanır.
func TestRealForgeLikeServers(t *testing.T) {
	for _, loader := range []string{"neoforge", "forge"} {
		t.Run(loader, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
			defer cancel()
			logf := func(f string, a ...any) { t.Logf(f, a...) }
			javaBin, err := java.Ensure(ctx, testCache(t), java.FeatureFor("1.21.1"), logf)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			p := Profile{MCVersion: "1.21.1", Loader: loader, MaxPlayers: 4}
			inst, err := Ensure(ctx, dir, testCache(t), javaBin, p, logf)
			if err != nil {
				t.Fatal(err)
			}
			if inst.LoaderVersion == "" || !strings.HasPrefix(inst.Args[0], "@libraries/") {
				t.Fatalf("beklenmeyen kurulum: %+v", inst)
			}
			WriteEula(dir, time.Now())
			WriteProperties(dir, ServerProperties(p, freePort(t)))
			var mu sync.Mutex
			var log []string
			srv, err := Start(dir, javaBin, inst, 1536, func(l string) {
				mu.Lock()
				log = append(log, l)
				mu.Unlock()
			})
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-srv.Ready():
			case <-srv.Exited():
				mu.Lock()
				t.Fatalf("%s açılmadan kapandı: %v\n%s", loader, srv.ExitErr(), strings.Join(log[max(0, len(log)-30):], "\n"))
			case <-time.After(10 * time.Minute):
				srv.Kill()
				t.Fatalf("%s 10 dakikada açılmadı", loader)
			}
			mu.Lock()
			joined := strings.Join(log, "\n")
			mu.Unlock()
			if !strings.Contains(joined, "-XX:MaxHeapSize=1610612736") {
				t.Fatal("JVM yığın sınırı 1536 MB değil")
			}
			if err := srv.Stop(ctx); err != nil {
				t.Fatal(err)
			}
			t.Logf("%s %s ile Minecraft 1.21.1 açıldı ve temiz kapandı", loader, inst.LoaderVersion)
		})
	}
}
