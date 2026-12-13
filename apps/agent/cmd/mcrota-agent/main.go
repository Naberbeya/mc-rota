// mcrota-agent: MC Rota yerel ajanı.
//
//	mcrota-agent setup   ilk kurulum: backend, RAM/disk sınırı, izin ve EULA onayı
//	mcrota-agent login   hesabınla giriş yapar, ajanı kaydeder, eşleştirme kodunu yazar
//	mcrota-agent pair    eşleştirme kodunu yeniden yazar
//	mcrota-agent run     ajanı çalıştırır (panelden gelen başlat/durdur komutlarını bekler)
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"mcrota/agent/internal/agent"
	"mcrota/agent/internal/config"
	"mcrota/agent/internal/protocol"
	"mcrota/agent/internal/supa"
)

func main() {
	// Argümansız (çift tıklama; macOS ayrıca -psn_ verebilir): terminalsiz uygulama modu.
	if len(os.Args) < 2 || strings.HasPrefix(os.Args[1], "-psn_") {
		if err := runApp(); err != nil {
			fmt.Fprintln(os.Stderr, "Hata:", err)
			os.Exit(1)
		}
		return
	}
	var err error
	switch os.Args[1] {
	case "setup":
		err = setup(os.Args[2:])
	case "login":
		err = login(os.Args[2:])
	case "pair":
		err = pair()
	case "run":
		err = run()
	case "help", "-h", "--help":
		usage()
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Hata:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `MC Rota ajanı

Kullanım:
  mcrota-agent setup --backend URL --anon-key ANAHTAR [--ram MB] [--disk MB] [--name AD]
                     [--port N] [--tunnel bore.pub|none] [--accept-eula] [--consent]
  mcrota-agent login --email E-POSTA      (parola sorulur ya da MCROTA_PASSWORD'den okunur)
  mcrota-agent pair
  mcrota-agent run

Veri klasörü: `+config.Dir()+` (MCROTA_DATA ile değiştirilebilir)
`)
}

var stdin = bufio.NewReader(os.Stdin)

func ask(prompt string) string {
	fmt.Print(prompt)
	line, _ := stdin.ReadString('\n')
	return strings.TrimSpace(line)
}

func yes(prompt string) bool {
	a := strings.ToLower(ask(prompt + " [e/H]: "))
	return a == "e" || a == "evet" || a == "y" || a == "yes"
}

func setup(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		cfg = config.Default()
	}
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	backend := fs.String("backend", cfg.BackendURL, "Supabase adresi")
	anonKey := fs.String("anon-key", cfg.AnonKey, "Supabase anon anahtarı (herkese açık anahtar)")
	name := fs.String("name", cfg.Name, "bu bilgisayarın panelde görünen adı")
	ram := fs.Int("ram", cfg.RAMMB, "sunucuya ayrılacak RAM (MB)")
	disk := fs.Int("disk", cfg.DiskMB, "disk kotası (MB)")
	port := fs.Int("port", cfg.ServerPort, "Minecraft portu (0: otomatik)")
	tun := fs.String("tunnel", cfg.TunnelServer, "tünel sunucusu (none: tünel açma)")
	eula := fs.Bool("accept-eula", false, "Minecraft EULA'sını kabul et ("+config.EulaURL+")")
	consent := fs.Bool("consent", false, "bu bilgisayarda sunucu çalıştırılmasına izin ver")
	fs.Parse(args)

	cfg.BackendURL, cfg.AnonKey, cfg.Name = strings.TrimRight(*backend, "/"), *anonKey, *name
	cfg.RAMMB, cfg.DiskMB, cfg.ServerPort = *ram, *disk, *port
	cfg.TunnelServer = *tun
	if cfg.TunnelServer == "none" {
		cfg.TunnelServer = ""
	}
	if cfg.BackendURL == "" || cfg.AnonKey == "" {
		return errors.New("--backend ve --anon-key gerekli (README'ye bak)")
	}
	if err := cfg.Validate(config.TotalRAMMB()); err != nil {
		return err
	}
	if !cfg.Consent {
		cfg.Consent = *consent || yes(fmt.Sprintf(
			"MC Rota, grubun sunucusunu bu bilgisayarda en fazla %d MB RAM ve %d MB disk kullanarak çalıştıracak. İzin veriyor musun?",
			cfg.RAMMB, cfg.DiskMB))
	}
	if !cfg.EulaAccepted {
		fmt.Println("Minecraft sunucusu çalıştırmak için Minecraft EULA'sını kabul etmen gerekir:", config.EulaURL)
		cfg.EulaAccepted = *eula || yes("Minecraft EULA'sını okudum ve kabul ediyorum.")
	}
	if !cfg.Consent || !cfg.EulaAccepted {
		return errors.New("izin ve EULA onayı olmadan ajan sunucu çalıştırmaz")
	}
	if err := cfg.Save(); err != nil {
		return err
	}
	fmt.Printf("Ayarlar kaydedildi: %s\nSıradaki adım: mcrota-agent login --email <e-posta>\n", config.Dir())
	return nil
}

func client(cfg config.Config) *supa.Client {
	db := supa.New(cfg.BackendURL, cfg.AnonKey)
	db.OnSession = func(userID, refresh string) {
		if err := (config.Session{UserID: userID, RefreshToken: refresh}).Save(); err != nil {
			fmt.Fprintln(os.Stderr, "Oturum kaydedilemedi:", err)
		}
	}
	return db
}

func login(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	email := fs.String("email", "", "hesabının e-posta adresi")
	fs.Parse(args)
	if *email == "" {
		*email = ask("E-posta: ")
	}
	password := os.Getenv("MCROTA_PASSWORD")
	if password == "" {
		fmt.Print("Parola: ")
		raw, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err != nil {
			return err
		}
		password = string(raw)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := loginAndRegister(ctx, &cfg, *email, password); err != nil {
		return err
	}
	fmt.Println("Giriş yapıldı ve bu bilgisayar hesabına eklendi.")
	return pair()
}

// loginAndRegister hesapla giriş yapar, oturumu kaydeder ve bilgisayarı hesaba ekler.
func loginAndRegister(ctx context.Context, cfg *config.Config, email, password string) error {
	db := client(*cfg)
	if err := db.SignIn(ctx, email, password); err != nil {
		return fmt.Errorf("giriş başarısız: %w", err)
	}
	if err := agent.Register(ctx, db, cfg); err != nil {
		return fmt.Errorf("ajan kaydedilemedi: %w", err)
	}
	return nil
}

func pair() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.AgentID == "" || len(cfg.PairingKey) != 32 {
		return errors.New("ajan henüz kaydedilmemiş: önce `mcrota-agent login` çalıştır")
	}
	fmt.Println()
	fmt.Println("Bu kodu web panelinde \"Bilgisayarlarım\" bölümüne bir kez gir.")
	fmt.Println("Kod yalnızca senin tarayıcında saklanır; kimseyle paylaşma.")
	fmt.Println("EŞLEŞTİRME KODU:", protocol.PairingCode(cfg.AgentID, cfg.PairingKey))
	return nil
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runAgent(ctx, cfg, os.Stdout, os.Stdin, nil)
}

// runAgent kayıtlı oturumla backend'e bağlanır ve ajanı bağlam kapanana kadar çalıştırır.
// started verilirse ajan oluşturulunca çağrılır (uygulama modu durumunu buradan okur).
func runAgent(ctx context.Context, cfg config.Config, out io.Writer, console io.Reader, started func(*agent.Agent)) error {
	if cfg.AgentID == "" {
		return errors.New("ajan henüz kaydedilmemiş: önce giriş yap")
	}
	sess, err := config.LoadSession()
	if err != nil {
		return err
	}
	db := client(cfg)
	rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	err = db.Resume(rctx, sess.RefreshToken)
	cancel()
	if err != nil {
		return fmt.Errorf("oturum yenilenemedi, yeniden giriş yap: %w", err)
	}
	if db.UserID() != cfg.OwnerID {
		return errors.New("bu bilgisayar başka bir hesaba kayıtlı: yeniden giriş yap")
	}
	ag := agent.New(cfg, db, out)
	if started != nil {
		started(ag)
	}
	return ag.Run(ctx, console)
}
