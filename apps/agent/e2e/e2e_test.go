//go:build e2e

// Uçtan uca test: yerel Supabase + üç ayrı ajan veri klasörü + gerçek Fabric sunucusu.
// Önce `pnpm db:start` çalışmalı ve kök .env dolu olmalı. İnternet gerekir.
//
//	go test -tags e2e -v -timeout 40m ./e2e/
package e2e

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	neturl "net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"mcrota/agent/internal/protocol"
	"mcrota/agent/internal/supa"
)

var serviceKey string

func env(t *testing.T) (string, string) {
	raw, err := os.ReadFile("../../../.env")
	if err != nil {
		t.Fatalf("kök .env okunamadı: %v", err)
	}
	vals := map[string]string{}
	for _, l := range strings.Split(string(raw), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			vals[k] = v
		}
	}
	if vals["SUPABASE_URL"] == "" || vals["SUPABASE_ANON_KEY"] == "" {
		t.Fatal(".env içinde SUPABASE_URL / SUPABASE_ANON_KEY yok")
	}
	serviceKey = vals["SUPABASE_SERVICE_ROLE_KEY"]
	return vals["SUPABASE_URL"], vals["SUPABASE_ANON_KEY"]
}

func rnd(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func uuid() string {
	h := rnd(16)
	return h[0:8] + "-" + h[8:12] + "-4" + h[13:16] + "-8" + h[17:20] + "-" + h[20:32]
}

type user struct {
	name, email, password string
	db                    *supa.Client
}

func newUser(t *testing.T, url, anon, prefix string) *user {
	u := &user{name: prefix + "_" + rnd(3), password: "pw-" + rnd(8)}
	u.email = u.name + "@test.local"
	// E-posta doğrulaması açık: test kullanıcısı yönetici API'siyle doğrulanmış oluşturulur.
	body, _ := json.Marshal(map[string]any{"email": u.email, "password": u.password, "email_confirm": true,
		"user_metadata": map[string]string{"username": u.name}})
	req, _ := http.NewRequest("POST", url+"/auth/v1/admin/users", bytes.NewReader(body))
	req.Header.Set("apikey", serviceKey)
	req.Header.Set("Authorization", "Bearer "+serviceKey)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("kayıt başarısız: HTTP %d", res.StatusCode)
	}
	u.db = supa.New(url, anon)
	if err := u.db.SignIn(context.Background(), u.email, u.password); err != nil {
		t.Fatal(err)
	}
	return u
}

func rpc(t *testing.T, db *supa.Client, fn string, args map[string]any, out any) {
	t.Helper()
	if err := db.RPC(context.Background(), fn, args, out); err != nil {
		t.Fatalf("%s: %v", fn, err)
	}
}

// --- Ajan süreci -------------------------------------------------------------

type proc struct {
	name  string
	cmd   *exec.Cmd
	stdin io.WriteCloser
	mu    sync.Mutex
	lines []string
	exit  chan struct{}
}

func (p *proc) waitFor(t *testing.T, re *regexp.Regexp, from int, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		for _, l := range p.lines[min(from, len(p.lines)):] {
			if re.MatchString(l) {
				p.mu.Unlock()
				return l
			}
		}
		p.mu.Unlock()
		select {
		case <-p.exit:
			t.Fatalf("%s ajanı beklenmedik şekilde kapandı", p.name)
		case <-time.After(200 * time.Millisecond):
		}
	}
	t.Fatalf("%s ajanında %q %s içinde görünmedi", p.name, re, timeout)
	return ""
}

func (p *proc) mark() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.lines)
}

func (p *proc) has(s string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, l := range p.lines {
		if strings.Contains(l, s) {
			return true
		}
	}
	return false
}

func (p *proc) stop(t *testing.T) {
	p.cmd.Process.Signal(syscall.SIGINT)
	select {
	case <-p.exit:
	case <-time.After(2 * time.Minute):
		p.cmd.Process.Kill()
		t.Fatalf("%s ajanı kapanmadı", p.name)
	}
}

type agentDir struct {
	name, dir, id string
	key           []byte
	u             *user
}

func agentEnv(dir, password string) []string {
	cache := os.Getenv("MCROTA_TEST_CACHE")
	if cache == "" {
		cache = filepath.Join(os.TempDir(), "mcrota-test-cache")
	}
	return append(os.Environ(), "MCROTA_DATA="+dir, "MCROTA_CACHE="+cache, "MCROTA_PASSWORD="+password)
}

func setupAgent(t *testing.T, bin, url, anon, name string, u *user) *agentDir {
	dir := filepath.Join(t.TempDir(), "agent-"+name)
	runCmd := func(args ...string) string {
		c := exec.Command(bin, args...)
		c.Env = agentEnv(dir, u.password)
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
		return string(out)
	}
	runCmd("setup", "--backend", url, "--anon-key", anon, "--name", name, "--ram", "1024", "--disk", "2048",
		"--tunnel", "none", "--accept-eula", "--consent")
	out := runCmd("login", "--email", u.email)
	m := regexp.MustCompile(`EŞLEŞTİRME KODU: (\S+)`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("eşleştirme kodu yok:\n%s", out)
	}
	id, key, err := protocol.ParsePairingCode(m[1])
	if err != nil {
		t.Fatal(err)
	}
	return &agentDir{name: name, dir: dir, id: id, key: key, u: u}
}

func startAgent(t *testing.T, bin string, a *agentDir) *proc {
	c := exec.Command(bin, "run")
	c.Env = agentEnv(a.dir, a.u.password)
	stdin, _ := c.StdinPipe()
	out, _ := c.StdoutPipe()
	c.Stderr = c.Stdout
	p := &proc{name: a.name, cmd: c, stdin: stdin, exit: make(chan struct{})}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			p.mu.Lock()
			p.lines = append(p.lines, sc.Text())
			p.mu.Unlock()
			if os.Getenv("E2E_VERBOSE") != "" {
				fmt.Printf("[%s] %s\n", a.name, sc.Text())
			}
		}
	}()
	go func() { c.Wait(); close(p.exit) }()
	t.Cleanup(func() {
		select {
		case <-p.exit:
		default:
			p.stop(t)
		}
	})
	p.waitFor(t, regexp.MustCompile(`komutlar dinleniyor`), 0, time.Minute)
	return p
}

// --- Komutlar -----------------------------------------------------------------

// send web panelinin yaptığı gibi komutu eşleştirme anahtarıyla imzalayıp ekler.
// tamper verilirse imzadan sonra satırı değiştirir.
func send(t *testing.T, a *agentDir, group, kind string, allowOld bool, tamper func(map[string]any)) string {
	t.Helper()
	c := protocol.Command{ID: uuid(), AgentID: a.id, GroupID: group, Kind: kind, AllowOld: allowOld,
		Nonce: rnd(16), IssuedAtMs: time.Now().UnixMilli()}
	c.Signature = protocol.Sign(a.key, c)
	row := map[string]any{"id": c.ID, "agent_id": c.AgentID, "group_id": c.GroupID, "kind": c.Kind,
		"allow_old": c.AllowOld, "nonce": c.Nonce, "issued_at_ms": c.IssuedAtMs, "signature": c.Signature}
	if tamper != nil {
		tamper(row)
	}
	if err := a.u.db.Insert(context.Background(), "agent_commands", row, nil); err != nil {
		t.Fatalf("komut eklenemedi: %v", err)
	}
	return c.ID
}

func waitCommand(t *testing.T, a *agentDir, id string, timeout time.Duration) (string, string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var rows []struct {
			Status string  `json:"status"`
			Result *string `json:"result"`
		}
		if err := a.u.db.Select(context.Background(), "agent_commands", "select=status,result&id=eq."+id, &rows); err != nil {
			t.Fatal(err)
		}
		if len(rows) == 1 && rows[0].Status != "pending" && rows[0].Status != "accepted" {
			r := ""
			if rows[0].Result != nil {
				r = *rows[0].Result
			}
			return rows[0].Status, r
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("komut %s %s içinde bitmedi", id, timeout)
	return "", ""
}

func replicaAgents(t *testing.T, db *supa.Client, group string, version int) []string {
	var rows []struct {
		Replicas []struct {
			AgentID string `json:"agent_id"`
		} `json:"world_replicas"`
	}
	q := fmt.Sprintf("select=world_replicas(agent_id)&group_id=eq.%s&version_no=eq.%d", group, version)
	if err := db.Select(context.Background(), "world_versions", q, &rows); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		for _, x := range r.Replicas {
			out = append(out, x.AgentID)
		}
	}
	return out
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// --- Senaryo --------------------------------------------------------------------

func TestTwoHostsHandOffWorld(t *testing.T) {
	url, anon := env(t)
	bin := filepath.Join(t.TempDir(), "mcrota-agent")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/mcrota-agent").CombinedOutput(); err != nil {
		t.Fatalf("derleme: %v\n%s", err, out)
	}

	// Hesaplar ve grup: A sahip; B ve C davetle katılır, host yetkisi alır.
	ua, ub, uc := newUser(t, url, anon, "e2e_a"), newUser(t, url, anon, "e2e_b"), newUser(t, url, anon, "e2e_c")
	var group string
	rpc(t, ua.db, "create_group", map[string]any{"p_name": "E2E Rota"}, &group)
	for _, u := range []*user{ub, uc} {
		rpc(t, ua.db, "invite_user", map[string]any{"p_group": group, "p_username": u.name}, nil)
		var inv []struct {
			ID string `json:"invite_id"`
		}
		rpc(t, u.db, "my_pending_invites", nil, &inv)
		rpc(t, u.db, "respond_invite", map[string]any{"p_invite": inv[0].ID, "p_accept": true}, nil)
		rpc(t, ua.db, "set_can_host", map[string]any{"p_group": group, "p_user": u.db.UserID(), "p_can_host": true}, nil)
	}

	A := setupAgent(t, bin, url, anon, "A", ua)
	B := setupAgent(t, bin, url, anon, "B", ub)
	C := setupAgent(t, bin, url, anon, "C", uc)
	pa := startAgent(t, bin, A)
	pb := startAgent(t, bin, B)

	t.Run("imzasız ya da değiştirilmiş komut reddedilir", func(t *testing.T) {
		id := send(t, A, group, "start", false, func(r map[string]any) { r["signature"] = strings.Repeat("0", 64) })
		st, res := waitCommand(t, A, id, 30*time.Second)
		if st != "rejected" || !strings.Contains(res, "imza") {
			t.Fatalf("sahte imza: %s %q", st, res)
		}
		id = send(t, A, group, "start", false, func(r map[string]any) { r["allow_old"] = true })
		st, res = waitCommand(t, A, id, 30*time.Second)
		if st != "rejected" || !strings.Contains(res, "imza") {
			t.Fatalf("değiştirilmiş komut: %s %q", st, res)
		}
		// Başka bir ajanın anahtarıyla imzalanmış komut da geçersizdir.
		id = send(t, A, group, "start", false, func(r map[string]any) {
			c := protocol.Command{ID: r["id"].(string), AgentID: A.id, GroupID: group, Kind: "start",
				Nonce: r["nonce"].(string), IssuedAtMs: r["issued_at_ms"].(int64)}
			r["signature"] = protocol.Sign(B.key, c)
		})
		st, _ = waitCommand(t, A, id, 30*time.Second)
		if st != "rejected" {
			t.Fatalf("yanlış anahtar: %s", st)
		}
	})

	// 1) A başlatır. Lease alınır alınmaz B'nin başlatma denemesi reddedilmeli.
	startA := send(t, A, group, "start", false, nil)
	pa.waitFor(t, regexp.MustCompile(`Lease alındı`), 0, 2*time.Minute)
	t.Run("aynı anda ikinci host reddedilir", func(t *testing.T) {
		id := send(t, B, group, "start", false, nil)
		st, res := waitCommand(t, B, id, time.Minute)
		if st != "rejected" || !strings.Contains(res, "başka biri host") || !strings.Contains(res, ua.name) {
			t.Fatalf("ikinci host: %s %q", st, res)
		}
	})
	st, res := waitCommand(t, A, startA, 15*time.Minute)
	if st != "done" {
		t.Fatalf("A başlatılamadı: %s %q", st, res)
	}
	if !pa.has("-XX:MaxHeapSize=1073741824") {
		t.Fatal("JVM yığın sınırı ajan ayarındaki 1024 MB değil")
	}

	// 2) A blok koyar ve durdurur → sürüm 1.
	// (0,0) chunk'ı spawn alanının dışında kalabilir; kalıcı olarak yüklenmesini iste.
	m := pa.mark()
	fmt.Fprintln(pa.stdin, "forceload add 0 0")
	pa.waitFor(t, regexp.MustCompile(`Marked chunk|already marked`), m, time.Minute)
	m = pa.mark()
	fmt.Fprintln(pa.stdin, "setblock 0 100 0 minecraft:diamond_block")
	pa.waitFor(t, regexp.MustCompile(`Changed the block at 0, 100, 0`), m, time.Minute)
	stopA := send(t, A, group, "stop", false, nil)
	if st, res := waitCommand(t, A, stopA, 5*time.Minute); st != "done" || !strings.Contains(res, "sürüm 1") {
		t.Fatalf("A durdurulamadı: %s %q", st, res)
	}

	// 3) Dünya P2P ile B'ye aktarılır (B'nin ajanı kendiliğinden alır).
	pb.waitFor(t, regexp.MustCompile(`Dünya sürümü 1 alındı ve SHA-256 ile doğrulandı`), 0, 3*time.Minute)
	if !contains(replicaAgents(t, ua.db, group, 1), B.id) {
		t.Fatal("B'nin kopyası backend'e kaydedilmedi")
	}

	// 4) A kapanır, B başlatır ve blok yerinde.
	pa.stop(t)
	startB := send(t, B, group, "start", false, nil)
	if st, res := waitCommand(t, B, startB, 15*time.Minute); st != "done" {
		t.Fatalf("B başlatılamadı: %s %q", st, res)
	}
	m = pb.mark()
	fmt.Fprintln(pb.stdin, "execute if block 0 100 0 minecraft:diamond_block")
	pb.waitFor(t, regexp.MustCompile(`Test passed`), m, time.Minute)
	t.Log("A'nın koyduğu blok, P2P aktarılan dünyada B'nin sunucusunda yerinde")

	stopB := send(t, B, group, "stop", false, nil)
	if st, res := waitCommand(t, B, stopB, 5*time.Minute); st != "done" || !strings.Contains(res, "sürüm 2") {
		t.Fatalf("B durdurulamadı: %s %q", st, res)
	}
	pb.stop(t)

	// 5) En güncel sürüm (2) yalnızca çevrimdışı B'de: C'nin başlatması engellenir.
	pc := startAgent(t, bin, C)
	startC := send(t, C, group, "start", false, nil)
	st, res = waitCommand(t, C, startC, time.Minute)
	want := fmt.Sprintf("en güncel dünya (sürüm 2) %s kullanıcısında, çevrimiçi değil", ub.name)
	if st != "rejected" || res != want {
		t.Fatalf("güncel sürüm yokken başlatma: %s %q", st, res)
	}
	var leases []map[string]any
	ua.db.Select(context.Background(), "group_leases", "select=group_id&group_id=eq."+group, &leases)
	if len(leases) != 0 {
		t.Fatal("reddedilen başlatma lease bıraktı")
	}
	pc.stop(t)
}

// --- Tünel ----------------------------------------------------------------------

func writeVarInt(b *bytes.Buffer, v int) {
	for {
		if v&^0x7f == 0 {
			b.WriteByte(byte(v))
			return
		}
		b.WriteByte(byte(v&0x7f | 0x80))
		v >>= 7
	}
}

func readVarInt(r io.ByteReader) (int, error) {
	v := 0
	for i := 0; i < 5; i++ {
		c, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		v |= int(c&0x7f) << (7 * i)
		if c&0x80 == 0 {
			return v, nil
		}
	}
	return 0, fmt.Errorf("varint çok uzun")
}

// mcStatus Minecraft sunucu listesi ping'i atar ve durum JSON'unu döndürür.
func mcStatus(addr string) (string, error) {
	host, portStr, _ := strings.Cut(addr, ":")
	var port int
	fmt.Sscan(portStr, &port)
	c, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		return "", err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(15 * time.Second))
	var body bytes.Buffer
	writeVarInt(&body, 0) // handshake
	writeVarInt(&body, 767)
	writeVarInt(&body, len(host))
	body.WriteString(host)
	body.WriteByte(byte(port >> 8))
	body.WriteByte(byte(port))
	writeVarInt(&body, 1)
	var pkt bytes.Buffer
	writeVarInt(&pkt, body.Len())
	pkt.Write(body.Bytes())
	pkt.Write([]byte{1, 0}) // status isteği
	if _, err := c.Write(pkt.Bytes()); err != nil {
		return "", err
	}
	r := bufio.NewReader(c)
	if _, err := readVarInt(r); err != nil {
		return "", err
	}
	if id, err := readVarInt(r); err != nil || id != 0 {
		return "", fmt.Errorf("beklenmeyen paket %d: %v", id, err)
	}
	n, err := readVarInt(r)
	if err != nil {
		return "", err
	}
	buf := make([]byte, n)
	_, err = io.ReadFull(r, buf)
	return string(buf), err
}

// leaseRow grubun lease durumunu ve bağlanma adresini döndürür (lease yoksa ok=false).
func leaseRow(t *testing.T, db *supa.Client, group string) (state, address string, ok bool) {
	var rows []struct {
		State   string  `json:"state"`
		Address *string `json:"address"`
	}
	if err := db.Select(context.Background(), "group_leases", "select=state,address&group_id=eq."+group, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		return "", "", false
	}
	if rows[0].Address != nil {
		address = *rows[0].Address
	}
	return rows[0].State, address, true
}

// Gerçek internet: bore.pub tüneli üzerinden sunucuya Minecraft status ping'i atılır.
func TestTunnelAddressReachesServer(t *testing.T) {
	url, anon := env(t)
	bin := filepath.Join(t.TempDir(), "mcrota-agent")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/mcrota-agent").CombinedOutput(); err != nil {
		t.Fatalf("derleme: %v\n%s", err, out)
	}
	u := newUser(t, url, anon, "e2e_t")
	var group string
	rpc(t, u.db, "create_group", map[string]any{"p_name": "Tünel"}, &group)
	A := setupAgent(t, bin, url, anon, "T", u)
	c := exec.Command(bin, "setup", "--tunnel", "bore.pub")
	c.Env = agentEnv(A.dir, u.password)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	pa := startAgent(t, bin, A)

	start := send(t, A, group, "start", false, nil)
	if st, res := waitCommand(t, A, start, 15*time.Minute); st != "done" {
		t.Fatalf("başlatılamadı: %s %q", st, res)
	}
	state, addr, _ := leaseRow(t, u.db, group)
	if state != "running" || !strings.HasPrefix(addr, "bore.pub:") {
		t.Fatalf("lease adresi bore.pub değil: %s %q", state, addr)
	}
	// Ücretsiz bore.pub her oyuncu bağlantısı için ikinci bir bağlantıyı ara sıra reddediyor
	// ("could not connect to bore.pub:7835"); oyuncunun yeniden bağlanması gibi birkaç kez denenir.
	var status string
	var err error
	for attempt := 1; attempt <= 5; attempt++ {
		if status, err = mcStatus(addr); err == nil {
			t.Logf("tünel %d. denemede yanıt verdi", attempt)
			break
		}
		t.Logf("tünel denemesi %d: %v", attempt, err)
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		t.Fatalf("tünel üzerinden sunucuya ulaşılamadı (%s): %v", addr, err)
	}
	if !strings.Contains(status, `"name":"1.21.1"`) || !strings.Contains(status, "MC Rota sunucusu") {
		t.Fatalf("beklenmeyen durum yanıtı: %s", status)
	}
	t.Logf("%s üzerinden Minecraft sunucusu yanıt verdi: %.120s", addr, status)

	stop := send(t, A, group, "stop", false, nil)
	if st, res := waitCommand(t, A, stop, 5*time.Minute); st != "done" {
		t.Fatalf("durdurulamadı: %s %q", st, res)
	}
	if _, _, ok := leaseRow(t, u.db, group); ok {
		t.Fatal("durdurulduktan sonra lease (ve adres) duruyor")
	}
	if _, err := mcStatus(addr); err == nil {
		t.Fatal("durdurulduktan sonra tünel hâlâ açık")
	}
	pa.stop(t)
}

// Ajan zorla öldürülürse sahipsiz kalan Java süreci, ajan yeniden açılınca kapatılır.
func TestKilledAgentCleansUpOrphanServer(t *testing.T) {
	url, anon := env(t)
	bin := filepath.Join(t.TempDir(), "mcrota-agent")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/mcrota-agent").CombinedOutput(); err != nil {
		t.Fatalf("derleme: %v\n%s", err, out)
	}
	u := newUser(t, url, anon, "e2e_k")
	var group string
	rpc(t, u.db, "create_group", map[string]any{"p_name": "Kill"}, &group)
	A := setupAgent(t, bin, url, anon, "K", u)
	pa := startAgent(t, bin, A)
	start := send(t, A, group, "start", false, nil)
	if st, res := waitCommand(t, A, start, 15*time.Minute); st != "done" {
		t.Fatalf("başlatılamadı: %s %q", st, res)
	}
	raw, err := os.ReadFile(filepath.Join(A.dir, "groups", group, "server", ".mcrota-server.pid"))
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	fmt.Sscan(string(raw), &pid)
	pa.cmd.Process.Kill()
	<-pa.exit
	if syscall.Kill(pid, 0) != nil {
		t.Fatal("test geçersiz: Java süreci ajanla birlikte zaten kapandı")
	}
	pb := startAgent(t, bin, A)
	pb.waitFor(t, regexp.MustCompile(fmt.Sprintf(`kalan süreç kapatılıyor \(pid %d\)`, pid)), 0, time.Minute)
	for i := 0; i < 100 && syscall.Kill(pid, 0) == nil; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if syscall.Kill(pid, 0) == nil {
		t.Fatalf("sahipsiz Java süreci (pid %d) kapatılmadı", pid)
	}
	pb.stop(t)
}

// modrinthEntry panelin yaptığı gibi Modrinth'ten modun 1.21.1/Fabric dosyasını çözer.
func modrinthEntry(t *testing.T, slug string) map[string]any {
	get := func(path string, out any) {
		res, err := http.Get("https://api.modrinth.com/v2" + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	var p map[string]any
	get("/project/"+slug, &p)
	var versions []struct {
		ID    string `json:"id"`
		Files []struct {
			URL      string `json:"url"`
			Filename string `json:"filename"`
			Primary  bool   `json:"primary"`
			Size     int64  `json:"size"`
			Hashes   struct {
				SHA1   string `json:"sha1"`
				SHA512 string `json:"sha512"`
			} `json:"hashes"`
		} `json:"files"`
	}
	get("/project/"+slug+"/version?loaders="+neturl.QueryEscape(`["fabric"]`)+"&game_versions="+neturl.QueryEscape(`["1.21.1"]`), &versions)
	if len(versions) == 0 {
		t.Fatalf("%s için uyumlu sürüm yok", slug)
	}
	f := versions[0].Files[0]
	for _, x := range versions[0].Files {
		if x.Primary {
			f = x
		}
	}
	return map[string]any{"project_id": p["id"], "version_id": versions[0].ID, "name": p["title"], "filename": f.Filename,
		"url": f.URL, "sha1": f.Hashes.SHA1, "sha512": f.Hashes.SHA512, "size": f.Size,
		"client_side": p["client_side"], "server_side": p["server_side"]}
}

// Profildeki mod Modrinth'ten SHA-512 doğrulanarak indirilir ve gerçek sunucuda yüklenir;
// ilk host loader sürümünü profile sabitler.
func TestModsLoadedAndLoaderPinned(t *testing.T) {
	url, anon := env(t)
	bin := filepath.Join(t.TempDir(), "mcrota-agent")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/mcrota-agent").CombinedOutput(); err != nil {
		t.Fatalf("derleme: %v\n%s", err, out)
	}
	u := newUser(t, url, anon, "e2e_m")
	var group string
	rpc(t, u.db, "create_group", map[string]any{"p_name": "Modlu"}, &group)
	lithium := modrinthEntry(t, "lithium")
	if err := u.db.Update(context.Background(), "server_profiles", "group_id=eq."+group,
		map[string]any{"mods": []any{lithium}}); err != nil {
		t.Fatal(err)
	}
	A := setupAgent(t, bin, url, anon, "M", u)
	pa := startAgent(t, bin, A)
	start := send(t, A, group, "start", false, nil)
	if st, res := waitCommand(t, A, start, 15*time.Minute); st != "done" {
		t.Fatalf("başlatılamadı: %s %q", st, res)
	}
	pa.waitFor(t, regexp.MustCompile(`- lithium `), 0, time.Second)
	if _, err := os.Stat(filepath.Join(A.dir, "groups", group, "server", "mods", lithium["filename"].(string))); err != nil {
		t.Fatal("mod dosyası sunucu klasöründe yok")
	}
	var prof []struct {
		LoaderVersion *string `json:"loader_version"`
	}
	if err := u.db.Select(context.Background(), "server_profiles", "select=loader_version&group_id=eq."+group, &prof); err != nil {
		t.Fatal(err)
	}
	if len(prof) != 1 || prof[0].LoaderVersion == nil || !strings.HasPrefix(*prof[0].LoaderVersion, "0.") {
		t.Fatalf("loader sürümü profile sabitlenmedi: %+v", prof)
	}
	t.Logf("Lithium yüklendi, Fabric loader %s profile sabitlendi", *prof[0].LoaderVersion)
	stop := send(t, A, group, "stop", false, nil)
	if st, res := waitCommand(t, A, stop, 5*time.Minute); st != "done" {
		t.Fatalf("durdurulamadı: %s %q", st, res)
	}
	pa.stop(t)
}
