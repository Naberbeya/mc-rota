// Package store ajan diskindeki dünya sürümü arşivlerini ve çalışma klasörünü yönetir.
//
//	<veri>/groups/<grup>/versions/v000012.tar.zst   sürüm arşivleri (son 3 tutulur)
//	<veri>/groups/<grup>/server/                    çalışan sunucunun klasörü
package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
)

// Keep her ajanın yerelde sakladığı sürüm sayısı.
const Keep = 3

// Managed sürüm arşivine giren ve sürüm açılırken değiştirilen yollar.
// Sunucu kurulum dosyaları (jar, kütüphaneler) arşive girmez; her host kendisi kurar.
var Managed = []string{
	"world", "mods", "config", "server.properties",
	"ops.json", "whitelist.json", "banned-players.json", "banned-ips.json",
}

type Store struct{ Root string }

var uuidRe = regexp.MustCompile(`^[0-9a-f-]{36}$`)

func (s Store) group(g string) string {
	if !uuidRe.MatchString(g) {
		panic("geçersiz grup kimliği: " + g)
	}
	return filepath.Join(s.Root, "groups", g)
}

// GroupDir disk kotasının ölçüldüğü klasör.
func (s Store) GroupDir(g string) string { return s.group(g) }

func (s Store) ServerDir(g string) string { return filepath.Join(s.group(g), "server") }

func (s Store) versionsDir(g string) string { return filepath.Join(s.group(g), "versions") }

func (s Store) Path(g string, v int) string {
	return filepath.Join(s.versionsDir(g), fmt.Sprintf("v%06d.tar.zst", v))
}

// PartPath yarım kalan P2P aktarımının dosyası (kaldığı yerden devam için).
func (s Store) PartPath(g string, v int) string { return s.Path(g, v) + ".part" }

func (s Store) Has(g string, v int) bool {
	_, err := os.Stat(s.Path(g, v))
	return err == nil
}

var fileRe = regexp.MustCompile(`^v(\d{6})\.tar\.zst$`)

// List yerel sürümleri küçükten büyüğe döndürür.
func (s Store) List(g string) []int {
	entries, _ := os.ReadDir(s.versionsDir(g))
	var out []int
	for _, e := range entries {
		if m := fileRe.FindStringSubmatch(e.Name()); m != nil {
			n, _ := strconv.Atoi(m[1])
			out = append(out, n)
		}
	}
	sort.Ints(out)
	return out
}

// Put tamamlanmış bir arşivi sürüm olarak yerine taşır.
func (s Store) Put(g string, v int, src string) error {
	if err := os.MkdirAll(s.versionsDir(g), 0o755); err != nil {
		return err
	}
	return os.Rename(src, s.Path(g, v))
}

// TempArchive yeni arşiv için geçici dosya yolu.
func (s Store) TempArchive(g string) (string, error) {
	if err := os.MkdirAll(s.versionsDir(g), 0o755); err != nil {
		return "", err
	}
	return filepath.Join(s.versionsDir(g), "new.tar.zst.tmp"), nil
}

// Prune en yeni Keep sürüm dışındakileri siler ve silinenleri döndürür.
func (s Store) Prune(g string) []int {
	list := s.List(g)
	if len(list) <= Keep {
		return nil
	}
	removed := list[:len(list)-Keep]
	for _, v := range removed {
		os.Remove(s.Path(g, v))
	}
	return removed
}

// Marker çalışma klasöründeki dünyanın hangi sürümden geldiğini ve temiz kapanıp kapanmadığını tutar.
type Marker struct {
	Version int  `json:"version"`
	Clean   bool `json:"clean"`
}

func (s Store) markerPath(g string) string {
	return filepath.Join(s.ServerDir(g), ".mcrota-world.json")
}

func (s Store) Marker(g string) (Marker, bool) {
	var m Marker
	raw, err := os.ReadFile(s.markerPath(g))
	if err != nil || json.Unmarshal(raw, &m) != nil {
		return m, false
	}
	return m, true
}

func (s Store) SetMarker(g string, m Marker) error {
	os.MkdirAll(s.ServerDir(g), 0o755)
	raw, _ := json.Marshal(m)
	return os.WriteFile(s.markerPath(g), raw, 0o644)
}

// ResetManaged çalışma klasöründeki sürüme ait yolları siler (kurulum dosyalarına dokunmaz).
func (s Store) ResetManaged(g string) error {
	for _, p := range Managed {
		if err := os.RemoveAll(filepath.Join(s.ServerDir(g), p)); err != nil {
			return err
		}
	}
	return nil
}
