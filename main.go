package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	wr "github.com/wailsapp/wails/v2/pkg/runtime"
	"local/ai-image-marker/internal/desktop"
	"local/ai-image-marker/internal/marker"
)

//go:embed ui
var assets embed.FS

type App struct {
	initial    sync.Once
	ctx        context.Context
	controller *desktop.Controller
	active     atomic.Int32
}
type Request struct {
	ID          int                 `json:"id"`
	Paths       []string            `json:"paths"`
	Settings    marker.Settings     `json:"settings"`
	Preferences desktop.Preferences `json:"preferences"`
	Name        string              `json:"name"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	config, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	root := filepath.Join(config, "AIImageMarker")
	if err = os.MkdirAll(root, 0700); err != nil {
		return err
	}
	engine, clean, err := prepareEngine(root)
	if err != nil {
		return err
	}
	defer clean()
	controller, err := desktop.New(root, engine)
	if err != nil {
		return err
	}
	app := &App{controller: controller}
	ui, err := fs.Sub(assets, "ui")
	if err != nil {
		return err
	}
	return wails.Run(&options.App{Title: "AI Image Marker", Width: 1280, Height: 820, MinWidth: 820, MinHeight: 600,
		BackgroundColour: options.NewRGB(16, 16, 24), AssetServer: &assetserver.Options{Assets: ui},
		DragAndDrop: &options.DragAndDrop{EnableFileDrop: true}, Bind: []interface{}{app},
		OnStartup: func(ctx context.Context) { app.ctx = ctx; controller.Notify = func() { wr.EventsEmit(ctx, "changed") } },
		OnBeforeClose: func(ctx context.Context) bool {
			if controller.Busy() || app.active.Load() > 0 {
				wr.EventsEmit(ctx, "working")
				return true
			}
			return false
		},
	})
}
func (a *App) Host(action string, r Request) (any, error) {
	c := a.controller
	switch action {
	case "ready":
		a.initial.Do(func() {
			if len(os.Args) > 1 {
				go c.Add(os.Args[1:])
			}
		})
		return c.Snapshot(), nil
	case "state":
		return c.Snapshot(), nil
	case "add":
		c.Add(r.Paths)
		return nil, nil
	case "browse":
		paths, err := wr.OpenMultipleFilesDialog(a.ctx, wr.OpenDialogOptions{Title: "Add images", Filters: []wr.FileFilter{{DisplayName: "Images", Pattern: "*.jpg;*.jpeg;*.png;*.tif;*.tiff;*.webp"}}})
		if err == nil && len(paths) > 0 {
			c.Add(paths)
		}
		return nil, err
	case "thumbnail":
		i, err := c.Item(r.ID)
		return i.Thumb, err
	case "start":
		return nil, c.Start()
	case "stop":
		c.Stop()
		return nil, nil
	case "remove":
		return nil, c.Remove(r.ID)
	case "settings":
		return nil, c.SaveSettings(r.Settings)
	case "preferences":
		err := c.SavePreferences(r.Preferences)
		if err == nil && r.Preferences.Automatic && c.Ready() > 0 && !c.Busy() {
			err = c.Start()
		}
		return nil, err
	case "marking":
		a.active.Add(1)
		defer a.active.Add(-1)
		return c.CurrentMarking(r.ID)
	case "inspect":
		a.active.Add(1)
		defer a.active.Add(-1)
		return c.Inspect(r.ID)
	case "history":
		return c.History()
	case "report":
		return c.ReadReport(r.Name)
	case "folder":
		p, err := c.Path(r.ID)
		if err != nil {
			return nil, err
		}
		return nil, openFolder(filepath.Dir(p))
	case "logs":
		p, err := c.LogsDir()
		if err != nil {
			return nil, err
		}
		return nil, openFolder(p)
	case "export":
		if c.Busy() {
			return nil, errors.New("wait for the batch to finish before exporting")
		}
		p, err := wr.SaveFileDialog(a.ctx, wr.SaveDialogOptions{Title: "Export report", DefaultFilename: "AI Image Marker report.csv", Filters: []wr.FileFilter{{DisplayName: "CSV report", Pattern: "*.csv"}}})
		if err != nil || p == "" {
			return nil, err
		}
		if !strings.EqualFold(filepath.Ext(p), ".csv") {
			return nil, errors.New("choose a name ending in .csv")
		}
		return p, c.ExportCSV(p)
	}
	return nil, fmt.Errorf("unknown action %q", action)
}
func openFolder(path string) error {
	opener := map[string]string{"windows": "explorer.exe", "darwin": "/usr/bin/open", "linux": "xdg-open"}[runtime.GOOS]
	cmd := exec.Command(opener, path)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
