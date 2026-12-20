package scheduler

import (
	"strconv"
	"strings"
)

func isDeadCLILease(owner string) bool {
	pidText, ok := strings.CutPrefix(owner, "cli:")
	if !ok {
		return false
	}
	pid, err := strconv.Atoi(pidText)
	return err != nil || pid < 1 || !processExists(pid)
}
