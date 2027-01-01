//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
)

func localPlaces() []LocalPlace {
	places := make([]LocalPlace, 0, 6)
	if home, err := os.UserHomeDir(); err == nil {
		dirs := map[string]string{}
		if cfg, err := os.UserConfigDir(); err == nil {
			if b, err := os.ReadFile(filepath.Join(cfg, "user-dirs.dirs")); err == nil {
				for line := range strings.SplitSeq(string(b), "\n") {
					key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
					if ok {
						dirs[key] = strings.Trim(value, `"`)
					}
				}
			}
		}
		for _, f := range []struct{ id, name, key string }{
			{"home", "Home", ""},
			{"desktop", "Desktop", "XDG_DESKTOP_DIR"},
			{"documents", "Documents", "XDG_DOCUMENTS_DIR"},
			{"downloads", "Downloads", "XDG_DOWNLOAD_DIR"},
			{"pictures", "Pictures", "XDG_PICTURES_DIR"},
		} {
			p := home
			if f.key != "" {
				p = dirs[f.key]
				if strings.HasPrefix(p, "$HOME/") {
					p = filepath.Join(home, strings.TrimPrefix(p, "$HOME/"))
				} else if !filepath.IsAbs(p) {
					p = filepath.Join(home, f.name)
				}
			}
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				places = append(places, LocalPlace{f.id, f.name, localPath(p)})
			}
		}
	}
	return append(places, LocalPlace{"drive", "/", "/"})
}
