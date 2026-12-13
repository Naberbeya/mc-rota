package mcserver

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	doneRe  = regexp.MustCompile(`\]: Done \([0-9.,]+s\)!`)
	savedRe = regexp.MustCompile(`Saved the game|Saved the world`)
)

// Server çalışan bir Minecraft sunucu süreci.
type Server struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	mu     sync.Mutex
	subs   []chan string
	ready  chan struct{}
	exited chan struct{}
	err    error
}

// JVMArgs kullanıcının belirlediği RAM sınırını uygulayan JVM argümanları.
// -XX:+PrintCommandLineFlags sayesinde JVM gerçekten uygulanan yığın sınırını
// ilk log satırında yazar.
func JVMArgs(ramMB int) []string {
	return []string{
		fmt.Sprintf("-Xms%dM", ramMB),
		fmt.Sprintf("-Xmx%dM", ramMB),
		"-XX:+UseG1GC",
		"-XX:+PrintCommandLineFlags",
	}
}

// Start sunucuyu dir içinde başlatır. Satırlar onLine'a iletilir.
func Start(dir, javaBin string, inst Install, ramMB int, onLine func(string)) (*Server, error) {
	args := append(JVMArgs(ramMB), inst.Args...)
	args = append(args, "nogui")
	cmd := exec.Command(javaBin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "JAVA_TOOL_OPTIONS=")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	s := &Server{cmd: cmd, stdin: stdin, ready: make(chan struct{}), exited: make(chan struct{})}
	var readyOnce sync.Once
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			line := sc.Text()
			if doneRe.MatchString(line) {
				readyOnce.Do(func() { close(s.ready) })
			}
			onLine(line)
			s.mu.Lock()
			for _, c := range s.subs {
				select {
				case c <- line:
				default:
				}
			}
			s.mu.Unlock()
		}
	}()
	go func() {
		s.err = cmd.Wait()
		pw.Close()
		close(s.exited)
	}()
	return s, nil
}

func (s *Server) Pid() int { return s.cmd.Process.Pid }

// Ready sunucu "Done" satırını yazınca kapanır.
func (s *Server) Ready() <-chan struct{} { return s.ready }

// Exited süreç bitince kapanır.
func (s *Server) Exited() <-chan struct{} { return s.exited }

func (s *Server) ExitErr() error { return s.err }

// Console sunucu konsoluna bir Minecraft komutu yazar (işletim sistemi komutu değil).
func (s *Server) Console(command string) error {
	command = strings.TrimSpace(strings.ReplaceAll(command, "\n", " "))
	if command == "" {
		return nil
	}
	_, err := io.WriteString(s.stdin, command+"\n")
	return err
}

// Subscribe sunucu çıktısını dinler; dönen fonksiyon aboneliği kapatır.
func (s *Server) Subscribe() (<-chan string, func()) {
	c := make(chan string, 256)
	s.mu.Lock()
	s.subs = append(s.subs, c)
	s.mu.Unlock()
	return c, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for i, x := range s.subs {
			if x == c {
				s.subs = append(s.subs[:i], s.subs[i+1:]...)
				return
			}
		}
	}
}

// ConsoleWait komutu yazar ve match'e uyan ilk satırı bekler.
func (s *Server) ConsoleWait(command string, match *regexp.Regexp, timeout time.Duration) (string, error) {
	lines, cancel := s.Subscribe()
	defer cancel()
	if err := s.Console(command); err != nil {
		return "", err
	}
	deadline := time.After(timeout)
	for {
		select {
		case l := <-lines:
			if match.MatchString(l) {
				return l, nil
			}
		case <-deadline:
			return "", fmt.Errorf("zaman aşımı: %s", command)
		case <-s.exited:
			return "", fmt.Errorf("sunucu kapandı")
		}
	}
}

// Stop önce save-all, ardından stop gönderir; kapanmazsa süreci öldürür.
func (s *Server) Stop(ctx context.Context) error {
	select {
	case <-s.exited:
		return nil
	default:
	}
	// Kaydetme onayı gelmese de (ör. konsol meşgulse) stop komutu dünyayı ayrıca kaydeder;
	// asıl başarı ölçütü sürecin aşağıda temiz çıkmasıdır.
	_, _ = s.ConsoleWait("save-all flush", savedRe, 60*time.Second)
	_ = s.Console("stop")
	select {
	case <-s.exited:
		return nil
	case <-time.After(120 * time.Second):
	case <-ctx.Done():
	}
	_ = s.cmd.Process.Kill()
	<-s.exited
	return fmt.Errorf("sunucu zamanında kapanmadı, süreç sonlandırıldı")
}

// Kill süreci hemen sonlandırır (lease kaybı gibi acil durumlar için).
func (s *Server) Kill() {
	_ = s.cmd.Process.Kill()
	<-s.exited
}

// --- Dosyalar -----------------------------------------------------------------

// WriteEula kullanıcının EULA onayını eula.txt'ye yazar.
func WriteEula(dir string, acceptedAt time.Time) error {
	content := fmt.Sprintf("# Minecraft EULA (https://aka.ms/MinecraftEULA) kullanıcı tarafından MC Rota ajan kurulumunda kabul edildi: %s\neula=true\n", acceptedAt.Format(time.RFC3339))
	return os.WriteFile(filepath.Join(dir, "eula.txt"), []byte(content), 0o644)
}

// WriteProperties server.properties dosyasındaki anahtarları günceller, diğerlerini korur.
func WriteProperties(dir string, set map[string]string) error {
	p := filepath.Join(dir, "server.properties")
	props := map[string]string{}
	var order []string
	if raw, err := os.ReadFile(p); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimRight(line, "\r")
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			if _, seen := props[k]; !seen {
				order = append(order, k)
			}
			props[k] = v
		}
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if _, seen := props[k]; !seen {
			order = append(order, k)
		}
		props[k] = set[k]
	}
	var b strings.Builder
	b.WriteString("# MC Rota tarafından yönetilir\n")
	for _, k := range order {
		b.WriteString(k + "=" + props[k] + "\n")
	}
	return os.WriteFile(p, []byte(b.String()), 0o644)
}

// ReadProperty server.properties içindeki bir anahtarı okur.
func ReadProperty(dir, key string) string {
	raw, _ := os.ReadFile(filepath.Join(dir, "server.properties"))
	for _, line := range strings.Split(string(raw), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok && k == key {
			return v
		}
	}
	return ""
}

// ServerProperties profil ve port için yönetilen ayarlar.
func ServerProperties(p Profile, port int) map[string]string {
	return map[string]string{
		"max-players": strconv.Itoa(p.MaxPlayers),
		"server-port": strconv.Itoa(port),
		"online-mode": "true",
		"enable-rcon": "false",
		"motd":        "MC Rota sunucusu",
	}
}
