package main

import (
	"path/filepath"

	"github.com/ebitengine/purego"
)

func openLibraries(dir string) (uintptr, error) {
	if _, err := purego.Dlopen(filepath.Join(dir, "libonnxruntime.so"), purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
		return 0, err
	}
	return purego.Dlopen(filepath.Join(dir, "libsherpa-onnx-c-api.so"), purego.RTLD_NOW|purego.RTLD_GLOBAL)
}

func symbol(h uintptr, name string) (uintptr, error) { return purego.Dlsym(h, name) }
