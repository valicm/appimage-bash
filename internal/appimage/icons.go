package appimage

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Newer appimagetool requires a raster .DirIcon. Keep the requested SVG for
// desktop integration, but prefer the vendor's companion PNG for thumbnails.
func installIcons(ctx context.Context, appdir, name, source string) error {
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	ext := strings.ToLower(filepath.Ext(source))
	if err := os.WriteFile(filepath.Join(appdir, name+ext), data, 0644); err != nil {
		return err
	}
	theme := "128x128"
	if ext == ".svg" {
		theme = "scalable"
	}
	iconDir := filepath.Join(appdir, "usr/share/icons/hicolor", theme, "apps")
	if err := os.MkdirAll(iconDir, 0755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(iconDir, name+ext), data, 0644); err != nil {
		return err
	}
	raster := filepath.Join(appdir, name+ext)
	if ext == ".svg" {
		raster = filepath.Join(appdir, name+".png")
		companion := strings.TrimSuffix(source, filepath.Ext(source)) + ".png"
		png, err := os.ReadFile(companion)
		if err == nil {
			err = os.WriteFile(raster, png, 0644)
		} else if os.IsNotExist(err) {
			err = rasterizeSVG(ctx, source, raster)
		}
		if err != nil {
			return err
		}
	}
	data, err = os.ReadFile(raster)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return fmt.Errorf("empty raster icon %q", raster)
	}
	return os.WriteFile(filepath.Join(appdir, ".DirIcon"), data, 0644)
}

func rasterizeSVG(ctx context.Context, source, destination string) error {
	for _, tool := range []string{"rsvg-convert", "magick", "convert"} {
		binary, err := exec.LookPath(tool)
		if err != nil {
			continue
		}
		// Set the SVG background before reading it in ImageMagick.
		args := []string{"-background", "none", source, "-resize", "256x256", destination}
		if tool == "rsvg-convert" {
			args = []string{"--width", "256", "--height", "256", "--output", destination, source}
		}
		output, err := exec.CommandContext(ctx, binary, args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("rasterize SVG with %s: %w: %s", tool, err, strings.TrimSpace(string(output)))
		}
		return nil
	}
	return fmt.Errorf("SVG icon %q has no companion PNG; use version_icon with a PNG, or install rsvg-convert or ImageMagick to create .DirIcon", source)
}
