package appimage

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func desktop(data []byte) map[string]string {
	values := map[string]string{}
	active := false
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			active = line == "[Desktop Entry]"
			continue
		}
		if active {
			k, v, ok := strings.Cut(line, "=")
			if ok {
				values[k] = v
			}
		}
	}
	return values
}
func value(m map[string]string, key, env string) string {
	if v, ok := os.LookupEnv(env); ok {
		return v
	}
	return m[key]
}
func safeRelative(s string) bool {
	return s != "" && !filepath.IsAbs(s) && filepath.Clean(s) != ".." && !strings.HasPrefix(filepath.Clean(s), "../")
}
func command(ctx context.Context, env []string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// collectZsync moves appimagetool's control file next to the AppImage.
// appimagetool runs zsyncmake in the current directory, so with an explicit
// output path the .zsync lands in the working directory instead of beside the
// AppImage, and publishing would silently keep a stale .zsync on "latest".
func collectZsync(output string, required bool) error {
	target := output + ".zsync"
	if st, err := os.Stat(target); err == nil && st.Mode().IsRegular() {
		return nil
	}
	stray := filepath.Base(output) + ".zsync"
	if st, err := os.Lstat(stray); err == nil && st.Mode().IsRegular() {
		if err := os.Rename(stray, target); err != nil {
			return fmt.Errorf("move zsync metadata: %w", err)
		}
		return nil
	}
	if required {
		return errors.New("appimagetool embedded update information but produced no .zsync file; refusing to publish an AppImage whose update metadata would be stale")
	}
	return nil
}

func download(ctx context.Context, url, dest string) error {
	client := &http.Client{Timeout: 15 * time.Minute}
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			last = err
			continue
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			last = fmt.Errorf("download HTTP %d", resp.StatusCode)
			continue
		}
		f, err := os.Create(dest)
		if err != nil {
			resp.Body.Close()
			return err
		}
		_, err = io.Copy(f, resp.Body)
		resp.Body.Close()
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
		if err == nil {
			return nil
		}
		last = err
	}
	return fmt.Errorf("download failed after 3 attempts: %w", last)
}
func version(ctx context.Context, data []byte, script string) (string, error) {
	var v string
	if script != "" {
		cmd := exec.CommandContext(ctx, "bash", "-o", "pipefail", "-c", script)
		cmd.Stdin = strings.NewReader(string(data))
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("version_bash: %w", err)
		}
		v = strings.TrimSpace(string(out))
	} else {
		var obj struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(data, &obj) == nil {
			v = obj.Version
		}
		if v == "" {
			for _, line := range strings.Split(string(data), "\n") {
				if strings.HasPrefix(line, "version=") {
					v = strings.TrimSpace(strings.TrimPrefix(line, "version="))
					break
				}
			}
		}
	}
	if v == "" || v == "null" || strings.ContainsAny(v, "\r\n") {
		return "", errors.New("version must be a nonempty single line")
	}
	return v, nil
}
func latest(ctx context.Context, repo, name string) (string, error) {
	if len(strings.Split(repo, "/")) != 2 || strings.ContainsAny(repo, "?#") {
		return "", errors.New("verify requires GITHUB_REPOSITORY=owner/repo")
	}
	base := os.Getenv("GITHUB_API_URL")
	if base == "" {
		base = "https://api.github.com"
	}
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/repos/"+repo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	token := os.Getenv("GH_TOKEN")
	if token == "" {
		token = os.Getenv("GITHUB_TOKEN")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return "", nil
	}
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("GitHub releases API HTTP %d", resp.StatusCode)
	}
	var release struct {
		Name string `json:"name"`
		Tag  string `json:"tag_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return "", err
	}
	if strings.HasPrefix(release.Name, name+" AppImage ") {
		return strings.TrimPrefix(release.Name, name+" AppImage "), nil
	}
	return strings.TrimPrefix(release.Tag, "v"), nil
}
func emit(file string, values map[string]string) error {
	if file == "" {
		return nil
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	for k, v := range values {
		if strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("invalid multiline output %s", k)
		}
		if _, err := fmt.Fprintf(f, "%s=%s\n", k, v); err != nil {
			return err
		}
	}
	return nil
}
func find(root, name string) (string, error) {
	if !safeRelative(name) {
		return "", errors.New("unsafe file path")
	}
	// Prefer the vendor's exact payload-relative entry point, including a
	// top-level launcher symlink, before searching for matching basenames.
	p := filepath.Join(root, name)
	if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
		return p, nil
	}
	var matches []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && d.Name() == name {
			st, e := os.Stat(p)
			if e == nil && st.Mode().IsRegular() {
				matches = append(matches, p)
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(matches) != 1 {
		return "", fmt.Errorf("expected one %q, found %d; use a relative path to disambiguate", name, len(matches))
	}
	return matches[0], nil
}
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

func Run(ctx context.Context, args []string) error {
	if len(args) > 0 && args[0] == "cleanup" {
		return runCleanup(ctx, args[1:])
	}
	fs := flag.NewFlagSet("appimage", flag.ContinueOnError)
	publishRelease := fs.Bool("publish", false, "publish built artifacts to latest GitHub release")
	versionedReleases := fs.Bool("versioned-releases", false, "also publish v<version> (requires --publish)")
	keepReleases := fs.Int("keep-releases", 0, "retain N managed versioned releases after publishing; 0 disables cleanup")
	desktopFile := fs.String("desktop", "app.desktop", "desktop configuration")
	inlineDesktop := fs.String("desktop-entry", os.Getenv("INPUT_DESKTOP_ENTRY"), "inline desktop entry values; overrides --desktop")
	outdir := fs.String("output", "dist", "output directory")
	tool := fs.String("appimagetool", "", "local appimagetool executable (otherwise downloaded)")
	arch := fs.String("arch", "x86_64", "target architecture: x86_64 or aarch64")
	check := fs.String("check", os.Getenv("INPUT_VERSION_CHECK"), "force or verify")
	only := fs.Bool("version-only", os.Getenv("INPUT_VERSION_ONLY") == "version-only", "check without packaging")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if *keepReleases < 0 {
		return errors.New("keep-releases must be nonnegative")
	}
	if !*publishRelease && (*versionedReleases || *keepReleases > 0) {
		return errors.New("versioned-releases and keep-releases require --publish")
	}
	if *publishRelease {
		if !repositoryPattern.MatchString(os.Getenv("GITHUB_REPOSITORY")) {
			return errors.New("publishing requires GITHUB_REPOSITORY=owner/repo")
		}
		if _, err := exec.LookPath("gh"); err != nil {
			return errors.New("publishing requires GitHub CLI (gh)")
		}
	}
	if fs.NArg() > 2 {
		return errors.New("expected [verify|force] [version-only|update]")
	}
	if fs.NArg() > 0 {
		*check = fs.Arg(0)
	}
	if fs.NArg() > 1 {
		if fs.Arg(1) != "version-only" && fs.Arg(1) != "update" {
			return errors.New("invalid version-only mode")
		}
		*only = fs.Arg(1) == "version-only"
	}
	if *check == "" {
		*check = "force"
	}
	if *check != "force" && *check != "verify" {
		return errors.New("check must be force or verify")
	}
	if *arch != "x86_64" && *arch != "aarch64" {
		return errors.New("unsupported architecture")
	}
	var data []byte
	var err error
	if strings.TrimSpace(*inlineDesktop) != "" {
		data = []byte(*inlineDesktop)
		if !strings.Contains(string(data), "[Desktop Entry]") {
			data = []byte("[Desktop Entry]\n" + string(data))
		}
		if desktop(data)["Type"] == "" {
			data = []byte(strings.Replace(string(data), "[Desktop Entry]", "[Desktop Entry]\nType=Application", 1))
		}
	} else {
		data, err = os.ReadFile(*desktopFile)
		if err != nil {
			return err
		}
	}
	m := desktop(data)
	name := m["Name"]
	generic := m["GenericName"]
	if generic == "" {
		generic = name
	}
	icon := m["Icon"]
	if name == "" || strings.ContainsAny(name, "/\\\r\n") || icon == "" || strings.ContainsAny(icon, "/\\\r\n") {
		return errors.New("Name and Icon must be simple nonempty names")
	}
	fields := strings.Fields(m["Exec"])
	if len(fields) == 0 {
		return errors.New("desktop Exec is required")
	}
	binary := fields[0]
	if strings.ContainsAny(binary, "\"'\\") || !safeRelative(binary) {
		return errors.New("Exec must start with an unquoted relative executable")
	}
	url := strings.ReplaceAll(value(m, "VersionUrl", "INPUT_VERSION_URL"), `\&`, "&")
	vf := value(m, "VersionFile", "INPUT_VERSION_FILE")
	vi := value(m, "VersionIcon", "INPUT_VERSION_ICON")
	script := value(m, "VersionBash", "INPUT_VERSION_BASH")
	deploy := value(m, "VersionDirectory", "INPUT_VERSION_DIRECTORY")
	if deploy == "" {
		deploy = "usr/bin"
	}
	if url == "" || !safeRelative(vf) || !safeRelative(deploy) || !safeRelative(vi) {
		return errors.New("VersionUrl, safe VersionFile, VersionIcon and VersionDirectory are required")
	}
	tmp, err := os.MkdirTemp("", "appimage-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	appdir := filepath.Join(tmp, "AppDir")
	payload := filepath.Join(appdir, deploy)
	if err := os.MkdirAll(payload, 0755); err != nil {
		return err
	}
	fmt.Println("Downloading", name)
	archive := filepath.Join(tmp, "source")
	if err := download(ctx, url, archive); err != nil {
		return err
	}
	if err := extract(archive, payload); err != nil {
		return fmt.Errorf("extract: %w", err)
	}
	packageData, err := os.ReadFile(filepath.Join(payload, vf))
	if err != nil {
		return err
	}
	v, err := version(ctx, packageData, script)
	if err != nil {
		return err
	}
	needed := true
	if *check == "verify" {
		previous, err := latest(ctx, os.Getenv("GITHUB_REPOSITORY"), generic)
		if err != nil {
			return err
		}
		needed = previous != v
	}
	fmt.Printf("%s %s: update needed=%t\n", name, v, needed)
	metadata := map[string]string{"APP_NAME": generic, "APP_SHORT_NAME": name, "APP_VERSION": v, "APP_UPDATE_NEEDED": strconv.FormatBool(needed)}
	if err := emit(os.Getenv("GITHUB_ENV"), metadata); err != nil {
		return err
	}
	if err := emit(os.Getenv("GITHUB_OUTPUT"), map[string]string{"app_update_needed": strconv.FormatBool(needed), "app_version": v}); err != nil {
		return err
	}
	if *only || !needed {
		return nil
	}
	executable, err := find(payload, binary)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(appdir, executable)
	if err != nil {
		return err
	}
	// Directly execute the configured application; no downloaded AppRun can
	// accidentally launch appimagetool or override host GTK/pixbuf settings.
	fixedArgs := ""
	for _, arg := range fields[1:] {
		if strings.HasPrefix(arg, "%") {
			continue
		}
		if strings.ContainsAny(arg, "\"'\\") {
			return errors.New("quoted Exec arguments are not supported")
		}
		fixedArgs += " " + shellQuote(strings.ReplaceAll(arg, "%%", "%"))
	}
	launcher := "#!/bin/sh\nset -e\nAPPDIR=$(CDPATH='' cd -- \"$(dirname -- \"$0\")\" && pwd)\nexport APPDIR\nexport PATH=\"$APPDIR/usr/bin:$PATH\"\nexec \"$APPDIR/\"" + shellQuote(filepath.ToSlash(rel)) + fixedArgs + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(appdir, "AppRun"), []byte(launcher), 0755); err != nil {
		return err
	}
	bindir := filepath.Join(appdir, "usr/bin")
	if err := os.MkdirAll(bindir, 0755); err != nil {
		return err
	}
	link := filepath.Join(bindir, filepath.Base(binary))
	if link != executable {
		target, _ := filepath.Rel(bindir, executable)
		if _, err := os.Lstat(link); os.IsNotExist(err) {
			if err := os.Symlink(target, link); err != nil {
				return err
			}
		}
	}
	type desktopSource struct {
		filename string
		data     []byte
	}
	sources := []desktopSource{{name + ".desktop", data}}
	if strings.TrimSpace(*inlineDesktop) == "" {
		files, err := filepath.Glob(filepath.Join(filepath.Dir(*desktopFile), "app*.desktop"))
		if err != nil {
			return err
		}
		for _, file := range files {
			if filepath.Clean(file) == filepath.Clean(*desktopFile) {
				continue
			}
			d, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			sources = append(sources, desktopSource{strings.Replace(filepath.Base(file), "app", name, 1), d})
		}
	}
	for _, source := range sources {
		d := source.data
		var lines []string
		entry := false
		for _, line := range strings.Split(string(d), "\n") {
			trim := strings.TrimSpace(line)
			if strings.HasPrefix(trim, "[") {
				entry = trim == "[Desktop Entry]"
				lines = append(lines, line)
				if entry {
					lines = append(lines, "X-AppImage-Version="+v)
				}
				continue
			}
			key, _, _ := strings.Cut(trim, "=")
			if entry && (strings.HasPrefix(key, "Version") && key != "Version" || key == "X-AppImage-Version") {
				continue
			}
			lines = append(lines, line)
		}
		filename := source.filename
		if err := os.WriteFile(filepath.Join(appdir, filename), []byte(strings.Join(lines, "\n")), 0644); err != nil {
			return err
		}
	}
	iconFile, err := find(payload, vi)
	if err != nil {
		return err
	}
	if err := installIcons(ctx, appdir, icon, iconFile); err != nil {
		return err
	}
	if *tool == "" {
		if runtime.GOOS != "linux" {
			return errors.New("packaging requires Linux")
		}
		*tool = filepath.Join(tmp, "appimagetool")
		if err := download(ctx, "https://github.com/AppImage/appimagetool/releases/download/continuous/appimagetool-"+*arch+".AppImage", *tool); err != nil {
			return err
		}
		if err := os.Chmod(*tool, 0755); err != nil {
			return err
		}
	}
	toolpath, err := exec.LookPath(*tool)
	if err != nil {
		return err
	}
	toolpath, err = filepath.Abs(toolpath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*outdir, 0755); err != nil {
		return err
	}
	output, err := filepath.Abs(filepath.Join(*outdir, strings.ReplaceAll(name, " ", "_")+"-"+*arch+".AppImage"))
	if err != nil {
		return err
	}
	toolArgs := []string{"--comp", "zstd", appdir, "-n"}
	if repo := os.Getenv("GITHUB_REPOSITORY"); repo != "" {
		parts := strings.Split(repo, "/")
		if len(parts) != 2 {
			return errors.New("invalid repository")
		}
		toolArgs = append(toolArgs, "-u", "gh-releases-zsync|"+parts[0]+"|"+parts[1]+"|latest|"+strings.ReplaceAll(name, " ", "_")+"*.AppImage.zsync")
	}
	toolArgs = append(toolArgs, output)
	if err := command(ctx, []string{"ARCH=" + *arch, "APPIMAGE_EXTRACT_AND_RUN=1", "APPIMAGETOOL_APP_NAME=" + strings.ReplaceAll(name, " ", "_"), "VERSION=" + v}, toolpath, toolArgs...); err != nil {
		return fmt.Errorf("appimagetool: %w", err)
	}
	if st, err := os.Stat(output); err != nil || st.Size() == 0 {
		return errors.New("appimagetool did not produce a nonempty AppImage")
	}
	if os.Getenv("GITHUB_REPOSITORY") != "" {
		if err := collectZsync(output, *publishRelease); err != nil {
			return err
		}
	}
	if err := emit(os.Getenv("GITHUB_OUTPUT"), map[string]string{"appimage_path": output}); err != nil {
		return err
	}
	if *publishRelease {
		return publish(ctx, runGH, os.Getenv("GITHUB_REPOSITORY"), generic, v, output, *versionedReleases, *keepReleases)
	}
	return nil
}
