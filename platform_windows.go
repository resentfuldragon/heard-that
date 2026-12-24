//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modole32             = windows.NewLazySystemDLL("ole32.dll")
	procCoCreateInstance = modole32.NewProc("CoCreateInstance")
	mainWindow           atomic.Uintptr
)

type spot struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func listSpots() []spot {
	out := []spot{}
	for _, f := range []struct {
		name string
		id   *windows.KNOWNFOLDERID
	}{
		{"Downloads", windows.FOLDERID_Downloads}, {"Pictures", windows.FOLDERID_Pictures},
		{"Videos", windows.FOLDERID_Videos}, {"Documents", windows.FOLDERID_Documents},
		{"Desktop", windows.FOLDERID_Desktop}, {"Music", windows.FOLDERID_Music},
	} {
		if p, err := windows.KnownFolderPath(f.id, 0); err == nil {
			if _, err := os.Stat(p); err == nil {
				out = append(out, spot{f.name, p})
			}
		}
	}
	return out
}

func documentsDir() string {
	p, _ := windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
	return p
}

func dataDir() string {
	p, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		p = os.Getenv("LOCALAPPDATA")
	}
	return filepath.Join(p, "Heard That")
}

// lockData makes sure only one copy of the app works in the data folder.
func lockData(dir string) bool {
	p, err := windows.UTF16PtrFromString(filepath.Join(dir, "lock"))
	if err != nil {
		return true
	}
	// Not shared with anyone, and gone when the app ends, however it ends.
	_, err = windows.CreateFile(p, windows.GENERIC_WRITE, 0, nil, windows.CREATE_ALWAYS, windows.FILE_FLAG_DELETE_ON_CLOSE, 0)
	return !errors.Is(err, windows.ERROR_SHARING_VIOLATION)
}

// onShellThread runs f on a thread set up for Windows shell calls.
func onShellThread(f func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread() // never unlocked: the thread ends with this goroutine
		if windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE) == nil {
			defer windows.CoUninitialize()
		}
		f()
	}()
	<-done
}

func explorer(args string) error {
	c := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "explorer.exe"))
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: "explorer.exe " + args}
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

func reveal(path string) error { return explorer(`/select,"` + path + `"`) }

func openFile(path string) error {
	u, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	onShellThread(func() { err = windows.ShellExecute(0, nil, u, nil, nil, windows.SW_SHOWNORMAL) })
	return err
}

func hasPicker() bool { return true }

type comObj struct{ vtbl *[32]uintptr }

func (o *comObj) call(i int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(o.vtbl[i], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return r
}

func pickFolder() (path string, err error) {
	onShellThread(func() {
		clsid := windows.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
		iid := windows.GUID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
		var dlg *comObj
		if r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsid)), 0, 1,
			uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&dlg))); r != 0 || dlg == nil {
			err = errors.New("could not open the folder picker")
			return
		}
		defer dlg.call(2)
		const pickFolders, forceFileSystem = 0x20, 0x40
		dlg.call(9, pickFolders|forceFileSystem)
		title, _ := windows.UTF16PtrFromString("Choose a folder to listen to")
		dlg.call(17, uintptr(unsafe.Pointer(title)))
		if dlg.call(3, mainWindow.Load()) != 0 {
			return // cancelled
		}
		var item *comObj
		if dlg.call(20, uintptr(unsafe.Pointer(&item))) != 0 || item == nil {
			return
		}
		defer item.call(2)
		var s *uint16
		if item.call(5, 0x80058000, uintptr(unsafe.Pointer(&s))) == 0 && s != nil {
			path = windows.UTF16PtrToString(s)
			windows.CoTaskMemFree(unsafe.Pointer(s))
		}
	})
	return
}
