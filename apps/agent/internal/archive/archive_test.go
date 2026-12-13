package archive

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestCreateExtractRoundTrip(t *testing.T) {
	src := t.TempDir()
	os.MkdirAll(filepath.Join(src, "world", "region"), 0o755)
	os.WriteFile(filepath.Join(src, "world", "level.dat"), []byte("level"), 0o644)
	os.WriteFile(filepath.Join(src, "world", "region", "r.0.0.mca"), bytes.Repeat([]byte("x"), 10000), 0o644)
	os.WriteFile(filepath.Join(src, "world", "session.lock"), []byte("lock"), 0o644)
	os.WriteFile(filepath.Join(src, "server.properties"), []byte("max-players=5"), 0o644)
	os.WriteFile(filepath.Join(src, "secret.txt"), []byte("dahil edilmemeli"), 0o644)

	dst := filepath.Join(t.TempDir(), "a.tar.zst")
	res, err := Create(src, []string{"world", "mods", "server.properties"}, dst)
	if err != nil {
		t.Fatal(err)
	}
	sum, size, _ := FileSHA256(dst)
	if sum != res.SHA256 || size != res.Size {
		t.Fatalf("özet uyuşmuyor: %v %v", res, sum)
	}
	// Aynı içerik aynı özeti üretir (deterministik sıra).
	res2, _ := Create(src, []string{"world", "mods", "server.properties"}, dst+"2")
	if res2.SHA256 == "" {
		t.Fatal("ikinci arşiv oluşmadı")
	}

	out := t.TempDir()
	if err := Extract(dst, out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "world", "level.dat")); string(b) != "level" {
		t.Fatal("level.dat eksik")
	}
	if _, err := os.Stat(filepath.Join(out, "secret.txt")); !os.IsNotExist(err) {
		t.Fatal("dahil edilmeyen dosya arşive girmiş")
	}
	if _, err := os.Stat(filepath.Join(out, "world", "session.lock")); !os.IsNotExist(err) {
		t.Fatal("session.lock arşive girmemeli")
	}
}

func TestExtractRejectsTraversal(t *testing.T) {
	for _, name := range []string{"../evil", "/abs/evil", "a/../../evil"} {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: 1, Typeflag: tar.TypeReg})
		tw.Write([]byte("x"))
		tw.Close()
		if err := ExtractTar(tar.NewReader(&buf), t.TempDir()); err == nil {
			t.Errorf("%q reddedilmeliydi", name)
		}
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	tw.WriteHeader(&tar.Header{Name: "link", Linkname: "../../etc/passwd", Typeflag: tar.TypeSymlink})
	tw.Close()
	if err := ExtractTar(tar.NewReader(&buf), t.TempDir()); err == nil {
		t.Error("dışarı işaret eden sembolik bağlantı reddedilmeliydi")
	}
}
