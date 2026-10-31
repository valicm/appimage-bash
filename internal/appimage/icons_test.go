package appimage

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRasterDirIcon(t *testing.T) {
	for _, mode := range []string{"png", "companion", "convert", "missing-renderer"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			appdir := filepath.Join(dir, "AppDir")
			os.Mkdir(appdir, 0755)
			var raster bytes.Buffer
			if err := png.Encode(&raster, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
				t.Fatal(err)
			}
			source := filepath.Join(dir, "vendor.svg")
			os.WriteFile(source, []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><rect width="16" height="16" fill="blue"/></svg>`), 0644)
			switch mode {
			case "png":
				source = filepath.Join(dir, "vendor.png")
				os.WriteFile(source, raster.Bytes(), 0644)
			case "companion":
				os.WriteFile(filepath.Join(dir, "vendor.png"), raster.Bytes(), 0644)
				t.Setenv("PATH", t.TempDir())
			case "convert":
				tools := t.TempDir()
				t.Setenv("PATH", tools)
				fixture := filepath.Join(dir, "fixture.png")
				os.WriteFile(fixture, raster.Bytes(), 0644)
				os.WriteFile(filepath.Join(tools, "rsvg-convert"), []byte("#!/bin/sh\nexec /bin/cp -- "+shellQuote(fixture)+" \"$6\"\n"), 0755)
			case "missing-renderer":
				t.Setenv("PATH", t.TempDir())
			}
			err := installIcons(context.Background(), appdir, "Phpstorm", source)
			if mode == "missing-renderer" {
				if err == nil || !strings.Contains(err.Error(), "install rsvg-convert") {
					t.Fatalf("missing diagnostic: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"Phpstorm.png", ".DirIcon"} {
				data, err := os.ReadFile(filepath.Join(appdir, name))
				if err != nil || !bytes.Equal(data, raster.Bytes()) {
					t.Fatalf("invalid %s: %v", name, err)
				}
			}
			if mode != "png" {
				if _, err := os.Stat(filepath.Join(appdir, "usr/share/icons/hicolor/scalable/apps/Phpstorm.svg")); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
