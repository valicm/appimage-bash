package appimage

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/bzip2"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
)

// Extraction is confined by os.Root, including symlink resolution. Links are
// created last so archive ordering cannot redirect regular file writes.
func extract(filename, destination string) error {
	root, err := os.OpenRoot(destination)
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer f.Close()
	b := bufio.NewReader(f)
	magic, _ := b.Peek(4)
	type link struct {
		name, target string
		hard         bool
	}
	var links []link
	clean := func(name string) (string, error) {
		if strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
			return "", fmt.Errorf("unsafe archive path %q", name)
		}
		name = path.Clean(name)
		if name == ".." || strings.HasPrefix(name, "../") {
			return "", fmt.Errorf("unsafe archive path %q", name)
		}
		// Legacy archives have one enclosing directory.
		_, name, _ = strings.Cut(name, "/")
		return name, nil
	}
	write := func(name string, mode os.FileMode, r io.Reader) error {
		if err := root.MkdirAll(path.Dir(name), 0755); err != nil {
			return err
		}
		out, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode.Perm())
		if err != nil {
			return err
		}
		_, err = io.Copy(out, r)
		closeErr := out.Close()
		if err != nil {
			return err
		}
		return closeErr
	}
	if string(magic) == "PK\x03\x04" {
		st, err := f.Stat()
		if err != nil {
			return err
		}
		z, err := zip.NewReader(f, st.Size())
		if err != nil {
			return err
		}
		for _, entry := range z.File {
			name, err := clean(entry.Name)
			if err != nil {
				return err
			}
			if name == "" {
				continue
			}
			if entry.FileInfo().IsDir() {
				if err := root.MkdirAll(name, 0755); err != nil {
					return err
				}
				continue
			}
			r, err := entry.Open()
			if err != nil {
				return err
			}
			if entry.Mode()&os.ModeSymlink != 0 {
				data, e := io.ReadAll(io.LimitReader(r, 4096))
				err = e
				links = append(links, link{name, string(data), false})
			} else {
				err = write(name, entry.Mode(), r)
			}
			r.Close()
			if err != nil {
				return err
			}
		}
	} else {
		var r io.Reader = b
		if len(magic) > 1 && magic[0] == 0x1f && magic[1] == 0x8b {
			gz, err := gzip.NewReader(b)
			if err != nil {
				return err
			}
			defer gz.Close()
			r = gz
		} else if strings.HasPrefix(string(magic), "BZh") {
			r = bzip2.NewReader(b)
		}
		tr := tar.NewReader(r)
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			name, err := clean(h.Name)
			if err != nil {
				return err
			}
			if name == "" {
				continue
			}
			switch h.Typeflag {
			case tar.TypeDir:
				err = root.MkdirAll(name, 0755)
			case tar.TypeReg, tar.TypeRegA:
				err = write(name, os.FileMode(h.Mode), tr)
			case tar.TypeSymlink:
				links = append(links, link{name, h.Linkname, false})
			case tar.TypeLink:
				target, e := clean(h.Linkname)
				if e != nil {
					return e
				}
				links = append(links, link{name, target, true})
			default:
				return fmt.Errorf("unsupported archive entry %q", h.Name)
			}
			if err != nil {
				return err
			}
		}
	}
	for _, l := range links {
		target := path.Clean(path.Join(path.Dir(l.name), l.target))
		if l.hard {
			target = l.target
		}
		if path.IsAbs(l.target) || target == ".." || strings.HasPrefix(target, "../") {
			return fmt.Errorf("unsafe link %q", l.name)
		}
		if err := root.MkdirAll(path.Dir(l.name), 0755); err != nil {
			return err
		}
		if l.hard {
			err = root.Link(l.target, l.name)
		} else {
			err = root.Symlink(l.target, l.name)
		}
		if err != nil {
			return err
		}
	}
	// Resolve complete link chains inside the same root as well. Lexically
	// safe targets can otherwise escape through a symlink followed by "..".
	for _, l := range links {
		if _, err := root.Stat(l.name); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("invalid archive link %q: %w", l.name, err)
		}
	}
	return nil
}
