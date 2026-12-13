package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"mcrota/agent/internal/archive"
	"mcrota/agent/internal/java"
	"mcrota/agent/internal/mcserver"
	"mcrota/agent/internal/store"
	"mcrota/agent/internal/supa"
	"mcrota/agent/internal/tunnel"
)

const (
	leaseBeat  = 15 * time.Second
	leaseGrace = 40 * time.Second // lease 45 sn'de dolar; bundan uzun süre yenilenemezse sunucu durdurulur
	readyLimit = 10 * time.Minute
)

// session bu bilgisayarda bir grubun sunucusunu host etme oturumu.
type session struct {
	a      *Agent
	group  string
	ctx    context.Context
	cancel context.CancelFunc

	lease string
	base  int
	srv   *mcserver.Server
	tun   *tunnel.Tunnel
	port  int

	mu         sync.Mutex
	state      string
	address    string
	logsClosed bool
	status     string
	result     string

	logs        chan string
	logsFlushed chan struct{}
	stopReq     chan string
	beatNow     chan struct{}
	leaseLost   chan struct{}
	lostOnce    sync.Once
	releaseOnce sync.Once
	released    chan struct{}
	done        chan struct{}
}

func newSession(a *Agent, group string) *session {
	ctx, cancel := context.WithCancel(context.Background())
	return &session{
		a: a, group: group, ctx: ctx, cancel: cancel, state: "starting",
		logs:        make(chan string, 2048),
		logsFlushed: make(chan struct{}),
		stopReq:     make(chan string, 1),
		beatNow:     make(chan struct{}, 1),
		leaseLost:   make(chan struct{}),
		released:    make(chan struct{}),
		done:        make(chan struct{}),
	}
}

func (s *session) isRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == "running"
}

func (s *session) setState(state, address string) {
	s.mu.Lock()
	s.state, s.address = state, address
	s.mu.Unlock()
	select {
	case s.beatNow <- struct{}{}:
	default:
	}
}

func (s *session) requestStop(reason string) {
	select {
	case s.stopReq <- reason:
	default:
	}
}

func (s *session) outcome() (string, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status, s.result
}

func (s *session) finish(status, result string) {
	s.mu.Lock()
	s.status, s.result = status, result
	s.mu.Unlock()
}

// emit satırı hem terminale hem de panelin canlı loguna gönderir.
func (s *session) emit(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.logsClosed {
		return
	}
	select {
	case s.logs <- line:
	default:
	}
}

func (s *session) note(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	s.a.Logf("%s", msg)
	s.emit("[MC Rota] " + msg)
}

// begin lease alır, dünyayı hazırlar ve sunucuyu açar. Döndüğünde sunucu çalışıyordur.
func (s *session) begin(allowOld bool) (string, error) {
	a, ctx := s.a, s.ctx
	prof, err := a.profile(ctx, s.group)
	if err != nil {
		return "", fmt.Errorf("sunucu profili okunamadı: %w", err)
	}
	p, err := a.plan(ctx, s.group, allowOld)
	if err != nil {
		return "", err
	}
	if ev, err := mcserver.CheckQuota(a.store.GroupDir(s.group), a.quotaBytes()); err == nil && ev.Exceeded {
		return "", &rejection{fmt.Sprintf("disk kotası dolu (%d MB / %d MB)", ev.UsedBytes>>20, a.cfg.DiskMB)}
	}

	var lease struct {
		LeaseID string `json:"lease_id"`
	}
	err = a.db.RPC(ctx, "acquire_lease", map[string]any{
		"p_group": s.group, "p_agent": a.cfg.AgentID, "p_base_version": p.base, "p_allow_old": allowOld,
	}, &lease)
	switch {
	case supa.Is(err, "lease_held"):
		return "", &rejection{"grupta şu an başka biri host" + a.currentHost(ctx, s.group)}
	case supa.Is(err, "stale_version"):
		return "", &rejection{"en güncel dünya sürümü bu bilgisayarda değil"}
	case supa.Is(err, "forbidden"):
		return "", &rejection{"bu grupta sunucu açma yetkin yok"}
	case err != nil:
		return "", fmt.Errorf("lease alınamadı: %w", err)
	}
	s.lease, s.base = lease.LeaseID, p.base
	go s.heartbeatLoop()
	go s.shipLogs()
	s.note("Lease alındı; dünya sürümü %d ile başlatılıyor", p.base)

	if p.ver != nil && !a.store.Has(s.group, p.base) {
		if err := a.obtain(ctx, s.group, *p.ver); err != nil {
			return "", fmt.Errorf("dünya indirilemedi: %w", err)
		}
	}
	if err := a.prepareWorld(s.group, p); err != nil {
		return "", err
	}

	javaBin, err := java.Ensure(ctx, a.cache, java.FeatureFor(prof.MCVersion), s.note)
	if err != nil {
		return "", fmt.Errorf("Java hazırlanamadı: %w", err)
	}
	dir := a.store.ServerDir(s.group)
	inst, err := mcserver.Ensure(ctx, dir, a.cache, javaBin, prof, s.note)
	if err != nil {
		return "", fmt.Errorf("sunucu kurulamadı: %w", err)
	}
	if prof.LoaderVersion == nil && inst.LoaderVersion != "" {
		if err := a.db.RPC(ctx, "pin_loader_version", map[string]any{"p_lease": s.lease, "p_version": inst.LoaderVersion}, nil); err != nil {
			s.note("Loader sürümü profile yazılamadı: %v", err)
		}
	}
	if err := mcserver.SyncMods(ctx, dir, filepath.Join(a.cache, "mods"), prof, isAllowedModURL, s.note); err != nil {
		return "", fmt.Errorf("modlar hazırlanamadı: %w", err)
	}
	if err := mcserver.WriteEula(dir, time.Now()); err != nil {
		return "", err
	}
	if s.port, err = a.pickPort(); err != nil {
		return "", err
	}
	if err := mcserver.WriteProperties(dir, mcserver.ServerProperties(prof, s.port)); err != nil {
		return "", err
	}
	if err := a.store.SetMarker(s.group, store.Marker{Version: s.base, Clean: false}); err != nil {
		return "", err
	}
	s.srv, err = mcserver.Start(dir, javaBin, inst, a.cfg.RAMMB, s.onLine)
	if err != nil {
		return "", fmt.Errorf("sunucu başlatılamadı: %w", err)
	}
	a.writePid(dir, serverPidFile, s.srv.Pid())
	select {
	case <-s.srv.Ready():
	case <-s.srv.Exited():
		return "", fmt.Errorf("sunucu açılırken kapandı (%v); ayrıntı için canlı loga bak", s.srv.ExitErr())
	case <-s.leaseLost:
		return "", errors.New("lease kaybedildi")
	case <-ctx.Done():
		return "", errors.New("başlatma iptal edildi")
	case <-time.After(readyLimit):
		return "", errors.New("sunucu 10 dakikada açılmadı")
	}

	addr := lanAddr(s.port)
	if a.cfg.TunnelServer != "" {
		if t, err := s.openTunnel(); err != nil {
			s.note("Tünel açılamadı, şimdilik yalnızca yerel ağ adresi geçerli; dakikada bir yeniden denenecek: %v", err)
		} else {
			s.tun, addr = t, t.Address
		}
	}
	s.setState("running", addr)
	s.note("Sunucu çalışıyor. Bağlanma adresi: %s", addr)
	return "sunucu çalışıyor: " + addr, nil
}

// openTunnel tüneli açar; ücretsiz tünel sunucusu ara sıra reddettiği için birkaç kez dener.
func (s *session) openTunnel() (*tunnel.Tunnel, error) {
	ctx, cancel := context.WithTimeout(s.ctx, 2*time.Minute)
	defer cancel()
	bin, err := tunnel.Ensure(ctx, s.a.cache)
	if err != nil {
		return nil, err
	}
	for attempt := 1; ; attempt++ {
		t, err := tunnel.Open(ctx, bin, s.a.cfg.TunnelServer, s.port, s.a.Logf)
		if err == nil {
			s.a.writePid(s.a.store.ServerDir(s.group), tunnelPidFile, t.Pid())
			return t, nil
		}
		if attempt == 4 || ctx.Err() != nil {
			return nil, err
		}
		s.a.Logf("Tünel denemesi %d başarısız: %v", attempt, err)
		select {
		case <-time.After(time.Duration(attempt) * 3 * time.Second):
		case <-ctx.Done():
			return nil, err
		}
	}
}

func (s *session) onLine(line string) {
	s.a.Logf("[mc] %s", line)
	s.emit(line)
}

// supervise sunucu çalışırken durdurma isteğini, çökmeyi, lease kaybını, kota aşımını
// ve tünel kopmasını izler.
func (s *session) supervise() {
	a := s.a
	defer func() {
		a.mu.Lock()
		a.host = nil
		a.mu.Unlock()
		close(s.done)
	}()
	quota := make(chan struct{}, 1)
	qctx, qcancel := context.WithCancel(s.ctx)
	defer qcancel()
	go mcserver.WatchQuota(qctx, a.store.GroupDir(s.group), a.quotaBytes(), 10*time.Second, func(e mcserver.QuotaEvent) {
		if e.Exceeded {
			s.note("Disk kotası doldu (%d MB / %d MB); sunucu kaydedilip durduruluyor", e.UsedBytes>>20, a.cfg.DiskMB)
			quota <- struct{}{}
		} else {
			s.note("Uyarı: disk kotasının %%90'ı kullanıldı (%d MB / %d MB)", e.UsedBytes>>20, a.cfg.DiskMB)
		}
	})
	retry := time.NewTicker(time.Minute)
	defer retry.Stop()
	for {
		var tunDone <-chan struct{}
		if s.tun != nil {
			tunDone = s.tun.Done()
		}
		select {
		case <-retry.C:
			if s.tun == nil && a.cfg.TunnelServer != "" {
				if t, err := s.openTunnel(); err == nil {
					s.tun = t
					s.setState("running", t.Address)
					s.note("Tünel açıldı. Bağlanma adresi: %s", t.Address)
				}
			}
		case reason := <-s.stopReq:
			s.stopAndPublish(reason)
			return
		case <-quota:
			s.stopAndPublish("disk kotası doldu")
			return
		case <-s.srv.Exited():
			s.note("Sunucu beklenmedik şekilde kapandı; bu oturum yayınlanmadı, son başarılı sürüm geçerli")
			s.serverGone()
			s.closeTunnel()
			s.release()
			s.finish("failed", "sunucu beklenmedik şekilde kapandı")
			return
		case <-s.leaseLost:
			s.note("Lease kaybedildi; çift host olmaması için sunucu hemen durduruldu, bu oturum yayınlanmadı")
			s.srv.Kill()
			s.serverGone()
			s.closeTunnel()
			s.release()
			s.finish("failed", "lease kaybedildi")
			return
		case <-tunDone:
			s.note("Tünel koptu, yeniden açılıyor")
			s.closeTunnel()
			addr := lanAddr(s.port)
			if t, err := s.openTunnel(); err != nil {
				s.note("Tünel yeniden açılamadı, dakikada bir denenecek: %v", err)
			} else {
				s.tun, addr = t, t.Address
				s.note("Tünel yeniden açıldı. Bağlanma adresi: %s", addr)
			}
			s.setState("running", addr)
		}
	}
}

func (s *session) closeTunnel() {
	if s.tun != nil {
		s.tun.Close()
		s.tun = nil
		removePid(s.a.store.ServerDir(s.group), tunnelPidFile)
	}
}

// serverGone sunucu süreci bittikten sonra PID kaydını siler.
func (s *session) serverGone() {
	if s.srv != nil {
		<-s.srv.Exited()
		removePid(s.a.store.ServerDir(s.group), serverPidFile)
	}
}

// stopAndPublish sunucuyu save-all + stop ile kapatır, dünyayı arşivleyip yeni sürüm olarak yayınlar.
func (s *session) stopAndPublish(reason string) {
	a := s.a
	s.mu.Lock()
	addr := s.address
	s.mu.Unlock()
	s.setState("stopping", addr)
	s.note("Sunucu durduruluyor (%s)", reason)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	stopErr := s.srv.Stop(ctx)
	s.serverGone()
	s.closeTunnel()
	if stopErr != nil {
		s.note("Sunucu temiz kapanmadı (%v); dünya yayınlanmadı", stopErr)
		s.release()
		s.finish("failed", "sunucu temiz kapanmadı, dünya yayınlanmadı")
		return
	}
	no, err := a.publish(ctx, s)
	s.release()
	if err != nil {
		a.Logf("Dünya yayınlanamadı: %v", err)
		s.finish("failed", "dünya yayınlanamadı: "+err.Error())
		return
	}
	s.finish("done", fmt.Sprintf("dünya sürüm %d olarak kaydedildi", no))
}

// abort başarısız başlatmanın ardından her şeyi geri alır.
func (s *session) abort() {
	s.cancel()
	if s.srv != nil {
		s.srv.Kill()
		s.serverGone()
	}
	s.closeTunnel()
	if s.lease != "" {
		s.release()
	}
}

// release logları gönderir ve lease'i bırakır.
func (s *session) release() {
	s.releaseOnce.Do(func() {
		s.mu.Lock()
		s.logsClosed = true
		close(s.logs)
		s.mu.Unlock()
		select {
		case <-s.logsFlushed:
		case <-time.After(10 * time.Second):
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := s.a.db.RPC(ctx, "release_lease", map[string]any{"p_lease": s.lease}, nil); err != nil {
			s.a.Logf("Lease bırakılamadı (45 sn içinde kendiliğinden dolacak): %v", err)
		}
		close(s.released)
	})
}

func (s *session) heartbeatLoop() {
	t := time.NewTicker(leaseBeat)
	defer t.Stop()
	lastOK := time.Now()
	for {
		select {
		case <-s.released:
			return
		case <-t.C:
		case <-s.beatNow:
		}
		s.mu.Lock()
		state, addr := s.state, s.address
		s.mu.Unlock()
		var args = map[string]any{"p_lease": s.lease, "p_state": state, "p_address": nil}
		if addr != "" {
			args["p_address"] = addr
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		var ok bool
		err := s.a.db.RPC(ctx, "heartbeat_lease", args, &ok)
		cancel()
		switch {
		case err == nil && ok:
			lastOK = time.Now()
		case err == nil && !ok:
			s.lostOnce.Do(func() { close(s.leaseLost) })
			return
		case time.Since(lastOK) > leaseGrace:
			s.a.Logf("Lease %s boyunca yenilenemedi: %v", leaseGrace, err)
			s.lostOnce.Do(func() { close(s.leaseLost) })
			return
		}
	}
}

// shipLogs sunucu logunu saniyede bir toplu olarak backend'e gönderir.
func (s *session) shipLogs() {
	defer close(s.logsFlushed)
	var batch []map[string]string
	flush := func() {
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := s.a.db.Insert(ctx, "server_logs", batch, nil); err != nil {
			s.a.Logf("Log gönderilemedi: %v", err)
		}
		cancel()
		batch = batch[:0]
	}
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case line, ok := <-s.logs:
			if !ok {
				flush()
				return
			}
			if r := []rune(line); len(r) > 2000 {
				line = string(r[:2000])
			}
			batch = append(batch, map[string]string{"group_id": s.group, "lease_id": s.lease, "line": line})
			if len(batch) >= 200 {
				flush()
			}
		case <-t.C:
			flush()
		}
	}
}

// --- Dünya hazırlığı ------------------------------------------------------------

type plan struct {
	base int
	ver  *versionRow // base > 0 ise sürümün backend metadatası
}

// plan hangi dünya sürümüyle başlatılacağını belirler. En güncel sürüm ne bu
// bilgisayarda ne de çevrimiçi bir üyede varsa, açık onay olmadan reddeder.
func (a *Agent) plan(ctx context.Context, group string, allowOld bool) (plan, error) {
	latest, err := a.latestVersion(ctx, group)
	if err != nil {
		return plan{}, err
	}
	if latest == nil {
		return plan{}, nil
	}
	if a.store.Has(group, latest.No) {
		return plan{latest.No, latest}, nil
	}
	online, holders, err := a.replicaHolders(ctx, *latest)
	if err != nil {
		return plan{}, err
	}
	if len(online) > 0 {
		return plan{latest.No, latest}, nil
	}
	if !allowOld {
		who := strings.Join(holders, ", ")
		if who == "" {
			who = "grupta artık olmayan bir"
		}
		return plan{}, &rejection{fmt.Sprintf("en güncel dünya (sürüm %d) %s kullanıcısında, çevrimiçi değil", latest.No, who)}
	}
	local := a.store.List(group)
	for i := len(local) - 1; i >= 0; i-- {
		if local[i] < latest.No {
			v, err := a.versionByNo(ctx, group, local[i])
			if err != nil {
				return plan{}, err
			}
			if v != nil {
				return plan{v.No, v}, nil
			}
		}
	}
	return plan{}, nil
}

// prepareWorld sunucu klasörünü başlatılacak sürümle aynı hale getirir. Arşiv
// açılmadan önce SHA-256'sı backend metadatasıyla karşılaştırılır.
func (a *Agent) prepareWorld(group string, p plan) error {
	if m, ok := a.store.Marker(group); ok && m.Clean && m.Version == p.base {
		return nil
	}
	if err := a.store.ResetManaged(group); err != nil {
		return err
	}
	if p.base == 0 {
		return nil
	}
	path := a.store.Path(group, p.base)
	sum, size, err := archive.FileSHA256(path)
	if err != nil {
		return err
	}
	if sum != p.ver.SHA256 || size != p.ver.Size {
		os.Remove(path)
		return fmt.Errorf("yerel dünya arşivi (sürüm %d) bozuk; silindi, yeniden indirilecek", p.base)
	}
	if err := archive.Extract(path, a.store.ServerDir(group)); err != nil {
		return fmt.Errorf("dünya arşivi açılamadı: %w", err)
	}
	return nil
}

// publish dünyayı arşivler, yeni sürümü backend'e yazar ve yerel depoya koyar.
func (a *Agent) publish(ctx context.Context, s *session) (int, error) {
	tmp, err := a.store.TempArchive(s.group)
	if err != nil {
		return 0, err
	}
	res, err := archive.Create(a.store.ServerDir(s.group), store.Managed, tmp)
	if err != nil {
		return 0, fmt.Errorf("arşiv oluşturulamadı: %w", err)
	}
	var no int
	if err := a.db.RPC(ctx, "publish_version", map[string]any{
		"p_lease": s.lease, "p_sha256": res.SHA256, "p_size": res.Size,
	}, &no); err != nil {
		os.Remove(tmp)
		return 0, err
	}
	if err := a.store.Put(s.group, no, tmp); err != nil {
		return 0, err
	}
	if err := a.store.SetMarker(s.group, store.Marker{Version: no, Clean: true}); err != nil {
		return 0, err
	}
	a.prune(ctx, s.group)
	s.note("Dünya sürüm %d olarak kaydedildi (%d KB). Çevrimiçi üyeler kopyasını alacak.", no, res.Size>>10)
	return no, nil
}

func (a *Agent) quotaBytes() int64 { return int64(a.cfg.DiskMB) << 20 }

// pickPort ayarlı portu, yoksa 25565'i, o da doluysa boş bir portu seçer.
func (a *Agent) pickPort() (int, error) {
	try := func(p int) (int, error) {
		l, err := net.Listen("tcp", ":"+strconv.Itoa(p))
		if err != nil {
			return 0, err
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port, nil
	}
	if a.cfg.ServerPort > 0 {
		p, err := try(a.cfg.ServerPort)
		if err != nil {
			return 0, fmt.Errorf("port %d kullanımda", a.cfg.ServerPort)
		}
		return p, nil
	}
	if p, err := try(25565); err == nil {
		return p, nil
	}
	return try(0)
}

// lanAddr yerel ağdaki bağlanma adresi (paket göndermeden yönlendirme tablosundan bulunur).
func lanAddr(port int) string {
	ip := "127.0.0.1"
	if c, err := net.Dial("udp", "192.0.2.1:9"); err == nil {
		ip = c.LocalAddr().(*net.UDPAddr).IP.String()
		c.Close()
	}
	return net.JoinHostPort(ip, strconv.Itoa(port))
}

func isAllowedModURL(u string) bool {
	return strings.HasPrefix(u, "https://cdn.modrinth.com/")
}
