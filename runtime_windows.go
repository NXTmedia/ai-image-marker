package main

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

//go:embed assets/exiftool-windows.zip
var toolArchive []byte

func unpackTool(root string) (path, dir string, err error) {
	dir, err = os.MkdirTemp(root, "runtime-")
	if err != nil {
		return
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dir)
		}
	}()
	z, er := zip.NewReader(bytes.NewReader(toolArchive), int64(len(toolArchive)))
	if er != nil {
		err = er
		return
	}
	for _, entry := range z.File {
		name := filepath.FromSlash(entry.Name)
		target := filepath.Join(dir, name)
		rel, er := filepath.Rel(dir, target)
		if er != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(name) {
			err = fmt.Errorf("invalid bundled path")
			return
		}
		if entry.FileInfo().IsDir() {
			err = os.MkdirAll(target, 0700)
			if err != nil {
				return
			}
			continue
		}
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return
		}
		in, er := entry.Open()
		if er != nil {
			err = er
			return
		}
		out, er := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if er != nil {
			in.Close()
			err = er
			return
		}
		_, err = io.Copy(out, in)
		in.Close()
		cerr := out.Close()
		if err == nil {
			err = cerr
		}
		if err != nil {
			return
		}
		if entry.Name == "exiftool.exe" {
			path = target
		}
	}
	if path == "" {
		err = fmt.Errorf("bundled ExifTool is missing")
	}
	return
}
