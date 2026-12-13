package agent

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Ajan çökerse ya da zorla kapatılırsa başlattığı Java ve bore süreçleri sahipsiz
// kalabilir. PID'leri sunucu klasörüne yazılır; ajan açılışta bunları kapatır.
const (
	serverPidFile = ".mcrota-server.pid"
	tunnelPidFile = ".mcrota-tunnel.pid"
)

func (a *Agent) writePid(dir, name string, pid int) {
	if err := os.WriteFile(filepath.Join(dir, name), []byte(strconv.Itoa(pid)), 0o644); err != nil {
		a.Logf("Uyarı: süreç kaydı yazılamadı, ajan çökerse süreç (pid %d) elle kapatılmalı: %v", pid, err)
	}
}

func removePid(dir, name string) { os.Remove(filepath.Join(dir, name)) }

// killStale önceki çalıştırmadan kalan süreçleri sonlandırır. Yalnızca komut satırı
// ajanın önbellek klasöründeki java/bore'u gösteren süreçlere dokunulur (PID yeniden
// kullanılmış olabilir).
func (a *Agent) killStale() {
	files, _ := filepath.Glob(filepath.Join(a.store.Root, "groups", "*", "server", ".mcrota-*.pid"))
	for _, f := range files {
		raw, err := os.ReadFile(f)
		os.Remove(f)
		if err != nil {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
		if err != nil || pid <= 1 {
			continue
		}
		if cmd := commandLine(pid); cmd != "" && strings.Contains(cmd, a.cache) {
			a.Logf("Önceki çalıştırmadan kalan süreç kapatılıyor (pid %d)", pid)
			killPid(pid)
		}
	}
}
