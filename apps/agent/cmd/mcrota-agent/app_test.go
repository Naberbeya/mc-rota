package main

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mcrota/agent/internal/config"
	"mcrota/agent/internal/protocol"
)

func testApp(t *testing.T) *app {
	t.Setenv("MCROTA_DATA", t.TempDir())
	return &app{logFile: io.Discard, quit: make(chan struct{})}
}

// Kapanma menü, site, sinyal ve sistemin kendi "Çık" isteğinden aynı anda gelebilir: bir kez çalışmalı
// (eskiden ikinci istek kapalı kanalı yeniden kapatıp panic veriyordu).
func TestShutdownOnce(t *testing.T) {
	a := testApp(t)
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i%2 == 0 {
				a.shutdown()
			} else {
				a.requestQuit("test")
			}
		}()
	}
	wg.Wait()
	if !a.closing.Load() {
		t.Fatal("closing işaretlenmedi")
	}
	select {
	case <-a.quit:
	default:
		t.Fatal("shutdown kapanma isteğini iletmedi")
	}
}

func TestTrayIcon(t *testing.T) {
	img, err := png.Decode(bytes.NewReader(iconPNG))
	if err != nil || img.Bounds().Dx() != 32 {
		t.Fatalf("simge PNG değil: %v", err)
	}
	ico := icoWrap(iconPNG)
	if !bytes.Equal(ico[:6], []byte{0, 0, 1, 0, 1, 0}) || !bytes.Equal(ico[22:], iconPNG) {
		t.Fatal("ICO başlığı hatalı")
	}
}

// fakeBackend sitenin bıraktığı kaydı ve Supabase'in oturum/kayıt uçlarını taklit eder.
type fakeBackend struct {
	sealed   atomic.Pointer[string]
	redeems  atomic.Int32
	inserted atomic.Pointer[map[string]string]
}

func (f *fakeBackend) server(t *testing.T, userID string) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /rest/v1/rpc/redeem_agent_link", func(w http.ResponseWriter, r *http.Request) {
		f.redeems.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Errorf("kayıt oturumsuz (anon) alınmalı: %q", r.Header.Get("Authorization"))
		}
		s := f.sealed.Swap(nil) // tek kullanım
		if s == nil {
			w.Write([]byte("null"))
			return
		}
		json.NewEncoder(w).Encode(*s)
	})
	mux.HandleFunc("POST /auth/v1/token", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Query().Get("grant_type") != "refresh_token" || body["refresh_token"] != "yenileme" {
			http.Error(w, `{"error":"invalid_grant"}`, 400)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": "erisim", "refresh_token": "yenileme-2", "expires_in": 3600,
			"user": map[string]string{"id": userID},
		})
	})
	mux.HandleFunc("POST /rest/v1/agents", func(w http.ResponseWriter, r *http.Request) {
		var row map[string]string
		json.NewDecoder(r.Body).Decode(&row)
		f.inserted.Store(&row)
		w.WriteHeader(201)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// Uygulama sitenin şifreli kaydını alır: oturumu ve ayarları kaydeder, bilgisayarı sitenin
// aldığı eşleştirme koduyla aynı kimlikle hesaba ekler.
func TestLinkCompletesFromSite(t *testing.T) {
	a := testApp(t)
	t.Setenv("MCROTA_NO_BROWSER", "1")
	const user = "11111111-2222-4333-8444-555555555555"
	f := &fakeBackend{}
	srv := f.server(t, user)
	oldB, oldP := defaultBackend, defaultPanel
	defaultBackend, defaultPanel = srv.URL, "https://site.example"
	t.Cleanup(func() { defaultBackend, defaultPanel = oldB, oldP })

	linked := make(chan config.Config, 1)
	a.onLinked = func(c config.Config) { linked <- c }
	pl := a.beginLink()

	// Site adresi: kod, eşleştirme kodu ve bilgisayar adı adres parçasında.
	u, err := url.Parse(pl.url)
	if err != nil || u.Host != "site.example" || u.Path != "/bilgisayarim/bagla" || u.RawQuery != "" {
		t.Fatalf("site adresi hatalı: %s", pl.url)
	}
	frag, _ := url.ParseQuery(u.Fragment)
	agentID, key, err := protocol.ParsePairingCode(frag.Get("eslestir"))
	if err != nil || frag.Get("c") != pl.code || agentID != pl.agentID || !bytes.Equal(key, pl.key) || frag.Get("ram") == "" {
		t.Fatalf("adres parçası hatalı: %v %v", frag, err)
	}

	// Site formu gönderir (TypeScript'teki sealLink ile aynı biçim; çapraz test protocol paketinde).
	sealed, err := protocol.SealLink(pl.code, protocol.LinkPayload{
		V: 1, UserID: user, RefreshToken: "yenileme", RAMMB: 3072, DiskMB: 12288, Autostart: true, EULA: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.sealed.Store(&sealed)

	var cfg config.Config
	select {
	case cfg = <-linked:
	case <-time.After(10 * time.Second):
		t.Fatal("bağlantı tamamlanmadı")
	}
	if cfg.AgentID != pl.agentID || !bytes.Equal(cfg.PairingKey, pl.key) || cfg.OwnerID != user ||
		cfg.RAMMB != 3072 || cfg.DiskMB != 12288 || !cfg.Consent || !cfg.EulaAccepted || !cfg.Autostart {
		t.Fatalf("ayarlar hatalı: %+v", cfg)
	}
	if row := f.inserted.Load(); row == nil || (*row)["id"] != pl.agentID {
		t.Fatalf("bilgisayar bu kimlikle kaydedilmedi: %v", row)
	}
	sess, err := config.LoadSession()
	if err != nil || sess.RefreshToken != "yenileme-2" || sess.UserID != user {
		t.Fatalf("oturum kaydedilmedi: %+v %v", sess, err)
	}
	if _, ok := configured(); !ok {
		t.Fatal("bağlandıktan sonra kurulu sayılmadı")
	}
}

// Form doldurulmazsa bekleyiş süre sonunda biter; "Siteyi aç" yeni bir kodla yeniden başlar.
func TestLinkExpires(t *testing.T) {
	a := testApp(t)
	t.Setenv("MCROTA_NO_BROWSER", "1")
	f := &fakeBackend{}
	srv := f.server(t, "x")
	oldB, oldW := defaultBackend, linkWait
	defaultBackend, linkWait = srv.URL, 100*time.Millisecond
	t.Cleanup(func() { defaultBackend, linkWait = oldB, oldW })

	pl := a.beginLink()
	deadline := time.Now().Add(5 * time.Second)
	for !pl.expired.Load() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !pl.expired.Load() {
		t.Fatal("bekleyiş bitmedi")
	}
	if text, _ := a.statusText(); text != "Bağlı değil: Siteyi aç ile bağla" {
		t.Fatalf("durum: %q", text)
	}
	a.openSite()
	a.mu.Lock()
	next := a.link
	a.mu.Unlock()
	if next == nil || next == pl || next.code == pl.code {
		t.Fatal("Siteyi aç yeni bir kod üretmedi")
	}
	next.expired.Store(true)
}
