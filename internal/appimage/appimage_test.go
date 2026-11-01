package appimage

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T, entries []*tar.Header, bodies []string) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for i, h := range entries {
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(bodies[i]))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(bodies[i])); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func TestArchiveConfinement(t *testing.T) {
	for _, name := range []string{"../escape", "/absolute", "root/../../escape"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			archive := filepath.Join(dir, "archive")
			os.WriteFile(archive, fixture(t, []*tar.Header{{Name: name, Mode: 0755, Typeflag: tar.TypeReg}}, []string{"bad"}), 0600)
			dest := filepath.Join(dir, "dest")
			os.Mkdir(dest, 0755)
			if err := extract(archive, dest); err == nil {
				t.Fatal("accepted traversal")
			}
		})
	}
	for _, target := range []string{"../../outside", "/tmp/outside"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			archive := filepath.Join(dir, "archive")
			os.WriteFile(archive, fixture(t, []*tar.Header{{Name: "root/link", Typeflag: tar.TypeSymlink, Linkname: target}}, []string{""}), 0600)
			dest := filepath.Join(dir, "dest")
			os.Mkdir(dest, 0755)
			if err := extract(archive, dest); err == nil {
				t.Fatal("accepted escaping symlink")
			}
		})
	}
}
func TestDesktopMainSection(t *testing.T) {
	m := desktop([]byte("[Desktop Entry]\nName=VSCode\nExec=code --unity-launch %F\n[Desktop Action new]\nName=New Window\nExec=code --new-window %F\n"))
	if m["Name"] != "VSCode" || m["Exec"] != "code --unity-launch %F" {
		t.Fatal(m)
	}
}
func TestVersions(t *testing.T) {
	for _, data := range []string{`{"version":"1.2.3"}`, "name=dbeaver\nversion=1.2.3\n"} {
		v, err := version(context.Background(), []byte(data), "")
		if err != nil || v != "1.2.3" {
			t.Fatalf("%q %v", v, err)
		}
	}
	if _, err := version(context.Background(), []byte("{}"), ""); err == nil {
		t.Fatal("accepted empty version")
	}
	v, err := version(context.Background(), []byte("a=1.2.3"), "sed 's/a=//' | tr -d '\\n'")
	if err != nil || v != "1.2.3" {
		t.Fatalf("legacy pipeline: %s %v", v, err)
	}
}
func TestPackagingAndVersionChecks(t *testing.T) {
	for _, mode := range []string{"build", "same", "missing", "api-error", "only", "inline", "inline-header"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			for _, key := range []string{"INPUT_DESKTOP_ENTRY", "INPUT_VERSION_URL", "INPUT_VERSION_FILE", "INPUT_VERSION_ICON", "INPUT_VERSION_BASH", "INPUT_VERSION_DIRECTORY", "INPUT_VERSION_CHECK", "INPUT_VERSION_ONLY", "GH_TOKEN", "GITHUB_TOKEN"} {
				t.Setenv(key, "")
			}
			archive := fixture(t, []*tar.Header{{Name: "root/bin/run", Mode: 0755, Typeflag: tar.TypeReg}, {Name: "root/product-info.json", Mode: 0644, Typeflag: tar.TypeReg}, {Name: "root/app.icon.svg", Mode: 0644, Typeflag: tar.TypeReg}, {Name: "root/app.icon.png", Mode: 0644, Typeflag: tar.TypeReg}}, []string{"#!/bin/sh\nprintf '%s\\n' \"$@\"\n", `{"version":"1.2.3"}`, "<svg/>", "png fixture"})
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/source" {
					w.Write(archive)
					return
				}
				requests++
				if mode == "api-error" {
					w.WriteHeader(403)
					return
				}
				if mode == "missing" {
					w.WriteHeader(404)
					return
				}
				fmt.Fprint(w, `{"name":"Example App AppImage 1.2.3","tag_name":"latest"}`)
			}))
			defer server.Close()
			t.Setenv("INPUT_VERSION_URL", server.URL+"/source")
			t.Setenv("INPUT_VERSION_FILE", "product-info.json")
			t.Setenv("INPUT_VERSION_ICON", "app.icon.svg")
			t.Setenv("INPUT_VERSION_DIRECTORY", "opt/example")
			t.Setenv("GITHUB_REPOSITORY", "owner/repo")
			t.Setenv("GITHUB_API_URL", server.URL)
			t.Setenv("GITHUB_ENV", filepath.Join(dir, "env"))
			t.Setenv("GITHUB_OUTPUT", filepath.Join(dir, "output"))
			os.WriteFile("app.desktop", []byte("[Desktop Entry]\nName=Example App\nExec=run --example %F\nIcon=example\nVersionUrl=private\n"), 0644)
			os.WriteFile("app-url.desktop", []byte("[Desktop Entry]\nName=URL\nExec=run %u\nIcon=example\n"), 0644)
			os.Mkdir("dist", 0755)
			os.WriteFile("dist/keep", []byte("keep"), 0644)
			tool := filepath.Join(dir, "tool")
			os.WriteFile(tool, []byte("#!/bin/sh\nset -eu\ncp -a \"$3\" captured\nfor arg do output=$arg; done\nprintf image > \"$output\"\n"), 0755)
			args := []string{"--appimagetool", tool}
			if mode != "build" && !strings.HasPrefix(mode, "inline") {
				args = append(args, "--check", "verify")
			}
			if mode == "only" {
				args = append(args, "--version-only")
			}
			if strings.HasPrefix(mode, "inline") {
				os.Remove("app.desktop")
				entry := "Name=Example App\nExec=run --example %F\nIcon=example\nComment=Inline configuration\n"
				if mode == "inline-header" {
					args = append(args, "--desktop-entry", "[Desktop Entry]\n"+entry)
				} else {
					t.Setenv("INPUT_DESKTOP_ENTRY", entry)
				}
			}
			err := Run(context.Background(), args)
			if mode == "api-error" {
				if err == nil {
					t.Fatal("ignored API failure")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if mode == "build" || mode == "missing" || strings.HasPrefix(mode, "inline") {
				out, err := exec.Command("captured/AppRun", "file with spaces").Output()
				if err != nil || string(out) != "--example\nfile with spaces\n" {
					t.Fatalf("launcher: %s %v", out, err)
				}
				desktopFiles := []string{"Example App.desktop", "Example App-url.desktop"}
				if strings.HasPrefix(mode, "inline") {
					desktopFiles = desktopFiles[:1]
					if _, err := os.Stat("captured/Example App-url.desktop"); !os.IsNotExist(err) {
						t.Fatal("inline mode copied unrelated desktop")
					}
					d, _ := os.ReadFile("captured/Example App.desktop")
					if !strings.Contains(string(d), "Type=Application") || !strings.Contains(string(d), "Comment=Inline configuration") {
						t.Fatalf("inline fields missing: %s", d)
					}
				}
				for _, file := range desktopFiles {
					d, err := os.ReadFile(filepath.Join("captured", file))
					if err != nil || !strings.Contains(string(d), "X-AppImage-Version=1.2.3") || strings.Contains(string(d), "VersionUrl=") {
						t.Fatalf("desktop: %s %v", d, err)
					}
				}
				if _, err := os.Stat("dist/Example_App-x86_64.AppImage"); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := os.Stat("captured"); !os.IsNotExist(err) {
					t.Fatal("unexpected build")
				}
			}
			if mode != "build" && !strings.HasPrefix(mode, "inline") && requests != 1 {
				t.Fatal("release lookup missing")
			}
			if _, err := os.Stat("dist/keep"); err != nil {
				t.Fatal("removed unrelated artifact")
			}
			d, _ := os.ReadFile("output")
			if !strings.Contains(string(d), "app_version=1.2.3") {
				t.Fatal(string(d))
			}
		})
	}
}

func TestArchiveLinkChainEscape(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "dest")
	os.Mkdir(dest, 0755)
	archive := filepath.Join(dir, "archive")
	data := fixture(t, []*tar.Header{
		{Name: "root/a", Typeflag: tar.TypeSymlink, Linkname: "."},
		{Name: "root/b", Typeflag: tar.TypeSymlink, Linkname: "a/../outside"},
	}, []string{"", ""})
	os.WriteFile(archive, data, 0600)
	if err := extract(archive, dest); err == nil {
		t.Fatal("accepted escaping link chain")
	}
}

func TestDownloadRestartsOriginalRedirect(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/original":
			attempts++
			if attempts == 1 {
				http.Redirect(w, r, "/broken", 302)
			} else {
				http.Redirect(w, r, "/working", 302)
			}
		case "/broken":
			w.WriteHeader(503)
		case "/working":
			fmt.Fprint(w, "complete")
		}
	}))
	defer server.Close()
	file := filepath.Join(t.TempDir(), "download")
	if err := download(context.Background(), server.URL+"/original", file); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(file)
	if attempts != 2 || string(data) != "complete" {
		t.Fatalf("attempts %d, data %s", attempts, data)
	}
}

func TestZipExtraction(t *testing.T) {
	for _, unsafe := range []bool{false, true} {
		t.Run(fmt.Sprint(unsafe), func(t *testing.T) {
			dir := t.TempDir()
			var data bytes.Buffer
			z := zip.NewWriter(&data)
			name := "root/bin/run"
			if unsafe {
				name = "../outside"
			}
			h := &zip.FileHeader{Name: name, Method: zip.Deflate}
			h.SetMode(0755)
			w, err := z.CreateHeader(h)
			if err != nil {
				t.Fatal(err)
			}
			w.Write([]byte("executable"))
			z.Close()
			archive := filepath.Join(dir, "archive")
			os.WriteFile(archive, data.Bytes(), 0600)
			dest := filepath.Join(dir, "dest")
			os.Mkdir(dest, 0755)
			err = extract(archive, dest)
			if unsafe {
				if err == nil {
					t.Fatal("accepted ZIP traversal")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			st, err := os.Stat(filepath.Join(dest, "bin/run"))
			if err != nil || st.Mode().Perm() != 0755 {
				t.Fatalf("mode not preserved: %v %v", st, err)
			}
		})
	}
}

func TestFindVendorLauncher(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "app"), 0755)
	os.WriteFile(filepath.Join(root, "app/Postman"), []byte("binary"), 0755)
	os.Symlink("app/Postman", filepath.Join(root, "Postman"))
	for _, name := range []string{"Postman", "app/Postman"} {
		got, err := find(root, name)
		if err != nil || got != filepath.Join(root, name) {
			t.Fatalf("find %s = %s, %v", name, got, err)
		}
	}
	// Duplicate basenames without an exact entry remain ambiguous.
	os.MkdirAll(filepath.Join(root, "other"), 0755)
	os.WriteFile(filepath.Join(root, "app/icon.png"), []byte("a"), 0644)
	os.WriteFile(filepath.Join(root, "other/icon.png"), []byte("b"), 0644)
	if _, err := find(root, "icon.png"); err == nil {
		t.Fatal("accepted ambiguous icon")
	}
	if _, err := find(root, "../outside"); err == nil {
		t.Fatal("accepted escaping path")
	}
}

func TestCollectZsyncMovesStrayControlFile(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	out := filepath.Join(work, "dist")
	if err := os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(out, "Demo-x86_64.AppImage")
	if err := collectZsync(output, true); err == nil {
		t.Fatal("published without zsync metadata")
	}
	if err := collectZsync(output, false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("Demo-x86_64.AppImage.zsync", []byte("zsync"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := collectZsync(output, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(output + ".zsync"); err != nil {
		t.Fatal(err)
	}
}
