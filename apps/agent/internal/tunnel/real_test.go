//go:build net

// Gerçek internet üzerinden bore.pub tüneli testi: go test -tags net ./internal/tunnel/
package tunnel

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRealBoreTunnel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cache := filepath.Join(os.TempDir(), "mcrota-test-cache")
	bin, err := Ensure(ctx, cache)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Write([]byte("merhaba-mc-rota"))
			c.Close()
		}
	}()
	tun, err := Open(ctx, bin, "bore.pub", l.Addr().(*net.TCPAddr).Port, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer tun.Close()
	t.Logf("genel adres: %s", tun.Address)
	c, err := net.DialTimeout("tcp", tun.Address, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(10 * time.Second))
	b, _ := io.ReadAll(c)
	if string(b) != "merhaba-mc-rota" {
		t.Fatalf("tünelden gelen veri: %q", b)
	}
}
