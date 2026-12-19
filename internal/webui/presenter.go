package webui

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type tourPage struct {
	Title    string `json:"title"`
	Headline string `json:"headline"`
	Story    string `json:"story"`
	Image    string `json:"image"`
	Model    string `json:"model,omitempty"`
	Video    string `json:"video,omitempty"`
	Onshape  string `json:"onshape,omitempty"`
}

type tour struct {
	Team   string     `json:"team"`
	Season string     `json:"season"`
	Pages  []tourPage `json:"pages"`
}

var mediaName = regexp.MustCompile(`^[a-zA-Z0-9_-]+\.(jpg|jpeg|png|webp|glb|mp4|webm)$`)
var mediaTypes = map[string]string{
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".webp": "image/webp",
	".glb": "model/gltf-binary", ".mp4": "video/mp4", ".webm": "video/webm",
}

func parseTour(data []byte) (tour, error) {
	var t tour
	if err := json.Unmarshal(data, &t); err != nil {
		return t, fmt.Errorf("invalid tour.json: %w", err)
	}
	if strings.TrimSpace(t.Team) == "" || len(t.Pages) < 1 || len(t.Pages) > 32 {
		return t, fmt.Errorf("provide a team and 1–32 pages")
	}
	for i, p := range t.Pages {
		if strings.TrimSpace(p.Title) == "" || p.Image == "" {
			return t, fmt.Errorf("page %d needs a title and image", i+1)
		}
		for kind, name := range map[string]string{"image": p.Image, "model": p.Model, "video": p.Video} {
			if name != "" && (!mediaName.MatchString(name) || !strings.HasPrefix(mediaTypes[filepath.Ext(name)], kind+"/")) {
				return t, fmt.Errorf("invalid %s filename on page %d", kind, i+1)
			}
		}
		if p.Onshape != "" {
			u, err := url.Parse(p.Onshape)
			if err != nil || len(p.Onshape) > 1024 || u.Scheme != "https" || u.User != nil ||
				(u.Host != "onshape.com" && !strings.HasSuffix(u.Host, ".onshape.com")) || u.Path == "" {
				return t, fmt.Errorf("page %d needs an HTTPS Onshape link", i+1)
			}
		}
	}
	return t, nil
}

// PresenterHandler deliberately has no collector, robot or settings routes.
func PresenterHandler(root *os.Root, edit bool) (http.Handler, error) {
	data, err := root.ReadFile("tour.json")
	if err != nil {
		return nil, err
	}
	if _, err := parseTour(data); err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/presenter", http.StatusFound)
	})
	spa := spaHandler()
	mux.Handle("GET /assets/", spa)
	mux.Handle("GET /presenter", spa)
	if edit {
		mux.Handle("GET /presenter/edit", spa)
	}
	mux.HandleFunc("GET /api/presenter", func(w http.ResponseWriter, r *http.Request) {
		data, err := root.ReadFile("tour.json")
		if err != nil {
			writeError(w, 500, err.Error())
			return
		}
		t, err := parseTour(data)
		if err != nil {
			writeError(w, 500, err.Error())
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, map[string]any{"tour": t, "editable": edit})
	})
	mux.HandleFunc("GET /api/presenter/media/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if !mediaName.MatchString(name) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", mediaTypes[filepath.Ext(name)])
		http.ServeFileFS(w, r, root.FS(), name)
	})
	if edit {
		mux.HandleFunc("PUT /api/presenter", func(w http.ResponseWriter, r *http.Request) {
			data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
			if err != nil {
				writeError(w, 413, "tour exceeds 256 KiB")
				return
			}
			t, err := parseTour(data)
			if err != nil {
				writeError(w, 400, err.Error())
				return
			}
			for i, p := range t.Pages {
				for _, file := range []string{p.Image, p.Video, p.Model} {
					if file != "" {
						if f, err := root.Stat(file); err != nil || !f.Mode().IsRegular() {
							writeError(w, 400, fmt.Sprintf("missing %s on page %d", file, i+1))
							return
						}
					}
				}
			}
			data, _ = json.MarshalIndent(t, "", "  ")
			tmp := "tour-" + rand.Text() + ".tmp"
			defer root.Remove(tmp)
			if err = root.WriteFile(tmp, append(data, '\n'), 0644); err == nil {
				err = root.Rename(tmp, "tour.json")
			}
			if err != nil {
				writeError(w, 500, err.Error())
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
		mux.HandleFunc("POST /api/presenter/media", func(w http.ResponseWriter, r *http.Request) {
			ext := strings.ToLower(filepath.Ext(r.URL.Query().Get("name")))
			want, ok := mediaTypes[ext]
			if !ok {
				writeError(w, 400, "unsupported file type")
				return
			}
			body := http.MaxBytesReader(w, r.Body, 64<<20)
			header, err := io.ReadAll(io.LimitReader(body, 512))
			if err != nil || !matchesMedia(header, want) {
				writeError(w, 400, "file contents do not match the selected type")
				return
			}
			name := rand.Text() + ext
			file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
			if err != nil {
				writeError(w, 500, err.Error())
				return
			}
			n, err := io.Copy(file, io.MultiReader(bytes.NewReader(header), body))
			closeErr := file.Close()
			if err != nil || closeErr != nil || (ext == ".glb" && int64(binary.LittleEndian.Uint32(header[8:])) != n) {
				root.Remove(name)
				writeError(w, 400, "could not save media, check the file and 64 MiB limit")
				return
			}
			writeJSON(w, 201, map[string]string{"name": name})
		})
	}
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self' blob: data:; frame-ancestors 'none'")
		if r.Method != "GET" && r.Method != "HEAD" && r.Header.Get("X-Bromeliad-Editor") != "1" {
			writeError(w, 403, "use the local tour editor")
			return
		}
		mux.ServeHTTP(w, r)
	})), nil
}

func matchesMedia(header []byte, contentType string) bool {
	if contentType == "model/gltf-binary" {
		return len(header) >= 20 && string(header[:4]) == "glTF" && binary.LittleEndian.Uint32(header[4:]) == 2
	}
	return http.DetectContentType(header) == contentType
}
