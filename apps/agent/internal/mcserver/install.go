// Package mcserver Minecraft sunucusunu kurar (Vanilla, Fabric, NeoForge, Forge)
// ve sunucu sürecini yönetir.
package mcserver

import (
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Profile grubun sunucu profili (backend'deki server_profiles satırı).
type Profile struct {
	MCVersion     string  `json:"mc_version"`
	Loader        string  `json:"loader"`
	LoaderVersion *string `json:"loader_version"`
	MaxPlayers    int     `json:"max_players"`
	Mods          []Mod   `json:"mods"`
}

type Mod struct {
	ProjectID  string `json:"project_id"`
	VersionID  string `json:"version_id"`
	Name       string `json:"name"`
	Filename   string `json:"filename"`
	URL        string `json:"url"`
	SHA1       string `json:"sha1"`
	SHA512     string `json:"sha512"`
	Size       int64  `json:"size"`
	ServerSide string `json:"server_side"`
}

// Install kurulumun sonucu: sunucuyu başlatmak için java'ya verilecek argümanlar.
type Install struct {
	Loader        string   `json:"loader"`
	MCVersion     string   `json:"mc_version"`
	LoaderVersion string   `json:"loader_version"`
	Args          []string `json:"args"`
}

const installMarker = ".mcrota-install.json"

type Logf func(format string, args ...any)

// Ensure profile uygun sunucuyu dir içine kurar (zaten kuruluysa atlar).
// cacheDir indirilen Minecraft jar'larının paylaşılan önbelleğidir.
func Ensure(ctx context.Context, dir, cacheDir, javaBin string, p Profile, logf Logf) (Install, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Install{}, err
	}
	want := ""
	if p.LoaderVersion != nil {
		want = *p.LoaderVersion
	}
	if raw, err := os.ReadFile(filepath.Join(dir, installMarker)); err == nil {
		var prev Install
		if json.Unmarshal(raw, &prev) == nil && prev.Loader == p.Loader && prev.MCVersion == p.MCVersion &&
			(want == "" || want == prev.LoaderVersion) {
			return prev, nil
		}
	}
	var inst Install
	var err error
	switch p.Loader {
	case "vanilla":
		inst, err = installVanilla(ctx, dir, cacheDir, p.MCVersion, logf)
	case "fabric":
		inst, err = installFabric(ctx, dir, cacheDir, p.MCVersion, want, logf)
	case "neoforge":
		inst, err = installForgeLike(ctx, dir, cacheDir, javaBin, p.MCVersion, want, neoforge, logf)
	case "forge":
		inst, err = installForgeLike(ctx, dir, cacheDir, javaBin, p.MCVersion, want, forge, logf)
	default:
		err = fmt.Errorf("bilinmeyen sunucu türü: %s", p.Loader)
	}
	if err != nil {
		return Install{}, err
	}
	raw, _ := json.MarshalIndent(inst, "", "  ")
	return inst, os.WriteFile(filepath.Join(dir, installMarker), raw, 0o644)
}

// --- Vanilla ---------------------------------------------------------------

// vanillaJar Mojang sunucu jar'ını SHA-1 ile doğrulayarak paylaşılan önbelleğe indirir.
// Fabric başlatıcısı da sunucu klasöründe bu jar'ı bulursa yeniden indirmez.
func vanillaJar(ctx context.Context, cacheDir, mc string, logf Logf) (string, error) {
	var manifest struct {
		Versions []struct {
			ID  string `json:"id"`
			URL string `json:"url"`
		} `json:"versions"`
	}
	if err := getJSON(ctx, "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json", &manifest); err != nil {
		return "", err
	}
	for _, v := range manifest.Versions {
		if v.ID != mc {
			continue
		}
		var meta struct {
			Downloads struct {
				Server struct {
					SHA1 string `json:"sha1"`
					URL  string `json:"url"`
				} `json:"server"`
			} `json:"downloads"`
		}
		if err := getJSON(ctx, v.URL, &meta); err != nil {
			return "", err
		}
		srv := meta.Downloads.Server
		if srv.URL == "" || len(srv.SHA1) != 40 {
			return "", fmt.Errorf("%s için sunucu dosyası yok", mc)
		}
		dst := filepath.Join(cacheDir, "minecraft", srv.SHA1+".jar")
		if _, err := os.Stat(dst); err == nil {
			return dst, nil
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", err
		}
		logf("Minecraft %s sunucusu indiriliyor", mc)
		return dst, downloadVerified(ctx, srv.URL, dst, sha1.New, srv.SHA1)
	}
	return "", fmt.Errorf("Minecraft sürümü bulunamadı: %s", mc)
}

func installVanilla(ctx context.Context, dir, cacheDir, mc string, logf Logf) (Install, error) {
	jar, err := vanillaJar(ctx, cacheDir, mc, logf)
	if err != nil {
		return Install{}, err
	}
	if err := copyFile(jar, filepath.Join(dir, "server.jar")); err != nil {
		return Install{}, err
	}
	return Install{Loader: "vanilla", MCVersion: mc, Args: []string{"-jar", "server.jar"}}, nil
}

// --- Fabric ----------------------------------------------------------------

func installFabric(ctx context.Context, dir, cacheDir, mc, loader string, logf Logf) (Install, error) {
	if loader == "" {
		var loaders []struct {
			Loader struct {
				Version string `json:"version"`
				Stable  bool   `json:"stable"`
			} `json:"loader"`
		}
		if err := getJSON(ctx, "https://meta.fabricmc.net/v2/versions/loader/"+mc, &loaders); err != nil {
			return Install{}, err
		}
		for _, l := range loaders {
			if l.Loader.Stable {
				loader = l.Loader.Version
				break
			}
		}
		if loader == "" {
			return Install{}, fmt.Errorf("Fabric, Minecraft %s sürümünü desteklemiyor", mc)
		}
	}
	var installers []struct {
		Version string `json:"version"`
		Stable  bool   `json:"stable"`
	}
	if err := getJSON(ctx, "https://meta.fabricmc.net/v2/versions/installer", &installers); err != nil {
		return Install{}, err
	}
	installer := ""
	for _, i := range installers {
		if i.Stable {
			installer = i.Version
			break
		}
	}
	if installer == "" {
		return Install{}, fmt.Errorf("Fabric yükleyicisi bulunamadı")
	}
	logf("Fabric %s (Minecraft %s) kuruluyor", loader, mc)
	url := fmt.Sprintf("https://meta.fabricmc.net/v2/versions/loader/%s/%s/%s/server/jar", mc, loader, installer)
	// Fabric meta bu dosya için özet yayınlamıyor; yalnızca HTTPS ile indirilir.
	// Başlatıcı, Minecraft sunucu jar'ını ve kütüphaneleri kendisi özetle doğrulayarak indirir.
	if err := downloadVerified(ctx, url, filepath.Join(dir, "fabric-server-launch.jar"), nil, ""); err != nil {
		return Install{}, err
	}
	jar, err := vanillaJar(ctx, cacheDir, mc, logf)
	if err != nil {
		return Install{}, err
	}
	if err := copyFile(jar, filepath.Join(dir, "server.jar")); err != nil {
		return Install{}, err
	}
	// Başlatıcıya önbellekten konan (SHA-1 doğrulanmış) jar'ı göster; yoksa kendisi yeniden indirir.
	return Install{Loader: "fabric", MCVersion: mc, LoaderVersion: loader,
		Args: []string{"-Dfabric.installer.server.gameJar=server.jar", "-jar", "fabric-server-launch.jar"}}, nil
}

// --- NeoForge / Forge --------------------------------------------------------

type forgeKind struct {
	name       string
	resolve    func(ctx context.Context, mc string) (string, error)
	installer  func(mc, v string) string
	argsFolder func(mc, v string) string
}

var neoforge = forgeKind{
	name: "NeoForge",
	resolve: func(ctx context.Context, mc string) (string, error) {
		// Minecraft 1.X.Y -> NeoForge X.Y.*
		parts := strings.Split(mc, ".")
		if len(parts) < 2 || parts[0] != "1" {
			return "", fmt.Errorf("NeoForge için desteklenmeyen sürüm: %s", mc)
		}
		patch := "0"
		if len(parts) > 2 {
			patch = parts[2]
		}
		prefix := parts[1] + "." + patch + "."
		var res struct {
			Versions []string `json:"versions"`
		}
		if err := getJSON(ctx, "https://maven.neoforged.net/api/maven/versions/releases/net/neoforged/neoforge", &res); err != nil {
			return "", err
		}
		best := ""
		for _, v := range res.Versions {
			if strings.HasPrefix(v, prefix) && !strings.Contains(v, "beta") && !strings.Contains(v, "alpha") {
				if best == "" || versionLess(best, v) {
					best = v
				}
			}
		}
		if best == "" {
			return "", fmt.Errorf("NeoForge, Minecraft %s için kararlı sürüm yayınlamamış", mc)
		}
		return best, nil
	},
	installer: func(_, v string) string {
		return fmt.Sprintf("https://maven.neoforged.net/releases/net/neoforged/neoforge/%s/neoforge-%s-installer.jar", v, v)
	},
	argsFolder: func(_, v string) string { return "libraries/net/neoforged/neoforge/" + v },
}

var forge = forgeKind{
	name: "Forge",
	resolve: func(ctx context.Context, mc string) (string, error) {
		var promos struct {
			Promos map[string]string `json:"promos"`
		}
		if err := getJSON(ctx, "https://files.minecraftforge.net/net/minecraftforge/forge/promotions_slim.json", &promos); err != nil {
			return "", err
		}
		if v := promos.Promos[mc+"-recommended"]; v != "" {
			return v, nil
		}
		if v := promos.Promos[mc+"-latest"]; v != "" {
			return v, nil
		}
		return "", fmt.Errorf("Forge, Minecraft %s için sürüm yayınlamamış", mc)
	},
	installer: func(mc, v string) string {
		return fmt.Sprintf("https://maven.minecraftforge.net/net/minecraftforge/forge/%s-%s/forge-%s-%s-installer.jar", mc, v, mc, v)
	},
	argsFolder: func(mc, v string) string { return "libraries/net/minecraftforge/forge/" + mc + "-" + v },
}

func installForgeLike(ctx context.Context, dir, cacheDir, javaBin, mc, v string, k forgeKind, logf Logf) (Install, error) {
	if FeatureMinor(mc) < 17 {
		return Install{}, fmt.Errorf("%s yalnızca Minecraft 1.17 ve sonrası için destekleniyor", k.name)
	}
	var err error
	if v == "" {
		if v, err = k.resolve(ctx, mc); err != nil {
			return Install{}, err
		}
	}
	url := k.installer(mc, v)
	sha, err := fetchText(ctx, url+".sha1")
	if err != nil {
		return Install{}, fmt.Errorf("%s yükleyici özeti alınamadı: %w", k.name, err)
	}
	inst := filepath.Join(dir, "installer.jar")
	logf("%s %s (Minecraft %s) kuruluyor", k.name, v, mc)
	if err := downloadVerified(ctx, url, inst, sha1.New, strings.Fields(sha)[0]); err != nil {
		return Install{}, err
	}
	defer os.Remove(inst)
	// Yükleyici vanilla jar'ı bu konumda bulursa Mojang'dan yeniden indirmez.
	jar, err := vanillaJar(ctx, cacheDir, mc, logf)
	if err != nil {
		return Install{}, err
	}
	lib := filepath.Join(dir, "libraries", "net", "minecraft", "server", mc, "server-"+mc+".jar")
	if err := os.MkdirAll(filepath.Dir(lib), 0o755); err != nil {
		return Install{}, err
	}
	if err := copyFile(jar, lib); err != nil {
		return Install{}, err
	}
	// Yükleyici kütüphaneleri kendisi indirir; ağ hatasında yeniden denenir.
	for attempt := 1; ; attempt++ {
		cmd := exec.CommandContext(ctx, javaBin, "-jar", "installer.jar", "--installServer")
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err == nil {
			break
		}
		tail := string(out)
		if len(tail) > 1500 {
			tail = tail[len(tail)-1500:]
		}
		if attempt == 3 || ctx.Err() != nil {
			return Install{}, fmt.Errorf("%s kurulumu başarısız: %v\n%s", k.name, err, tail)
		}
		logf("%s yükleyicisi başarısız oldu, yeniden deneniyor (%d/3)", k.name, attempt+1)
	}
	argsFile := "unix_args.txt"
	if runtime.GOOS == "windows" {
		argsFile = "win_args.txt"
	}
	rel := filepath.ToSlash(filepath.Join(k.argsFolder(mc, v), argsFile))
	if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
		return Install{}, fmt.Errorf("%s kurulumu tamamlandı ama başlatma dosyası yok: %s", k.name, rel)
	}
	return Install{Loader: strings.ToLower(k.name), MCVersion: mc, LoaderVersion: v, Args: []string{"@" + rel}}, nil
}

// FeatureMinor "1.X.Y" biçimindeki sürümün X değerini döndürür.
func FeatureMinor(mc string) int {
	parts := strings.Split(mc, ".")
	if len(parts) < 2 {
		return 0
	}
	n, _ := strconv.Atoi(parts[1])
	return n
}

func versionLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		na, _ := strconv.Atoi(pa[i])
		nb, _ := strconv.Atoi(pb[i])
		if na != nb {
			return na < nb
		}
	}
	return len(pa) < len(pb)
}

// --- HTTP yardımcıları --------------------------------------------------------

func getJSON(ctx context.Context, url string, v any) error {
	body, err := get(ctx, url)
	if err != nil {
		return err
	}
	defer body.Close()
	return json.NewDecoder(body).Decode(v)
}

func fetchText(ctx context.Context, url string) (string, error) {
	body, err := get(ctx, url)
	if err != nil {
		return "", err
	}
	defer body.Close()
	b, err := io.ReadAll(io.LimitReader(body, 4096))
	return strings.TrimSpace(string(b)), err
}

// get isteği yapar; ağ hatası ve 5xx yanıtlarında üç kez dener.
func get(ctx context.Context, url string) (io.ReadCloser, error) {
	var last error
	for attempt := 1; attempt <= 3; attempt++ {
		req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "mc-rota-agent")
		res, err := http.DefaultClient.Do(req)
		switch {
		case err != nil:
			last = err
		case res.StatusCode == 200:
			return res.Body, nil
		default:
			res.Body.Close()
			last = fmt.Errorf("HTTP %d: %s", res.StatusCode, url)
			if res.StatusCode < 500 {
				return nil, last
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(attempt) * 2 * time.Second):
		}
	}
	return nil, last
}

// downloadVerified dosyayı indirir; newHash verilmişse özeti karşılaştırır.
// Yarıda kesilen indirme üç kez yeniden denenir.
func downloadVerified(ctx context.Context, url, dst string, newHash func() hash.Hash, want string) error {
	var err error
	for attempt := 1; attempt <= 3; attempt++ {
		var h hash.Hash
		if newHash != nil {
			h = newHash()
		}
		if err = downloadOnce(ctx, url, dst, h, want); err == nil || ctx.Err() != nil {
			return err
		}
	}
	return err
}

func downloadOnce(ctx context.Context, url, dst string, h hash.Hash, want string) error {
	body, err := get(ctx, url)
	if err != nil {
		return err
	}
	defer body.Close()
	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	w := io.Writer(f)
	if h != nil {
		w = io.MultiWriter(f, h)
	}
	_, err = io.Copy(w, body)
	f.Close()
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if h != nil && !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), want) {
		os.Remove(tmp)
		return fmt.Errorf("özet uyuşmuyor: %s", url)
	}
	return os.Rename(tmp, dst)
}

// --- Modlar ------------------------------------------------------------------

// SyncMods profildeki sunucu tarafı modları cacheDir'e indirir (SHA-512 ile doğrular)
// ve dir/mods klasörünü profille aynı hale getirir.
func SyncMods(ctx context.Context, dir, cacheDir string, p Profile, allowed func(string) bool, logf Logf) error {
	modsDir := filepath.Join(dir, "mods")
	if p.Loader == "vanilla" {
		return nil
	}
	if err := os.MkdirAll(modsDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return err
	}
	want := map[string]Mod{}
	for _, m := range p.Mods {
		if m.ServerSide == "unsupported" {
			continue
		}
		if !allowed(m.URL) {
			return fmt.Errorf("mod adresine izin verilmiyor: %s", m.URL)
		}
		if filepath.Base(m.Filename) != m.Filename || !strings.HasSuffix(m.Filename, ".jar") {
			return fmt.Errorf("geçersiz mod dosya adı: %q", m.Filename)
		}
		want[m.Filename] = m
	}
	entries, _ := os.ReadDir(modsDir)
	for _, e := range entries {
		if _, ok := want[e.Name()]; !ok && strings.HasSuffix(e.Name(), ".jar") {
			logf("Profilde olmayan mod kaldırıldı: %s", e.Name())
			os.Remove(filepath.Join(modsDir, e.Name()))
		}
	}
	names := make([]string, 0, len(want))
	for n := range want {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		m := want[n]
		cached := filepath.Join(cacheDir, m.SHA512+".jar")
		if _, err := os.Stat(cached); err != nil {
			logf("Mod indiriliyor: %s", m.Name)
			if err := downloadVerified(ctx, m.URL, cached, sha512.New, m.SHA512); err != nil {
				return fmt.Errorf("%s: %w", m.Name, err)
			}
		}
		target := filepath.Join(modsDir, n)
		if sum, err := fileHash(target, sha512.New()); err == nil && strings.EqualFold(sum, m.SHA512) {
			continue
		}
		if err := copyFile(cached, target); err != nil {
			return err
		}
	}
	return nil
}

func fileHash(p string, h hash.Hash) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
