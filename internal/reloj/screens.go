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
	mux.HandleFunc("GET /{$}", s.customerScreen)
	mux.HandleFunc("GET /team", s.teamScreen)
	mux.HandleFunc("GET /settings", func(w http.ResponseWriter, _ *http.Request) {
		sale.Render(w, s.log, pages, "settings.html", s.origins.Merchant, nil)
	})
}

func (s *Service) customerScreen(w http.ResponseWriter, r *http.Request) {
	s.publicScreen(w, r, "customer.html", s.origins.Customer)
}

func (s *Service) teamScreen(w http.ResponseWriter, r *http.Request) {
	s.publicScreen(w, r, "team.html", s.origins.Team)
}

func (s *Service) publicScreen(w http.ResponseWriter, r *http.Request, name, origin string) {
	if _, err := sale.InstallID(r); err != nil {
		http.NotFound(w, r)
		return
	}
	sale.Render(w, s.log, pages, name, origin, nil)
}

func (s *Service) serveAsset(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("asset") {
	case "settings.js", "running.js", "settings.css":
	default:
		http.NotFound(w, r)
		return
	}
	http.ServeFileFS(w, r, files, "screens/"+r.PathValue("asset"))
}
