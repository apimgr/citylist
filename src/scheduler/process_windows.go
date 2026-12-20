//go:build windows

package scheduler

import (
	"os/exec"
	"strconv"
	"strings"
)

func processExists(pid int) bool {
	output, err := exec.Command("tasklist", "/FI", "PID eq "+strconv.Itoa(pid), "/FO", "CSV", "/NH").Output()
	return err == nil && strings.Contains(string(output), `"`+strconv.Itoa(pid)+`"`)
}
