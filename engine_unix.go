//go:build darwin || linux

package main

import (
	"local/ai-image-marker/internal/marker"
	"os"
	"path/filepath"
	"runtime"
)

func prepareEngine(_ string) (marker.Engine, func(), error) {
	exe, err := os.Executable()
	if err != nil {
		return marker.Engine{}, nil, err
	}
	dir := filepath.Dir(exe)
	if runtime.GOOS == "darwin" {
		dir = filepath.Join(dir, "..", "Resources")
	}
	script := filepath.Join(dir, "exiftool", "exiftool")
	if _, err = os.Stat(script); err != nil {
		return marker.Engine{}, nil, err
	}
	return marker.Engine{Executable: "/usr/bin/perl", Prefix: []string{script}}, func() {}, nil
}
