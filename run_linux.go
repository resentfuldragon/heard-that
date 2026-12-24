package main

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

func quiet(*exec.Cmd) {}

// lowPriority lets everything else on the PC go first. Linux counts threads one by
// one; those started later take after the one that starts them.
func lowPriority() {
	list, _ := os.ReadDir("/proc/self/task")
	for _, t := range list {
		if id, err := strconv.Atoi(t.Name()); err == nil {
			syscall.Setpriority(syscall.PRIO_PROCESS, id, 12)
		}
	}
}

func freeSpace(dir string) (uint64, bool) {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0, false
	}
	return st.Bavail * uint64(st.Bsize), true
}

func isDiskFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}
