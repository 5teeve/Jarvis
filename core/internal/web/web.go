// Package web serves the built React interface from the core binary.
package web

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var embedded embed.FS

// Handler returns the static UI handler with SPA fallback.
func Handler() http.Handler {
	sub, err := fs.Sub(embedded, "dist")
	if err != nil {
		panic(err)
	}
	return &handler{fs: sub}
}

type handler struct {
	fs fs.FS
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "méthode non autorisée", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")

	clean := path.Clean("/" + r.URL.Path)
	rel := strings.TrimPrefix(clean, "/")
	if rel != "" && rel != "." {
		if info, err := fs.Stat(h.fs, rel); err == nil && !info.IsDir() {
			h.serveFile(w, r, rel, info)
			return
		}
		if strings.HasPrefix(rel, "assets/") {
			http.NotFound(w, r)
			return
		}
	}
	h.serveIndex(w, r)
}

func (h *handler) serveFile(w http.ResponseWriter, r *http.Request, name string, info fs.FileInfo) {
	b, err := fs.ReadFile(h.fs, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, r, name, info.ModTime(), bytes.NewReader(b))
}

func (h *handler) serveIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	index, err := fs.ReadFile(h.fs, "index.html")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(placeholderHTML))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(index)
	}
}

// Les couleurs ci-dessous sont volontairement codées en dur : ce document
// n'est servi que tant que l'UI n'a pas été construite (avant npm run build),
// il ne participe donc pas aux jetons de style de l'application.
const placeholderHTML = `<!doctype html>
<html lang="fr">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Jarvis</title>
<style>
  html, body { height: 100%; margin: 0; }
  body { display: grid; place-items: center; background: #fff; color: #111;
         font: 15px/1.5 ui-sans-serif, system-ui, sans-serif; }
  main { max-width: 34rem; padding: 2rem; border: 1px solid #d4d4d4; border-radius: 6px; }
  h1 { font-size: 1.5rem; margin: 0 0 1rem; }
  code { font-family: ui-monospace, monospace; background: #f4f4f4; padding: .15rem .35rem; border-radius: 4px; }
  @media (prefers-color-scheme: dark) {
    body { background: #0b0b0b; color: #f2f2f2; }
    main { border-color: #333; }
    code { background: #1a1a1a; }
  }
</style>
</head>
<body>
<main>
  <h1>Jarvis</h1>
  <p>L'interface n'est pas encore construite dans ce binaire.</p>
  <p>Construisez-la puis recompilez le cœur :</p>
  <p><code>cd ui &amp;&amp; npm install &amp;&amp; npm run build</code></p>
  <p><code>cd core &amp;&amp; go build -o bin/jarvis ./cmd/jarvis</code></p>
</main>
</body>
</html>
`
