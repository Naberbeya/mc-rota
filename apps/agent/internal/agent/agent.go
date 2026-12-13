// Package agent yerel ajanın çalışma döngüsüdür: backend'e dışarıya doğru bağlanır,
// web panelinden gelen imzalı komutları doğrular, lease alıp sunucuyu çalıştırır,
// dünya sürümlerini yayınlar ve grup üyelerinin ajanlarıyla P2P eşitler.
package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mcrota/agent/internal/config"
	"mcrota/agent/internal/p2p"
	"mcrota/agent/internal/protocol"
	"mcrota/agent/internal/store"
	"mcrota/agent/internal/supa"
)

const (
	// OnlineWindow bir ajanın çevrimiçi sayıldığı son görülme süresi (web paneliyle aynı).
	OnlineWindow = 60 * time.Second
	agentBeat    = 20 * time.Second
	syncEvery    = 30 * time.Second
)

type Agent struct {
	cfg   config.Config
	db    *supa.Client
	store store.Store
	cache string
	node  *p2p.Node
	out   io.Writer
	outMu sync.Mutex

	mu       sync.Mutex
	host     *session
	fetching map[string]chan struct{}
	seen     map[string]bool
	nonces   *nonceStore
	syncing  atomic.Bool

	// OnQuit verilirse siteden gelen "MC Rota'yı kapat" komutu onu çağırır (uygulama
	// modu: menü simgesiyle birlikte her şey kapanır). Verilmezse Run döner.
	OnQuit   func()
	quitReq  chan struct{}
	totalRAM int // bilgisayarın toplam belleği (MB); sitedeki kaydırıcının üst sınırı
	quitOnce sync.Once

	ctx context.Context
}

func New(cfg config.Config, db *supa.Client, out io.Writer) *Agent {
	a := &Agent{
		cfg:      cfg,
		db:       db,
		store:    store.Store{Root: config.Dir()},
		cache:    config.CacheDir(),
		out:      out,
		fetching: map[string]chan struct{}{},
		seen:     map[string]bool{},
		nonces:   loadNonces(filepath.Join(config.Dir(), "nonces.json")),
		quitReq:  make(chan struct{}),
		totalRAM: config.TotalRAMMB(),
	}
	a.node = p2p.NewNode(cfg.AgentID, cfg.STUN, a.sendSignal, a.provide, a.Logf)
	return a
}

// HostState bu bilgisayarda host edilen sunucunun durumu ("" yoksa; "starting",
// "running", "stopping") ve bağlanma adresi. Menü çubuğu simgesi için.
func (a *Agent) HostState() (state, address string) {
	a.mu.Lock()
	s := a.host
	a.mu.Unlock()
	if s == nil {
		return "", ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.address
}

// Logf ajan günlüğünü terminale yazar.
func (a *Agent) Logf(format string, args ...any) {
	a.outMu.Lock()
	defer a.outMu.Unlock()
	fmt.Fprintf(a.out, "%s %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
}

// RegisterLinked sitede "Bu bilgisayarı bağla" ile bağlanan bilgisayarı kaydeder. Kimlik ve
// eşleştirme anahtarı uygulamada önceden üretilmiştir (site eşleştirme kodunu adres
// parçasından aldı); bu yüzden kayıt bu kimlikle açılır.
func RegisterLinked(ctx context.Context, db *supa.Client, cfg *config.Config) error {
	if cfg.AgentID == "" || len(cfg.PairingKey) != 32 {
		return fmt.Errorf("bağlantı kimliği eksik")
	}
	err := db.Insert(ctx, "agents", map[string]string{
		"id":       cfg.AgentID,
		"name":     cfg.Name,
		"platform": runtime.GOOS + "/" + runtime.GOARCH,
	}, nil)
	if err != nil {
		return err
	}
	cfg.OwnerID = db.UserID()
	return cfg.Save()
}

// Register ajanı giriş yapan kullanıcı adına backend'e kaydeder ve eşleştirme anahtarını üretir.
// Ajan zaten bu kullanıcıya kayıtlıysa bir şey yapmaz.
func Register(ctx context.Context, db *supa.Client, cfg *config.Config) error {
	if cfg.AgentID != "" && cfg.OwnerID == db.UserID() && len(cfg.PairingKey) == 32 {
		return nil
	}
	var rows []struct {
		ID string `json:"id"`
	}
	err := db.Insert(ctx, "agents", map[string]string{
		"name":     cfg.Name,
		"platform": runtime.GOOS + "/" + runtime.GOARCH,
	}, &rows)
	if err != nil {
		return err
	}
	if len(rows) != 1 {
		return fmt.Errorf("ajan kaydı oluşturulamadı")
	}
	cfg.AgentID, cfg.OwnerID, cfg.PairingKey = rows[0].ID, db.UserID(), protocol.NewKey()
	return cfg.Save()
}

// Run bağlam kapanana kadar çalışır. console verilirse satırları çalışan sunucunun
// konsoluna iletilir (yalnızca bu bilgisayarın terminali; uzaktan komut değildir).
func (a *Agent) Run(ctx context.Context, console io.Reader) error {
	a.ctx = ctx
	a.killStale()
	if err := a.heartbeat(ctx); err != nil {
		return fmt.Errorf("backend'e bağlanılamadı: %w", err)
	}
	rt := a.db.Realtime("agent-"+a.cfg.AgentID, []supa.Sub{
		{Event: "INSERT", Schema: "public", Table: "agent_commands", Filter: "agent_id=eq." + a.cfg.AgentID},
		{Event: "INSERT", Schema: "public", Table: "p2p_signals", Filter: "to_agent=eq." + a.cfg.AgentID},
		{Event: "INSERT", Schema: "public", Table: "world_versions"},
	})
	rt.Logf = a.Logf
	rt.OnChange = a.onChange
	rt.OnJoin = func() {
		a.Logf("Backend'e bağlanıldı, komutlar dinleniyor")
		a.pendingCommands(ctx)
		a.syncAll(ctx)
	}
	a.db.SetOnToken(rt.SetToken)
	go rt.Run(ctx)
	go every(ctx, agentBeat, func() {
		if err := a.heartbeat(ctx); err != nil && ctx.Err() == nil {
			a.Logf("Durum bildirilemedi: %v", err)
		}
	})
	go every(ctx, syncEvery, func() { a.syncAll(ctx) })
	if console != nil {
		go a.readConsole(console)
	}
	a.Logf("Ajan çalışıyor: %s (RAM %d MB, disk kotası %d MB)", a.cfg.Name, a.cfg.RAMMB, a.cfg.DiskMB)

	select {
	case <-ctx.Done():
	case <-a.quitReq:
	}
	a.mu.Lock()
	s := a.host
	a.mu.Unlock()
	if s != nil {
		a.Logf("Ajan kapanıyor; çalışan sunucu kaydedilip durduruluyor")
		s.cancel()
		s.requestStop("ajan kapatıldı")
		select {
		case <-s.done:
		case <-time.After(5 * time.Minute):
		}
	}
	octx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.db.RPC(octx, "agent_offline", map[string]any{"p_agent": a.cfg.AgentID}, nil); err != nil {
		a.Logf("Çevrimdışı durumu bildirilemedi: %v", err)
	}
	a.Logf("Ajan kapandı")
	return nil
}

func every(ctx context.Context, d time.Duration, f func()) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			f()
		}
	}
}

func (a *Agent) heartbeat(ctx context.Context) error {
	a.mu.Lock()
	ram, disk := a.cfg.RAMMB, a.cfg.DiskMB
	a.mu.Unlock()
	return a.db.RPC(ctx, "agent_heartbeat", map[string]any{
		"p_agent": a.cfg.AgentID, "p_ram_mb": ram, "p_disk_mb": disk, "p_total_ram_mb": a.totalRAM,
	}, nil)
}

func (a *Agent) onChange(ch supa.Change) {
	switch ch.Table {
	case "agent_commands":
		var c protocol.Command
		if json.Unmarshal(ch.Record, &c) == nil {
			go a.handleCommand(c)
		}
	case "p2p_signals":
		var s p2p.Signal
		if json.Unmarshal(ch.Record, &s) == nil {
			a.node.HandleSignal(s)
		}
	case "world_versions":
		go a.syncAll(a.ctx)
	}
}

func (a *Agent) readConsole(r io.Reader) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		a.mu.Lock()
		s := a.host
		a.mu.Unlock()
		if s == nil || !s.isRunning() {
			a.Logf("Çalışan sunucu yok; konsol satırı yok sayıldı")
			continue
		}
		if err := s.srv.Console(line); err != nil {
			a.Logf("Konsola yazılamadı: %v", err)
		}
	}
}

// --- Komutlar -------------------------------------------------------------------

// pendingCommands ajan çevrimdışıyken gelmiş komutları işler (süresi geçenler reddedilir).
func (a *Agent) pendingCommands(ctx context.Context) {
	var rows []protocol.Command
	q := "select=*&status=eq.pending&order=created_at&agent_id=eq." + a.cfg.AgentID
	if err := a.db.Select(ctx, "agent_commands", q, &rows); err != nil {
		a.Logf("Bekleyen komutlar okunamadı: %v", err)
		return
	}
	for _, c := range rows {
		go a.handleCommand(c)
	}
}

func (a *Agent) handleCommand(c protocol.Command) {
	a.mu.Lock()
	if c.Status != "pending" || a.seen[c.ID] {
		a.mu.Unlock()
		return
	}
	a.seen[c.ID] = true
	a.mu.Unlock()

	reject := func(msg string) {
		a.Logf("Komut reddedildi (%s %s): %s", c.Kind, short(c.ID), msg)
		a.setCommand(c.ID, "rejected", msg)
	}
	if err := protocol.Verify(a.cfg.PairingKey, a.cfg.AgentID, c, time.Now()); err != nil {
		reject(err.Error())
		return
	}
	fresh, err := a.nonces.add(c.Nonce, c.IssuedAtMs)
	if err != nil {
		a.Logf("Uyarı: kullanılmış komut kaydı diske yazılamadı (yeniden başlatmada tekrar koruması zayıflar): %v", err)
	}
	if !fresh {
		reject("komut daha önce kullanılmış")
		return
	}
	if !protocol.AgentLevel(c.Kind) && (!a.cfg.Consent || !a.cfg.EulaAccepted) {
		reject("bu bilgisayarda sunucu çalıştırma izni ya da EULA onayı yok")
		return
	}
	if protocol.AgentLevel(c.Kind) {
		a.Logf("Komut alındı: %s", c.Kind)
	} else {
		a.Logf("Komut alındı: %s (grup %s)", c.Kind, short(c.GroupID))
	}
	a.setCommand(c.ID, "accepted", "")
	var status, result string
	switch c.Kind {
	case "start":
		status, result = a.start(c)
	case "stop":
		status, result = a.stop(c)
	case "console":
		status, result = a.console(c)
	case "settings":
		status, result = a.settings(c)
	case "quit":
		status, result = "done", "MC Rota kapatılıyor"
	}
	a.Logf("Komut sonucu (%s): %s %s", c.Kind, status, result)
	a.setCommand(c.ID, status, result)
	if c.Kind == "quit" {
		a.requestQuit()
	}
}

// requestQuit siteden gelen kapatma isteğini uygular (bir kez).
func (a *Agent) requestQuit() {
	a.quitOnce.Do(func() {
		if a.OnQuit != nil {
			go a.OnQuit()
			return
		}
		close(a.quitReq)
	})
}

// settings siteden gelen yeni bellek/disk sınırlarını doğrular ve kaydeder.
// Çalışan sunucunun sınırı değiştirilmez: önce durdurulması gerekir.
func (a *Agent) settings(c protocol.Command) (string, string) {
	q, err := url.ParseQuery(c.Arg)
	if err != nil {
		return "rejected", "ayarlar okunamadı"
	}
	ram, err1 := strconv.Atoi(q.Get("ram"))
	disk, err2 := strconv.Atoi(q.Get("disk"))
	if err1 != nil || err2 != nil {
		return "rejected", "ayarlar okunamadı"
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.host != nil {
		return "rejected", "sunucu açıkken sınırlar değiştirilemez; önce Durdur"
	}
	cfg := a.cfg
	cfg.RAMMB, cfg.DiskMB = ram, disk
	if err := cfg.Validate(a.totalRAM); err != nil {
		return "rejected", err.Error()
	}
	if err := cfg.Save(); err != nil {
		return "failed", "ayarlar kaydedilemedi: " + err.Error()
	}
	a.cfg = cfg
	go func() {
		if err := a.heartbeat(a.ctx); err != nil {
			a.Logf("Durum bildirilemedi: %v", err)
		}
	}()
	return "done", fmt.Sprintf("bellek %d MB, disk %d MB", ram, disk)
}

func (a *Agent) setCommand(id, status, result string) {
	if r := []rune(result); len(r) > 300 {
		result = string(r[:297]) + "..."
	}
	patch := map[string]any{"status": status, "updated_at": time.Now().UTC().Format(time.RFC3339Nano)}
	if result != "" {
		patch["result"] = result
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := a.db.Update(ctx, "agent_commands", "id=eq."+url.QueryEscape(id), patch); err != nil {
		a.Logf("Komut durumu yazılamadı: %v", err)
	}
}

func (a *Agent) start(c protocol.Command) (string, string) {
	a.mu.Lock()
	if a.host != nil {
		a.mu.Unlock()
		return "rejected", "bu bilgisayarda zaten bir sunucu çalışıyor"
	}
	s := newSession(a, c.GroupID)
	a.host = s
	a.mu.Unlock()

	res, err := s.begin(c.AllowOld)
	if err != nil {
		s.abort()
		a.mu.Lock()
		a.host = nil
		a.mu.Unlock()
		close(s.done)
		var rej *rejection
		if errors.As(err, &rej) {
			return "rejected", rej.msg
		}
		return "failed", err.Error()
	}
	go s.supervise()
	return "done", res
}

func (a *Agent) stop(c protocol.Command) (string, string) {
	a.mu.Lock()
	s := a.host
	a.mu.Unlock()
	if s == nil || s.group != c.GroupID {
		return "rejected", "bu bilgisayarda bu grubun sunucusu çalışmıyor"
	}
	if !s.isRunning() {
		s.cancel()
		<-s.done
		return "done", "başlatma iptal edildi"
	}
	s.requestStop("panelden durduruldu")
	<-s.done
	return s.outcome()
}

// console tek satırlık Minecraft komutunu çalışan sunucunun konsoluna yazar.
// "stop" gibi sunucuyu kapatan komutlar reddedilir: kapatma dünyayı yayınlayan
// Durdur düğmesiyle yapılmalıdır.
func (a *Agent) console(c protocol.Command) (string, string) {
	a.mu.Lock()
	s := a.host
	a.mu.Unlock()
	if s == nil || s.group != c.GroupID || !s.isRunning() {
		return "rejected", "sunucu bu bilgisayarda çalışmıyor"
	}
	cmd := strings.TrimPrefix(strings.TrimSpace(c.Arg), "/")
	if name := strings.ToLower(strings.Fields(cmd + " ")[0]); name == "stop" || name == "end" {
		return "rejected", "sunucuyu kapatmak için Durdur düğmesini kullan"
	}
	s.emit("> " + cmd)
	if err := s.srv.Console(cmd); err != nil {
		return "failed", err.Error()
	}
	return "done", ""
}

// rejection kurallar gereği reddedilen başlatma (hata değil).
type rejection struct{ msg string }

func (r *rejection) Error() string { return r.msg }

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// --- Tekrar oynatma koruması ------------------------------------------------------

// nonceStore kullanılmış komut nonce'larını diske yazar; aynı imzalı komut ikinci kez çalışmaz.
type nonceStore struct {
	mu   sync.Mutex
	path string
	m    map[string]int64
}

func loadNonces(path string) *nonceStore {
	n := &nonceStore{path: path, m: map[string]int64{}}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &n.m)
	}
	return n
}

// add nonce yeni ise kaydeder ve true döner. Hata yalnızca diske yazmayla ilgilidir;
// bellekteki koruma yine geçerlidir.
func (n *nonceStore) add(nonce string, issuedAtMs int64) (bool, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, ok := n.m[nonce]; ok {
		return false, nil
	}
	cutoff := time.Now().Add(-3 * protocol.MaxSkew).UnixMilli()
	for k, v := range n.m {
		if v < cutoff {
			delete(n.m, k)
		}
	}
	n.m[nonce] = issuedAtMs
	raw, err := json.Marshal(n.m)
	if err == nil {
		tmp := n.path + ".tmp"
		if err = os.WriteFile(tmp, raw, 0o600); err == nil {
			err = os.Rename(tmp, n.path)
		}
	}
	return true, err
}
