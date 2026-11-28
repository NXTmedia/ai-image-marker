package main

import (
	"local/ai-image-marker/internal/marker"
	"os"
	"os/exec"
	"syscall"
)

func prepareEngine(root string) (marker.Engine, func(), error) {
	path, dir, err := unpackTool(root)
	return marker.Engine{Executable: path, PrepareCommand: func(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} }}, func() { os.RemoveAll(dir) }, err
}
