package config

import (
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

// TotalRAMMB bu bilgisayarın toplam belleğini döndürür (bilinmiyorsa 0).
func TotalRAMMB() int {
	switch runtime.GOOS {
	case "darwin":
		out, err := exec.Command("/usr/sbin/sysctl", "-n", "hw.memsize").Output()
		if err != nil {
			return 0
		}
		n, _ := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
		return int(n / 1024 / 1024)
	case "linux":
		out, err := exec.Command("/usr/bin/awk", "/MemTotal/ {print $2}", "/proc/meminfo").Output()
		if err != nil {
			return 0
		}
		n, _ := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
		return int(n / 1024)
	}
	return 0
}
