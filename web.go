package main

import (
	"embed"
	"net/http"
)

//go:embed web/index.html web/theme.css web/styles.css web/app.js web/logo.png
var webAssets embed.FS

func (h hub) registerWeb(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.ServeFileFS(w, r, webAssets, "web/index.html")
	})
	mux.HandleFunc("GET /assets/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if name != "theme.css" && name != "styles.css" && name != "app.js" && name != "logo.png" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeFileFS(w, r, webAssets, "web/"+name)
	})
}
