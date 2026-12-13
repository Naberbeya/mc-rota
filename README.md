# MC Rota

Arkadaş grupları için ücretsiz, modlu Minecraft (Java) sunucusu. Sunucuyu kim başlatırsa
sunucu **onun bilgisayarında** çalışır ve RAM, CPU ve disk o bilgisayardan kullanılır. Oyun
bitince dünya bir sonraki kişiye **doğrudan ajanlar arasında (P2P)** aktarılır. Kiralık sunucu
ya da bulut depolama yoktur. Backend yalnızca hesap, grup, davet, lease ve sürüm
metadatasını tutar. Mesajlaşma da yoktur.

```
apps/web        Next.js paneli (hesap, grup, davet, başlat/durdur, modlar, canlı log)
apps/agent      Go ile yazılmış yerel ajan (tek dosya): Java + sunucu kurulumu, lease, P2P, tünel
packages/shared Panel ile ajanın ortak komut protokolü ve Modrinth/.mrpack kodu
supabase        Postgres şeması, RLS ve RPC'ler (migrations/)
tests           Entegrasyon (vitest) ve arayüz (Playwright) testleri
```

## Nasıl çalışır?

1. Bir üye panelde **Sunucuyu başlat** düğmesine basar. Panel, komutu yalnızca o tarayıcıda
   saklanan eşleştirme anahtarıyla (HMAC-SHA256) imzalar. Backend bu anahtarı hiç görmez.
2. Üyenin bilgisayarındaki ajan imzayı, zamanı ve tek kullanımlık nonce'ı doğrular. Ardından
   grubun **lease**'ini alır, böylece grupta aynı anda yalnızca bir host olabilir.
3. Ajan en güncel dünyayı kendi diskinde ya da çevrimiçi bir üyenin ajanında bulur. WebRTC
   (DTLS ile şifreli) üzerinden parça parça indirir ve SHA-256 ile doğrular. En güncel dünya
   hiçbir çevrimiçi üyede yoksa başlatma engellenir. Eski bir sürümle başlatmak ancak açık
   onayla mümkündür.
4. Ajan Java'yı (Adoptium), sunucuyu (Vanilla/Fabric/NeoForge/Forge) ve modları (Modrinth,
   SHA-512) kurar. Ardından sunucuyu kullanıcının belirlediği RAM ve disk sınırıyla başlatır
   ve bore tünelinin adresini panele yazar.
5. **Durdur** komutunda sırasıyla `save-all` ve `stop` çalışır. Dünya arşivlenir, yeni sürüm
   numarası ve özetiyle yayınlanır. Çevrimiçi üyelerin ajanları kopyayı hemen alır, çevrimdışı
   olanlar ise açıldıklarında. Her ajan son 3 sürümü saklar.

## Geliştirme ortamı kurulumu

Gerekenler: Node 24 + pnpm 10, Docker (yerel Supabase için), Go 1.27+ (ajan için).

```bash
pnpm install
pnpm db:start                      # yerel Supabase (Docker); migration'lar otomatik uygulanır
npx supabase status -o env         # çıktıdaki API_URL ve ANON_KEY değerlerini kopyala
cp .env.example .env               # SUPABASE_URL, SUPABASE_ANON_KEY, SUPABASE_SERVICE_ROLE_KEY
cp apps/web/.env.example apps/web/.env.local   # NEXT_PUBLIC_SUPABASE_URL / _ANON_KEY
pnpm dev                           # panel: http://localhost:3000
pnpm agent:build                   # ajan: dist/mcrota-agent
```

Supabase Storage, Edge Functions ve Analytics `supabase/config.toml` içinde kapalıdır. Backend'e
hiçbir dosya yüklenmez.

## Bilgisayarı bağlama (terminal gerekmez)

1. Sitede **Bilgisayarım** sayfasından (ya da ilk kez **Başlat**'a basınca açılan pencereden)
   işletim sistemine uygun **MC Rota** uygulamasını indir.
2. Uygulamayı aç. Site **Bu bilgisayarı bağla** sayfasıyla kendiliğinden açılır. Şifreni (sitenin
   kendisine) yaz, bellek ve disk sınırını seç, Minecraft EULA'sını onayla ve **Bu bilgisayarı
   bağla**'ya bas. Uygulamada hiçbir sayfa ya da form yoktur.
3. Nasıl çalışır: uygulama bir bağlantı kodu, bilgisayar kimliği ve eşleştirme anahtarı üretir ve
   bunları adres parçasında (`#`, sunucuya gitmez) siteye verir. Site bu bilgisayar için ayrı bir
   oturum açar, oturumu ve ayarları koddan türetilen anahtarla şifreler (HKDF-SHA256 + AES-256-GCM)
   ve tek kullanımlık, 10 dakikalık bir kayda (`agent_links`) yazar. Uygulama kaydı kodun özetiyle
   alır ve çözer. Backend ne kodu ne de yükün içeriğini görür; eşleştirme anahtarı yalnızca bu
   tarayıcıda kalır.
4. Uygulama açıkken macOS'ta menü çubuğunda (Windows/Linux'ta tepside) çimen bloğu simgesi durur.
   Menüde durum satırı, **Siteyi aç** (bu tarayıcıyı da eşler) ve **Çık** vardır. Sunucu açıkken Çık
   önce dünyayı kaydedip yayınlar. Bellek/disk sınırı ve **MC Rota'yı kapat** sitedeki
   **Bilgisayarım** sayfasındadır (imzalı `settings`/`quit` komutları).
5. Uygulamanın `127.0.0.1:47615` portu yalnızca "aynı anda tek MC Rota" kilididir; sayfa sunmaz.

İndirilebilir uygulamalar `scripts/build-agent.sh <site-adresi>` ile `apps/web/public/indir/`
altına üretilir: macOS `.app` (Apple Silicon + Intel), konsol penceresi açmayan Windows `.exe`
ve Linux. Backend adresi ve anon anahtarı derlemeye gömülür.

Uygulama imzalı değildir. macOS ilk açılışta sağ tık → **Aç**, Windows ise **Ek bilgi → Yine de
çalıştır** ister. Geliştiriciler için eski komut satırı (`mcrota-agent setup/login/run`) testlerde
kullanılmaya devam eder.

## Arkadaşınla oynama

1. Panelde hesap aç ve kullanıcı adını seç. Arkadaşların seni bu adla bulur.
2. **Gruplarım** bölümünden grup kur. Grup sayfasında arkadaşlarını kullanıcı adlarıyla
   (tam eşleşme) davet et.
3. Arkadaşın kendi panelindeki **Bekleyen davetler** bölümünden daveti kabul eder. Kabul edene
   kadar grubu göremez.
4. Sunucu açmasını istediğin üyeye **Sunucu açabilir** yetkisini ver. Grup sahibi bu yetkiye
   zaten sahiptir.
5. İstersen **Sunucu profili ve modlar** bölümünden Minecraft sürümünü ve sunucu türünü seç,
   Modrinth'ten mod ekle. Zorunlu bağımlılıklar otomatik eklenir.
6. Sunucu sayfasında **Başlat**'a bas. Bilgisayarın bağlı değilse site adım adım gösterir;
   uygulama açılınca sunucu kendiliğinden başlar. Çıkan adresi (ör. `bore.pub:41234`)
   arkadaşlarınla paylaş: Minecraft'ta Çok Oyunculu → Sunucu Ekle.
7. **Konsol** sekmesinden `op OyuncuAdı` gibi komutları yazabilirsin. Bunu yalnızca sunucuyu
   açan kişi kendi tarayıcısından yapabilir; komutlar imzalıdır ve konsoldan `stop` engellenir.
8. Modlu sunucuda oyuncular **Mod paketini indir (.mrpack)** düğmesiyle aynı mod setini
   indirip Prism Launcher ya da Modrinth App ile içe aktarır.
9. Oyun bitince **Durdur**. Bir dahaki sefere sunucuyu başka bir üye
   açabilir ve dünya onun bilgisayarına otomatik gelir.

## Testler

```bash
pnpm lint && pnpm typecheck
pnpm test                                     # shared + entegrasyon + Playwright + go test
cd apps/agent
go test -tags mc  -v ./internal/mcserver/     # gerçek Fabric sunucusu, RAM sınırı, disk kotası
go test -tags net -v ./internal/tunnel/       # gerçek bore.pub tüneli
go test -tags e2e -v -timeout 40m ./e2e/      # 3 hesap + 3 ajan: devir, lease, imza, tünel, modlar
```

`-tags mc/net/e2e` testleri ve Playwright'taki uçtan uca test internet gerektirir (Mojang,
Fabric, Modrinth, Adoptium ve bore.pub). İndirilen dosyalar varsayılan olarak
`$TMPDIR/mcrota-test-cache` içinde önbelleklenir.

## Bilinen sınırlamalar

- **bore.pub kararsız:** Ücretsiz genel sunucu, oyuncu bağlantısı için gereken ikinci
  bağlantıyı ara sıra reddediyor (`could not connect to bore.pub:7835`). Ölçümde MC Rota'dan
  bağımsız bore testi 6 denemede 4 kez geçti. Ajan tüneli 4 kez dener, kopunca ya da hiç
  açılamazsa sunucu çalışırken dakikada bir yeniden açar. Oyuncu da bağlanamazsa yeniden
  denemelidir. Güvenilir kullanım için kendi bore sunucunu (`--tunnel`) öneriyorum.
- **P2P yalnızca tek makinede test edildi:** Testlerde iki ajan aynı bilgisayarda ayrı veri
  klasörleriyle çalıştı. Farklı ev ağlarındaki iki bilgisayar arasında WebRTC aktarımı
  denenmedi. Simetrik NAT arkasında yalnızca STUN yetmeyebilir. TURN sunucusu yoktur, çünkü
  bunun için ücretli ya da hesaplı bir servis gerekir.
- **Menü çubuğu simgesi macOS'ta cgo ister:** macOS sürümü Mac üzerinde clang ile derlenir
  (Windows ve Linux cgo'suz çapraz derlenir). Masaüstü oturumu olmayan Linux'ta simge yoktur.
- **Ajan zorla kapatılırsa** (çökme, `kill -9`) o oturumdaki dünya yayınlanmaz ve son başarılı
  sürüm geçerli kalır. Kalan Java ve tünel süreçleri ajan yeniden açılınca kapatılır.
- NeoForge ve Forge kurulumu gerçek indirmeyle doğrulandı (bkz. proje notu). Forge'un sürüm
  listesi tarayıcıdan okunamadığı için Forge loader sürümünü ilk host olan ajan sabitler.
