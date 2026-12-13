// Package tunnel oyuncuların ev ağındaki (NAT arkasındaki) sunucuya dışarıdan
// bağlanabilmesi için ücretsiz bore (https://github.com/ekzhang/bore) tüneli açar.
// Varsayılan sunucu bore.pub'dır; hesap gerektirmez. İsteyen kendi bore sunucusunu kullanabilir.
package tunnel

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const boreVersion = "v0.6.0"

// Sürüm dosyalarının SHA-256 özetleri sabitlenmiştir; indirilen dosya uyuşmazsa çalıştırılmaz.
var boreAssets = map[string][2]string{
	"darwin/arm64":  {"aarch64-apple-darwin.tar.gz", "65f43a67b90874700538bdb6064c5e92276e64dfba24f5cd72ef24a035eec3bc"},
	"darwin/amd64":  {"x86_64-apple-darwin.tar.gz", "206db723a382bbc18d2893fc8472868e0b5f41de35975269aab7891ecc8659cc"},
	"linux/amd64":   {"x86_64-unknown-linux-musl.tar.gz", "e484d1e3acba77169b773f31a5bfb34192d4b660f44a094a658a2522cd2270f7"},
	"linux/arm64":   {"aarch64-unknown-linux-musl.tar.gz", "ffc4515f3617420b243758cf36ed6a63208d7dba76b2ec3e90d1f476a9742951"},
	"windows/amd64": {"x86_64-pc-windows-msvc.zip", "01709c64fe2787cdc9a21d7030b0f08ad72dff0c36b7ecb72f4f667a55a34b4f"},
}

func binName() string {
	if runtime.GOOS == "windows" {
		return "bore.exe"
	}
	return "bore"
}

// Ensure bore'u ajan veri klasörüne indirir ve yolunu döndürür.
func Ensure(ctx context.Context, dataDir string) (string, error) {
	dir := filepath.Join(dataDir, "bin", "bore-"+boreVersion)
	bin := filepath.Join(dir, binName())
	if _, err := os.Stat(bin); err == nil {
		return bin, nil
	}
	a, ok := boreAssets[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		return "", fmt.Errorf("bu platform için tünel aracı yok: %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	url := fmt.Sprintf("https://github.com/ekzhang/bore/releases/download/%s/bore-%s-%s", boreVersion, boreVersion, a[0])
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("bore indirilemedi: HTTP %d", res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != a[1] {
		return "", fmt.Errorf("bore arşivinin SHA-256 özeti uyuşmuyor")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := extractOne(raw, a[0], binName(), bin); err != nil {
		return "", err
	}
	return bin, nil
}

func extractOne(raw []byte, name, want, dst string) error {
	write := func(r io.Reader) error {
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, r)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return err
	}
	if filepath.Ext(name) == ".zip" {
		zr, err := zip.NewReader(bytesReaderAt(raw), int64(len(raw)))
		if err != nil {
			return err
		}
		for _, f := range zr.File {
			if filepath.Base(f.Name) == want {
				rc, err := f.Open()
				if err != nil {
					return err
				}
				defer rc.Close()
				return write(rc)
			}
		}
		return fmt.Errorf("arşivde %s yok", want)
	}
	gz, err := gzip.NewReader(bytesReader(raw))
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err != nil {
			return fmt.Errorf("arşivde %s yok", want)
		}
		if filepath.Base(h.Name) == want && h.Typeflag == tar.TypeReg {
			return write(tr)
		}
	}
}

// Tunnel çalışan bir bore süreci.
type Tunnel struct {
	Address string
	cmd     *exec.Cmd
	done    chan struct{}
}

var listenRe = regexp.MustCompile(`listening at ([^\s\x1b]+:\d+)`)

// Open yerel portu tünel sunucusuna açar ve genel adresi döndürür. bore'un
// sonraki çıktısı (bağlantı hataları gibi) logf'e iletilir.
func Open(ctx context.Context, bin, server string, localPort int, logf func(string, ...any)) (*Tunnel, error) {
	cmd := exec.Command(bin, "local", strconv.Itoa(localPort), "--to", server)
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "RUST_LOG=info")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	t := &Tunnel{cmd: cmd, done: make(chan struct{})}
	addr := make(chan string, 1)
	var mu sync.Mutex
	var last string
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			line := sc.Text()
			mu.Lock()
			last = line
			mu.Unlock()
			if m := listenRe.FindStringSubmatch(line); m != nil {
				select {
				case addr <- m[1]:
				default:
				}
			} else if logf != nil && (strings.Contains(line, "WARN") || strings.Contains(line, "ERROR")) {
				logf("tünel: %s", ansiRe.ReplaceAllString(line, ""))
			}
		}
	}()
	go func() {
		cmd.Wait()
		close(t.done)
	}()
	select {
	case a := <-addr:
		t.Address = a
		return t, nil
	case <-t.done:
		mu.Lock()
		defer mu.Unlock()
		return nil, fmt.Errorf("tünel açılamadı (%s): %s", server, ansiRe.ReplaceAllString(last, ""))
	case <-time.After(20 * time.Second):
		t.Close()
		return nil, fmt.Errorf("tünel sunucusu (%s) yanıt vermedi", server)
	case <-ctx.Done():
		t.Close()
		return nil, ctx.Err()
	}
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// Pid bore sürecinin kimliği.
func (t *Tunnel) Pid() int { return t.cmd.Process.Pid }

// Done tünel süreci biterse kapanır.
func (t *Tunnel) Done() <-chan struct{} { return t.done }

func (t *Tunnel) Close() {
	if t.cmd.Process != nil {
		t.cmd.Process.Kill()
	}
	<-t.done
}
