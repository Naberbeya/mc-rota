package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"runtime"
	"time"

	"fyne.io/systray"
)

// trayEnabled menü çubuğu (Windows/Linux'ta tepsi) simgesinin kullanılıp kullanılmayacağı.
// Simge macOS'ta uygulamanın olay döngüsünü de çalıştırır: onsuz macOS uygulamayı
// "yanıt vermiyor" sayar ve "Çık" isteklerine cevap verilemez.
func trayEnabled() bool {
	if os.Getenv("MCROTA_NO_TRAY") != "" {
		return false
	}
	// Masaüstü oturumu olmayan Linux'ta (sunucu, CI) tepsi yok.
	if runtime.GOOS == "linux" && os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		return false
	}
	return true
}

// runTray ana iş parçacığında olay döngüsünü çalıştırır; systray.Quit ile döner.
// Sistemin kendi "Çık" isteği (macOS: Dock/Etkinlik Monitörü/oturum kapatma) onExit'ten geçer.
func (a *app) runTray() {
	systray.Run(a.trayReady, func() {
		a.requestQuit("işletim sisteminin Çık isteği")
		a.shutdown()
	})
}

func (a *app) trayReady() {
	if runtime.GOOS == "windows" {
		systray.SetIcon(icoWrap(iconPNG))
	} else {
		systray.SetIcon(iconPNG)
	}
	systray.SetTooltip("MC Rota")
	status := systray.AddMenuItem("MC Rota açılıyor…", "")
	status.Disable()
	systray.AddSeparator()
	site := systray.AddMenuItem("Siteyi aç", "Sunucular, ayarlar ve bu bilgisayarın bağlantısı sitede")
	systray.AddSeparator()
	quit := systray.AddMenuItem("Çık", "MC Rota'yı kapatır")

	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		lastStatus, lastQuit := "", ""
		for {
			text, hosting := a.statusText()
			if text != lastStatus {
				status.SetTitle(text)
				lastStatus = text
			}
			q := "Çık"
			if a.closing.Load() {
				q = "Kapanıyor…"
			} else if hosting {
				q = "Sunucuyu kaydet ve çık"
			}
			if q != lastQuit {
				quit.SetTitle(q)
				lastQuit = q
			}
			select {
			case <-site.ClickedCh:
				a.openSite()
			case <-quit.ClickedCh:
				quit.Disable()
				a.requestQuit("menüden Çık")
			case <-t.C:
			}
		}
	}()
}

// statusText menüdeki durum satırı; ikinci değer sunucunun bu bilgisayarda açık olup olmadığı.
func (a *app) statusText() (string, bool) {
	if a.closing.Load() {
		return "Kaydediliyor ve kapanıyor…", false
	}
	if _, ok := a.configured(); !ok {
		a.mu.Lock()
		pl := a.link
		a.mu.Unlock()
		if pl != nil && !pl.expired.Load() {
			return "Bağlanmayı bekliyor: sitede şifreni yaz", false
		}
		return "Bağlı değil: Siteyi aç ile bağla", false
	}
	a.mu.Lock()
	ag, lastErr := a.ag, a.lastErr
	a.mu.Unlock()
	if ag != nil {
		switch state, addr := ag.HostState(); state {
		case "starting":
			return "Sunucu açılıyor…", true
		case "running":
			return "Sunucu açık: " + addr, true
		case "stopping":
			return "Sunucu kapanıyor, dünya kaydediliyor…", true
		}
	}
	if lastErr != "" || !a.running() {
		return "Bağlantı sorunu: Siteyi aç", false
	}
	return "Hazır: sunucuyu siteden aç", false
}

// iconPNG menü çubuğu simgesi: 32×32 çimen bloğu (macOS 16 pt'ye ölçekler).
var iconPNG = func() []byte {
	const n = 32
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	grass := []color.NRGBA{{0x5d, 0xa1, 0x30, 255}, {0x4b, 0x8a, 0x26, 255}, {0x6f, 0xb8, 0x3c, 255}}
	dirt := []color.NRGBA{{0x86, 0x5c, 0x3a, 255}, {0x6e, 0x4a, 0x2e, 255}, {0x9a, 0x6c, 0x45, 255}}
	edge := [8]int{11, 13, 10, 12, 11, 14, 10, 12} // çimenin düzensiz alt kenarı (4 px'lik sütunlar)
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			v := (x/4*7 + y/4*13) % 3 // 4×4 "piksel" doku
			if y < edge[x/4] {
				img.Set(x, y, grass[v])
			} else {
				img.Set(x, y, dirt[v])
			}
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}()

// icoWrap PNG'yi Windows tepsisinin istediği .ico kabına koyar (Vista+ PNG gömülü ICO).
func icoWrap(p []byte) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, [3]uint16{0, 1, 1})                // ayrılmış, tür (simge), adet
	b.Write([]byte{32, 32, 0, 0})                                            // genişlik, yükseklik, renk, ayrılmış
	binary.Write(&b, binary.LittleEndian, [2]uint16{1, 32})                  // düzlem, bit derinliği
	binary.Write(&b, binary.LittleEndian, [2]uint32{uint32(len(p)), 6 + 16}) // boyut, başlangıç
	b.Write(p)
	return b.Bytes()
}
