// Package config ajanın yerel veri klasörünü ve ayarlarını yönetir.
// Ajan yalnızca bu klasörün içinde dosya okur/yazar.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// EulaURL kullanıcıya gösterilen Minecraft EULA adresi.
const EulaURL = "https://aka.ms/MinecraftEULA"

type Config struct {
	BackendURL string `json:"backend_url"`
	// PanelURL web sitesinin adresi (uygulama "Siteye git" ile buraya yönlendirir).
	PanelURL string `json:"panel_url,omitempty"`
	AnonKey  string `json:"anon_key"`

	Name    string `json:"name"`
	AgentID string `json:"agent_id,omitempty"`
	// OwnerID ajanı kaydeden kullanıcı. Başka hesapla giriş yapılırsa ajan yeniden kaydedilir.
	OwnerID string `json:"owner_id,omitempty"`
	// PairingKey web panelinden gelen komutları doğrulayan HMAC anahtarı (hex değil, ham bayt).
	PairingKey []byte `json:"pairing_key,omitempty"`

	// Kullanıcının kendi cihazında belirlediği sınırlar.
	RAMMB  int `json:"ram_mb"`
	DiskMB int `json:"disk_mb"`

	// Açık izinler. İkisi de true olmadan sunucu başlatılmaz.
	Consent      bool `json:"consent"`
	EulaAccepted bool `json:"eula_accepted"`
	// Autostart bilgisayar açılınca uygulamanın arka planda başlaması (kullanıcı onayıyla).
	Autostart bool `json:"autostart,omitempty"`

	// Tünel sunucusu (bore). Boşsa tünel açılmaz, yalnızca yerel ağ adresi verilir.
	TunnelServer string `json:"tunnel_server"`
	// Minecraft sunucu portu. 0 ise boş bir port seçilir.
	ServerPort int `json:"server_port"`
	// P2P için STUN sunucuları.
	STUN []string `json:"stun"`
}

type Session struct {
	UserID       string `json:"user_id"`
	RefreshToken string `json:"refresh_token"`
}

// Dir ajan veri klasörü. MCROTA_DATA ile değiştirilebilir (aynı makinede iki ajan testi için).
func Dir() string {
	if d := os.Getenv("MCROTA_DATA"); d != "" {
		abs, _ := filepath.Abs(d)
		return abs
	}
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	return filepath.Join(base, "mc-rota")
}

// CacheDir indirilen Java, sunucu ve mod dosyalarının önbelleği. MCROTA_CACHE ile
// paylaşılabilir (aynı makinedeki iki ajan testinde tekrar indirmemek için).
func CacheDir() string {
	if d := os.Getenv("MCROTA_CACHE"); d != "" {
		abs, _ := filepath.Abs(d)
		return abs
	}
	return filepath.Join(Dir(), "cache")
}

func Default() Config {
	return Config{
		Name:         hostname(),
		RAMMB:        3072,
		DiskMB:       10240,
		TunnelServer: "bore.pub",
		STUN:         []string{"stun:stun.l.google.com:19302", "stun:stun.cloudflare.com:3478"},
	}
}

func hostname() string {
	h, _ := os.Hostname()
	h = strings.TrimSuffix(h, ".local")
	if h == "" || len(h) > 40 {
		return "Bilgisayarım"
	}
	return h
}

func path(name string) string { return filepath.Join(Dir(), name) }

func Load() (Config, error) {
	c := Default()
	raw, err := os.ReadFile(path("config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return c, fmt.Errorf("ajan kurulmamış: önce `mcrota-agent setup` çalıştır")
	}
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(raw, &c)
}

func (c Config) Save() error { return writeJSON("config.json", c) }

func LoadSession() (Session, error) {
	var s Session
	raw, err := os.ReadFile(path("session.json"))
	if errors.Is(err, os.ErrNotExist) {
		return s, fmt.Errorf("giriş yapılmamış: önce `mcrota-agent login` çalıştır")
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(raw, &s)
}

func (s Session) Save() error { return writeJSON("session.json", s) }

// writeJSON dosyayı yalnızca kullanıcının okuyabileceği izinlerle atomik yazar.
func writeJSON(name string, v any) error {
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path(name + ".tmp")
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path(name))
}

// Validate sınırların makul olduğunu kontrol eder.
func (c Config) Validate(totalRAMMB int) error {
	if c.RAMMB < 512 {
		return fmt.Errorf("RAM en az 512 MB olmalı")
	}
	if totalRAMMB > 0 && c.RAMMB > totalRAMMB-1024 {
		return fmt.Errorf("RAM sınırı (%d MB) bu bilgisayarın belleğine (%d MB) göre çok yüksek; işletim sistemi için en az 1 GB bırak", c.RAMMB, totalRAMMB)
	}
	if c.DiskMB < 100 {
		return fmt.Errorf("disk kotası en az 100 MB olmalı")
	}
	return nil
}
