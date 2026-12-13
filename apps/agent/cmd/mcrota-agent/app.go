package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"fyne.io/systray"
	"github.com/google/uuid"

	"mcrota/agent/internal/agent"
	"mcrota/agent/internal/config"
	"mcrota/agent/internal/protocol"
	"mcrota/agent/internal/supa"
)

// Derlemede -ldflags "-X main.defaultBackend=... -X main.defaultAnonKey=... -X main.defaultPanel=..." ile verilir.
var (
	defaultBackend = "http://127.0.0.1:54321"
	defaultAnonKey = ""
	defaultPanel   = "http://localhost:3000"
)

// LocalAddr yalnızca "aynı anda tek MC Rota" kilidi: bu portta sayfa yoktur, her istek 404 alır.
// (MCROTA_LOCAL_PORT ile değiştirilebilir; aynı makinede iki ajan testi için.)
var LocalAddr = "127.0.0.1:" + envOr("MCROTA_LOCAL_PORT", "47615")

// linkWait sitedeki "Bu bilgisayarı bağla" formunun doldurulması için beklenen en uzun süre.
var linkWait = 10 * time.Minute

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// app çift tıklamayla açılan, terminal gerektirmeyen mod. Kurulum, ayarlar ve kapatma sitede
// yapılır; uygulama menü çubuğunda (Windows/Linux'ta tepside) çalışır.
type app struct {
	logFile io.Writer

	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
	lastErr string
	ag      *agent.Agent
	link    *pendingLink // kurulmamış bilgisayarın sitede bağlanmayı bekleyen kaydı

	// onLinked bağlantı tamamlanınca ajanı başlatır (testlerde değiştirilir).
	onLinked func(config.Config)

	quit     chan struct{} // kapanma isteği (menü, site, sinyal)
	quitOnce sync.Once
	shutOnce sync.Once
	closing  atomic.Bool
}

// pendingLink sitede "Bu bilgisayarı bağla" ile tamamlanacak kurulum. Kod, kimlik ve
// eşleştirme anahtarı burada üretilir ve yalnızca sitenin adres parçasında (#) taşınır.
type pendingLink struct {
	code    string
	agentID string
	key     []byte
	url     string
	expired atomic.Bool
}

// shutdownLimit kapanırken sunucuyu kaydetmeye ve dünyayı yayınlamaya ayrılan en uzun süre.
const shutdownLimit = 2 * time.Minute

func runApp() error {
	l, err := net.Listen("tcp", LocalAddr)
	if err != nil {
		// Uygulama zaten açık: yalnızca siteyi aç.
		if cfg, ok := configured(); ok {
			openBrowser(pairedSiteURL(cfg))
		} else {
			openBrowser(panelURL() + "/bilgisayarim")
		}
		return nil
	}
	if err := os.MkdirAll(config.Dir(), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(config.Dir(), "mcrota.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	a := &app{logFile: io.MultiWriter(f, os.Stdout), quit: make(chan struct{})}
	a.onLinked = a.startAgent
	srv := &http.Server{Handler: http.NotFoundHandler(), ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(l)

	if cfg, ok := configured(); ok {
		a.startAgent(cfg)
	} else {
		a.beginLink()
	}
	// Elle açılınca site açılır: kuruluysa bu tarayıcı bilgisayarla eşlenir, değilse
	// "Bu bilgisayarı bağla" sayfası gelir. Uygulama sonra menü çubuğunda çalışır.
	a.openSite()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		select {
		case v := <-sig:
			a.requestQuit("sistem sinyali (" + v.String() + ")")
		case <-a.quit:
		}
		// Olay döngüsü çalışırken kaydet: simge "Kaydediliyor" gösterir, uygulama donmuş görünmez.
		a.shutdown()
		if trayEnabled() {
			systray.Quit()
		}
	}()
	if trayEnabled() {
		a.runTray()
	} else {
		<-a.quit
	}
	a.shutdown()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(ctx)
}

// requestQuit uygulamayı kapatmayı ister; kaç kez çağrılırsa çağrılsın bir kez etkili olur.
// Nedeni günlüğe yazılır (beklenmedik kapanmaları ayırt etmek için).
func (a *app) requestQuit(why string) {
	a.quitOnce.Do(func() {
		fmt.Fprintln(a.logFile, "Kapanma isteği:", why)
		close(a.quit)
	})
}

// shutdown çalışan sunucuyu kaydedip durdurur ve ajanı kapatır (bir kez, en çok shutdownLimit).
func (a *app) shutdown() {
	a.shutOnce.Do(func() {
		a.closing.Store(true)
		fmt.Fprintln(a.logFile, "Uygulama kapanıyor…")
		done := make(chan struct{})
		go func() {
			a.stopAgent()
			close(done)
		}()
		select {
		case <-done:
			fmt.Fprintln(a.logFile, "Uygulama kapandı.")
		case <-time.After(shutdownLimit):
			fmt.Fprintln(a.logFile, "Kapanma süre sınırını aştı; açık kalan süreçler uygulama yeniden açılınca kapatılır.")
		}
	})
	a.requestQuit("kapanış")
}

// configured bilgisayar hesaba bağlıysa kayıtlı ayarları döndürür.
func configured() (config.Config, bool) {
	cfg, err := config.Load()
	if err != nil || cfg.AgentID == "" || len(cfg.PairingKey) != 32 {
		return cfg, false
	}
	if _, err := config.LoadSession(); err != nil {
		return cfg, false
	}
	return cfg, true
}

func (a *app) configured() (config.Config, bool) { return configured() }

func (a *app) startAgent(cfg config.Config) {
	if a.closing.Load() {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a.cancel, a.done, a.lastErr = cancel, done, ""
	go func() {
		defer close(done)
		err := runAgent(ctx, cfg, a.logFile, nil, func(ag *agent.Agent) {
			ag.OnQuit = func() { a.requestQuit("siteden MC Rota'yı kapat") }
			a.mu.Lock()
			a.ag = ag
			a.mu.Unlock()
		})
		if err != nil && ctx.Err() == nil {
			fmt.Fprintln(a.logFile, "Hata:", err)
			a.mu.Lock()
			a.lastErr = err.Error()
			a.mu.Unlock()
		}
	}()
}

func (a *app) stopAgent() {
	a.mu.Lock()
	cancel, done := a.cancel, a.done
	a.cancel, a.done, a.ag = nil, nil, nil
	a.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (a *app) running() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.done == nil {
		return false
	}
	select {
	case <-a.done:
		return false
	default:
		return true
	}
}

// panelURL sitenin adresi. Uygulamanın derlendiği adres esas alınır; yalnızca derlemede
// adres yoksa kayıtlı ayara bakılır (eski kurulumdan kalan adres yeni sürümü ezmesin).
func panelURL() string {
	if defaultPanel != "" {
		return defaultPanel
	}
	if cfg, err := config.Load(); err == nil && cfg.PanelURL != "" {
		return cfg.PanelURL
	}
	return "http://localhost:3000"
}

// pairedSiteURL siteyi bu bilgisayarın eşleştirme koduyla açar: tarayıcı kendiliğinden eşlenir.
// Kod adres parçasında (#) gider: sunucuya ve günlüklere yazılmaz.
func pairedSiteURL(cfg config.Config) string {
	return panelURL() + "/bilgisayarim#eslestir=" + url.QueryEscape(protocol.PairingCode(cfg.AgentID, cfg.PairingKey))
}

// openSite siteyi açar: bağlıysa eşleşmiş olarak, değilse "Bu bilgisayarı bağla" sayfasıyla.
func (a *app) openSite() {
	if cfg, ok := configured(); ok {
		openBrowser(pairedSiteURL(cfg))
		return
	}
	a.mu.Lock()
	pl := a.link
	a.mu.Unlock()
	if pl == nil || pl.expired.Load() {
		pl = a.beginLink()
	}
	openBrowser(pl.url)
}

// --- Sitede bağlama --------------------------------------------------------------

// beginLink yeni bir bağlantı kodu üretir ve sitenin formu doldurmasını beklemeye başlar.
func (a *app) beginLink() *pendingLink {
	cfg, err := config.Load()
	if err != nil {
		cfg = config.Default()
	}
	pl := &pendingLink{code: protocol.NewLinkCode(), agentID: uuid.NewString(), key: protocol.NewKey()}
	q := url.Values{
		"c":        {pl.code},
		"eslestir": {protocol.PairingCode(pl.agentID, pl.key)},
		"ad":       {cfg.Name},
		"ram":      {strconv.Itoa(config.TotalRAMMB())},
	}
	pl.url = panelURL() + "/bilgisayarim/bagla#" + q.Encode()
	a.mu.Lock()
	if a.link != nil {
		a.link.expired.Store(true) // eski bekleyiş durur
	}
	a.link = pl
	a.mu.Unlock()
	fmt.Fprintln(a.logFile, "Bu bilgisayar henüz bağlı değil; sitede \"Bu bilgisayarı bağla\" bekleniyor.")
	go a.waitLink(pl, supa.New(defaultBackend, defaultAnonKey), time.Now().Add(linkWait))
	return pl
}

// waitLink sitenin bıraktığı şifreli kaydı (kodun özetiyle) bulana ya da süre dolana kadar yoklar.
func (a *app) waitLink(pl *pendingLink, db *supa.Client, deadline time.Time) {
	hash := protocol.LinkCodeHash(pl.code)
	var lastLog time.Time
	for !pl.expired.Load() && !a.closing.Load() {
		if time.Now().After(deadline) {
			pl.expired.Store(true)
			fmt.Fprintln(a.logFile, "Bağlantı süresi doldu; menüden \"Siteyi aç\" ile yeniden dene.")
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		var sealed *string
		err := db.AnonRPC(ctx, "redeem_agent_link", map[string]string{"p_code_hash": hash}, &sealed)
		cancel()
		switch {
		case err != nil:
			if time.Since(lastLog) > time.Minute {
				fmt.Fprintln(a.logFile, "Siteye ulaşılamıyor, yeniden denenecek:", err)
				lastLog = time.Now()
			}
		case sealed != nil:
			if err := a.completeLink(pl, *sealed); err != nil {
				fmt.Fprintln(a.logFile, "Bağlantı tamamlanamadı:", err)
				a.mu.Lock()
				a.lastErr = "bağlantı tamamlanamadı: " + err.Error()
				a.mu.Unlock()
				// Kayıt tek kullanımlıktı: yeni kodla yeniden dene.
				pl.expired.Store(true)
				a.openSite()
			}
			return
		}
		time.Sleep(2 * time.Second)
	}
}

// completeLink sitenin hazırladığı oturumu ve ayarları kaydeder, bilgisayarı hesaba ekler.
func (a *app) completeLink(pl *pendingLink, sealed string) error {
	p, err := protocol.OpenLink(pl.code, sealed)
	if err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		cfg = config.Default()
	}
	cfg.BackendURL, cfg.AnonKey, cfg.PanelURL = defaultBackend, defaultAnonKey, defaultPanel
	cfg.AgentID, cfg.PairingKey, cfg.OwnerID = pl.agentID, pl.key, ""
	cfg.RAMMB, cfg.DiskMB = p.RAMMB, p.DiskMB
	cfg.Consent, cfg.EulaAccepted, cfg.Autostart = true, p.EULA, p.Autostart
	if !cfg.EulaAccepted {
		return fmt.Errorf("EULA onayı yok")
	}
	if err := cfg.Validate(config.TotalRAMMB()); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := client(cfg) // yenilenen oturum session.json'a yazılır
	if err := db.Resume(ctx, p.RefreshToken); err != nil {
		return fmt.Errorf("oturum açılamadı: %w", err)
	}
	if db.UserID() != p.UserID {
		return fmt.Errorf("oturum başka bir hesaba ait")
	}
	if err := agent.RegisterLinked(ctx, db, &cfg); err != nil {
		return fmt.Errorf("bilgisayar kaydedilemedi: %w", err)
	}
	a.mu.Lock()
	a.link = nil
	a.mu.Unlock()
	fmt.Fprintf(a.logFile, "Bu bilgisayar hesaba bağlandı (bellek %d MB, disk %d MB).\n", cfg.RAMMB, cfg.DiskMB)
	a.onLinked(cfg)
	return nil
}

func openBrowser(u string) {
	if os.Getenv("MCROTA_NO_BROWSER") != "" {
		// Testler adresi buradan okur.
		fmt.Println("Tarayıcıda açılacak adres:", u)
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "Tarayıcı açılamadı, şu adresi aç:", u)
	}
}
