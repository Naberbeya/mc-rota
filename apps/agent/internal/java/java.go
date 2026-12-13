// Package java Minecraft sürümüne uygun Eclipse Temurin (Adoptium) JRE'sini
// ajan veri klasörüne indirir ve SHA-256 ile doğrular.
package java

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"mcrota/agent/internal/archive"
)

// FeatureFor Minecraft sürümü için gereken Java ana sürümünü döndürür.
func FeatureFor(mc string) int {
	parts := strings.Split(mc, ".")
	minor, patch := 0, 0
	if len(parts) > 1 {
		minor, _ = strconv.Atoi(parts[1])
	}
	if len(parts) > 2 {
		patch, _ = strconv.Atoi(parts[2])
	}
	switch {
	case parts[0] != "1":
		return 21 // 1.x dışındaki (yeni numaralandırma) sürümler
	case minor >= 21 || (minor == 20 && patch >= 5):
		return 21
	case minor >= 18:
		return 17
	case minor == 17:
		return 17
	default:
		return 8
	}
}

type asset struct {
	Binary struct {
		Package struct {
			Link     string `json:"link"`
			Checksum string `json:"checksum"`
			Name     string `json:"name"`
		} `json:"package"`
	} `json:"binary"`
}

func platform() (osName, arch string) {
	osName = map[string]string{"darwin": "mac", "linux": "linux", "windows": "windows"}[runtime.GOOS]
	arch = map[string]string{"amd64": "x64", "arm64": "aarch64"}[runtime.GOARCH]
	return
}

// Ensure JRE'yi gerekirse indirir ve java çalıştırılabilir dosyasının yolunu döndürür.
func Ensure(ctx context.Context, dataDir string, feature int, logf func(string, ...any)) (string, error) {
	dir := filepath.Join(dataDir, "runtime", fmt.Sprintf("java-%d", feature))
	if bin, err := findJava(dir); err == nil {
		return bin, nil
	}
	osName, arch := platform()
	if osName == "" || arch == "" {
		return "", fmt.Errorf("desteklenmeyen platform: %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	url := fmt.Sprintf("https://api.adoptium.net/v3/assets/latest/%d/hotspot?os=%s&architecture=%s&image_type=jre&vendor=eclipse", feature, osName, arch)
	var assets []asset
	if err := getJSON(ctx, url, &assets); err != nil {
		return "", fmt.Errorf("Adoptium sorgusu: %w", err)
	}
	if len(assets) == 0 {
		return "", fmt.Errorf("Java %d için JRE bulunamadı", feature)
	}
	pkg := assets[0].Binary.Package
	logf("Java %d indiriliyor: %s", feature, pkg.Name)

	tmp := dir + ".download"
	if err := download(ctx, pkg.Link, tmp, pkg.Checksum); err != nil {
		return "", err
	}
	defer os.Remove(tmp)
	extractDir := dir + ".tmp"
	os.RemoveAll(extractDir)
	if strings.HasSuffix(pkg.Name, ".zip") {
		err := unzip(tmp, extractDir)
		if err != nil {
			return "", err
		}
	} else if err := untarGz(tmp, extractDir); err != nil {
		return "", err
	}
	os.RemoveAll(dir)
	if err := os.Rename(extractDir, dir); err != nil {
		return "", err
	}
	return findJava(dir)
}

func findJava(dir string) (string, error) {
	name := "java"
	if runtime.GOOS == "windows" {
		name = "java.exe"
	}
	candidates, _ := filepath.Glob(filepath.Join(dir, "*", "bin", name))
	mac, _ := filepath.Glob(filepath.Join(dir, "*", "Contents", "Home", "bin", name))
	candidates = append(mac, candidates...)
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, nil
		}
	}
	return "", fmt.Errorf("java bulunamadı: %s", dir)
}

func getJSON(ctx context.Context, url string, v any) error {
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	req.Header.Set("User-Agent", "mc-rota-agent")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("HTTP %d: %s", res.StatusCode, url)
	}
	return json.NewDecoder(res.Body).Decode(v)
}

// download dosyayı indirir ve verilen SHA-256 ile doğrular; uyuşmazsa siler.
func download(ctx context.Context, url, dst, sha string) error {
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	req.Header.Set("User-Agent", "mc-rota-agent")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("HTTP %d: %s", res.StatusCode, url)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), res.Body)
	f.Close()
	if err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, sha) {
		os.Remove(dst)
		return fmt.Errorf("Java paketinin SHA-256 özeti uyuşmuyor")
	}
	return nil
}

func untarGz(src, dst string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	return archive.ExtractTar(tar.NewReader(gz), dst)
}

func unzip(src, dst string) error {
	r, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer r.Close()
	for _, f := range r.File {
		target, err := archive.SafeJoin(dst, f.Name)
		if err != nil {
			return err
		}
		if f.FileInfo().IsDir() {
			os.MkdirAll(target, 0o755)
			continue
		}
		os.MkdirAll(filepath.Dir(target), 0o755)
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, f.Mode()|0o600)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(out, rc)
		rc.Close()
		out.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
