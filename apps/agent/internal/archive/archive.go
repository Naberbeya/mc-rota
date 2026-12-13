// Package archive dünya arşivlerini (tar + zstd) oluşturur ve güvenli şekilde açar.
package archive

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// SafeJoin arşivdeki yolu hedef klasöre bağlar; klasör dışına çıkan yolları reddeder.
func SafeJoin(root, name string) (string, error) {
	if filepath.IsAbs(name) || strings.Contains(name, "\\") {
		return "", fmt.Errorf("arşivde geçersiz yol: %q", name)
	}
	p := filepath.Join(root, filepath.FromSlash(name))
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("arşivde klasör dışına çıkan yol: %q", name)
	}
	return p, nil
}

// ExtractTar tar akışını dst altına açar. Yalnızca normal dosya, klasör ve
// klasör içinde kalan göreli sembolik bağlantılara izin verilir.
func ExtractTar(tr *tar.Reader, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		target, err := SafeJoin(dst, h.Name)
		if err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fs.FileMode(h.Mode)&0o755|0o600)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, tr)
			f.Close()
			if err != nil {
				return err
			}
		case tar.TypeSymlink:
			if filepath.IsAbs(h.Linkname) {
				return fmt.Errorf("arşivde mutlak sembolik bağlantı: %q", h.Name)
			}
			if _, err := SafeJoin(dst, filepath.ToSlash(filepath.Join(filepath.Dir(h.Name), h.Linkname))); err != nil {
				return err
			}
			os.MkdirAll(filepath.Dir(target), 0o755)
			if err := os.Symlink(h.Linkname, target); err != nil && !os.IsExist(err) {
				return err
			}
		default:
			// Cihaz dosyası, hard link vb. atlanır.
		}
	}
}

// Result oluşturulan arşivin özeti.
type Result struct {
	SHA256 string
	Size   int64
}

// Create root altındaki verilen yolları (dosya ya da klasör) dst'ye tar+zstd olarak yazar.
// Var olmayan yollar atlanır. Dosyalar sıralı eklenir.
func Create(root string, include []string, dst string) (Result, error) {
	f, err := os.Create(dst)
	if err != nil {
		return Result{}, err
	}
	h := sha256.New()
	counter := &countWriter{}
	zw, err := zstd.NewWriter(io.MultiWriter(f, h, counter), zstd.WithEncoderLevel(zstd.SpeedDefault))
	if err != nil {
		f.Close()
		return Result{}, err
	}
	tw := tar.NewWriter(zw)
	werr := func() error {
		for _, inc := range include {
			base := filepath.Join(root, inc)
			if _, err := os.Lstat(base); os.IsNotExist(err) {
				continue
			}
			var paths []string
			err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				paths = append(paths, p)
				return nil
			})
			if err != nil {
				return err
			}
			sort.Strings(paths)
			for _, p := range paths {
				if err := addFile(tw, root, p); err != nil {
					return err
				}
			}
		}
		return nil
	}()
	if werr == nil {
		werr = tw.Close()
	}
	if werr == nil {
		werr = zw.Close()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(dst)
		return Result{}, werr
	}
	return Result{SHA256: hex.EncodeToString(h.Sum(nil)), Size: counter.n}, nil
}

func addFile(tw *tar.Writer, root, p string) error {
	st, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() && !st.IsDir() {
		return nil
	}
	rel, _ := filepath.Rel(root, p)
	name := filepath.ToSlash(rel)
	// session.lock sunucu çalışırken kilitli olabilir; arşive gerek yok.
	if filepath.Base(p) == "session.lock" {
		return nil
	}
	hdr, err := tar.FileInfoHeader(st, "")
	if err != nil {
		return err
	}
	hdr.Name = name
	hdr.Uid, hdr.Gid, hdr.Uname, hdr.Gname = 0, 0, "", ""
	if st.IsDir() {
		hdr.Name += "/"
		return tw.WriteHeader(hdr)
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(tw, f)
	return err
}

// Extract tar+zstd arşivini dst'ye açar.
func Extract(src, dst string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	zr, err := zstd.NewReader(f)
	if err != nil {
		return err
	}
	defer zr.Close()
	return ExtractTar(tar.NewReader(zr), dst)
}

// FileSHA256 dosyanın SHA-256 özetini döndürür.
func FileSHA256(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

// DirSize klasörün toplam boyutunu bayt olarak döndürür.
func DirSize(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total, err
}

type countWriter struct{ n int64 }

func (c *countWriter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}
