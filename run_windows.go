package main

import (
	"errors"
	"os/exec"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var kernel32 = windows.NewLazySystemDLL("kernel32.dll")

// quiet keeps a console window from flashing up.
func quiet(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

// lowPriority lets everything else on the PC go first, and keeps a plugged-in PC
// from going to sleep halfway through.
func lowPriority() {
	windows.SetPriorityClass(windows.CurrentProcess(), windows.BELOW_NORMAL_PRIORITY_CLASS)
	const systemRequired, continuous = 1, 0x80000000
	var power struct {
		plugged, battery, percent, saver byte
		left, full                       uint32
	}
	if r, _, _ := kernel32.NewProc("GetSystemPowerStatus").Call(uintptr(unsafe.Pointer(&power))); r != 0 && power.plugged == 1 {
		runtime.LockOSThread() // the request lasts as long as this thread
		kernel32.NewProc("SetThreadExecutionState").Call(continuous | systemRequired)
	}
	// Some workstation processors have extra maths instructions that the speech
	// engine uses but that Windows only allows once asked.
	if p := kernel32.NewProc("EnableProcessOptionalXStateFeatures"); p.Find() == nil {
		const amxTiles = 1 << 18
		p.Call(amxTiles)
	}
}

func freeSpace(dir string) (free uint64, ok bool) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, false
	}
	return free, windows.GetDiskFreeSpaceEx(p, &free, nil, nil) == nil
}

func isDiskFull(err error) bool {
	return errors.Is(err, windows.ERROR_DISK_FULL) || errors.Is(err, windows.ERROR_HANDLE_DISK_FULL)
}
