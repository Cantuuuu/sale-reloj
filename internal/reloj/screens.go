package reloj

import (
	"embed"
	"html/template"
	"net/http"

	"modulo/kit/sale"
)

//go:embed screens
var files embed.FS

var pages = template.Must(template.ParseFS(files, "screens/*.html"))

func (s *Service) registerScreens(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", s.placeholder("Próximamente", s.origins.Customer))
	mux.HandleFunc("GET /team", s.placeholder("Arma el cobro", s.origins.Team))
	mux.HandleFunc("GET /settings", func(w http.ResponseWriter, _ *http.Request) {
		sale.Render(w, s.log, pages, "settings.html", s.origins.Merchant, nil)
	})
}

func (s *Service) placeholder(title, origin string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := sale.InstallID(r); err != nil {
			http.NotFound(w, r)
			return
		}
		sale.Render(w, s.log, pages, "placeholder.html", origin, map[string]any{"Title": title})
	}
}

func (s *Service) serveScript(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("script") != "settings.js" {
		http.NotFound(w, r)
		return
	}
	http.ServeFileFS(w, r, files, "screens/settings.js")
}
