package main

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

func openLibraries(dir string) (uintptr, error) {
	const flags = windows.LOAD_LIBRARY_SEARCH_SYSTEM32 | windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR
	if _, err := windows.LoadLibraryEx(filepath.Join(dir, "onnxruntime.dll"), 0, flags); err != nil {
		return 0, err
	}
	h, err := windows.LoadLibraryEx(filepath.Join(dir, "sherpa-onnx-c-api.dll"), 0, flags)
	return uintptr(h), err
}

func symbol(h uintptr, name string) (uintptr, error) {
	return windows.GetProcAddress(windows.Handle(h), name)
}
