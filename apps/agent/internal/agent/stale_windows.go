//go:build windows

package agent

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
)

func commandLine(pid int) string {
	out, err := exec.Command("wmic", "process", "where", "ProcessId="+strconv.Itoa(pid), "get", "ExecutablePath", "/value").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func killPid(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}
