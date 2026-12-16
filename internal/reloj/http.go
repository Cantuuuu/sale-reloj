package reloj

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"

	"modulo/kit/sale"
)

func (s *Service) Routes(mux *http.ServeMux) {
	s.registerScreens(mux)
	mux.HandleFunc("GET /tables", s.sale.AsCustomer(s.log, s.customerTables))
	mux.HandleFunc("GET /team/tables", s.sale.AsTeam(s.log, s.teamTables))
	mux.HandleFunc("POST /sessions/{id}/charge", s.sale.AsCustomer(s.log, s.customerCharge))
	mux.HandleFunc("POST /team/sessions/{id}/charge", s.sale.AsTeam(s.log, s.teamCharge))
	mux.HandleFunc("GET /settings/tables", s.sale.AsMerchant(s.log, s.readTables))
	mux.HandleFunc("POST /settings/tables", s.sale.AsMerchant(s.log, s.addTable))
	mux.HandleFunc("PUT /settings/tables/{id}", s.sale.AsMerchant(s.log, s.updateTable))
	mux.HandleFunc("POST /settings/tables/{id}/start", s.sale.AsMerchant(s.log, s.startTable))
	mux.HandleFunc("GET /settings/rate", s.sale.AsMerchant(s.log, s.readRate))
	mux.HandleFunc("PUT /settings/rate", s.sale.AsMerchant(s.log, s.saveRate))
	mux.HandleFunc("POST /settings/sessions/{id}/cancel", s.sale.AsMerchant(s.log, s.cancelSession))
	mux.HandleFunc("POST /settings/sessions/{id}/cash", s.sale.AsMerchant(s.log, s.recordCash))
	mux.HandleFunc("GET /settings/summary", s.sale.AsMerchant(s.log, s.readSummary))
	mux.HandleFunc("GET /{asset}", s.serveAsset)
}

func (s *Service) customerTables(w http.ResponseWriter, r *http.Request, customer sale.Customer) {
	s.replyRunningTables(w, r, customer.InstallID)
}

func (s *Service) teamTables(w http.ResponseWriter, r *http.Request, team sale.Team) {
	s.replyRunningTables(w, r, team.InstallID)
}

func (s *Service) replyRunningTables(w http.ResponseWriter, r *http.Request, install uuid.UUID) {
	tables, err := s.Tables(r.Context(), install, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	sale.Reply(w, http.StatusOK, tables)
}

func (s *Service) readTables(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	tables, err := s.Tables(r.Context(), merchant.InstallID, false)
	if err != nil {
		s.fail(w, err)
		return
	}
	sale.Reply(w, http.StatusOK, tables)
}

func (s *Service) addTable(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	var in struct {
		Name string `json:"name"`
	}
	if !sale.ReadJSON(w, r, &in) {
		return
	}
	id, err := s.AddTable(r.Context(), merchant.InstallID, in.Name)
	if err != nil {
		s.fail(w, err)
		return
	}
	sale.Reply(w, http.StatusCreated, map[string]uuid.UUID{"id": id})
}

func (s *Service) updateTable(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		sale.ReplyError(w, http.StatusBadRequest, "No encontramos esa mesa.")
		return
	}
	var in struct {
		Name   *string `json:"name"`
		Active *bool   `json:"active"`
	}
	if !sale.ReadJSON(w, r, &in) {
		return
	}
	if err := s.UpdateTable(r.Context(), merchant.InstallID, id, in.Name, in.Active); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) startTable(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		sale.ReplyError(w, http.StatusBadRequest, "No encontramos esa mesa.")
		return
	}
	session, err := s.Start(r.Context(), merchant.InstallID, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	sale.Reply(w, http.StatusCreated, map[string]uuid.UUID{"id": session})
}

func (s *Service) cancelSession(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		sale.ReplyError(w, http.StatusBadRequest, "No encontramos ese turno.")
		return
	}
	if err := s.Cancel(r.Context(), merchant.InstallID, id); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) readRate(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	rate, err := s.Rate(r.Context(), merchant.InstallID)
	if err != nil {
		s.fail(w, err)
		return
	}
	sale.Reply(w, http.StatusOK, rate)
}

func (s *Service) saveRate(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	var in Rate
	if !sale.ReadJSON(w, r, &in) {
		return
	}
	if err := s.SetRate(r.Context(), merchant.InstallID, in); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) readSummary(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	summary, err := s.Summary(r.Context(), merchant.InstallID, r.URL.Query().Get("date"))
	switch {
	case errors.Is(err, ErrInvalidSummaryDate), errors.Is(err, ErrFutureSummaryDate):
		sale.ReplyError(w, http.StatusBadRequest, "Elige una fecha válida de hoy o anterior.")
	case err != nil:
		s.fail(w, err)
	default:
		sale.Reply(w, http.StatusOK, summary)
	}
}

func (s *Service) customerCharge(w http.ResponseWriter, r *http.Request, customer sale.Customer) {
	s.proposeCharge(w, r, sale.CustomerScreen, customer.InstallID)
}

func (s *Service) teamCharge(w http.ResponseWriter, r *http.Request, team sale.Team) {
	s.proposeCharge(w, r, sale.TeamScreen, team.InstallID)
}

func (s *Service) proposeCharge(w http.ResponseWriter, r *http.Request, screen sale.Screen, install uuid.UUID) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		sale.ReplyError(w, http.StatusBadRequest, "No encontramos esa mesa.")
		return
	}
	proposalID, err := s.ProposeCharge(r.Context(), sale.Pass(r), install, id, screen)
	switch {
	case errors.Is(err, ErrNotFound):
		sale.ReplyError(w, http.StatusNotFound, "No encontramos esa mesa.")
	case errors.Is(err, ErrSessionNotRunning):
		sale.ReplyError(w, http.StatusConflict, "Esa mesa ya no está corriendo.")
	default:
		sale.ReplyProposal(w, s.log, proposalID, err)
	}
}

func (s *Service) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidTable):
		sale.ReplyError(w, http.StatusBadRequest, "Escribe un nombre de mesa de 1 a 30 caracteres.")
	case errors.Is(err, ErrInvalidRate):
		sale.ReplyError(w, http.StatusBadRequest, "Revisa la tarifa y sus límites.")
	case errors.Is(err, ErrNotFound):
		sale.ReplyError(w, http.StatusNotFound, "No encontramos esa mesa o turno.")
	case errors.Is(err, ErrTableLimit):
		sale.ReplyError(w, http.StatusConflict, "Ya tienes 50 mesas activas.")
	case errors.Is(err, ErrDuplicate):
		sale.ReplyError(w, http.StatusConflict, "Ya hay una mesa activa con ese nombre.")
	case errors.Is(err, ErrRunning):
		sale.ReplyError(w, http.StatusConflict, "La mesa está corriendo y no se puede cambiar.")
	case errors.Is(err, ErrInactive):
		sale.ReplyError(w, http.StatusConflict, "Activa la mesa antes de iniciar el reloj.")
	case errors.Is(err, ErrSessionNotRunning):
		sale.ReplyError(w, http.StatusConflict, "Esa mesa ya no está corriendo.")
	default:
		s.log.Error("configurar el reloj", "error", err)
		sale.ReplyError(w, http.StatusInternalServerError, "Algo falló. Intenta otra vez.")
	}
}

func parseID(value string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return uuid.Nil, fmt.Errorf("invalid id: %w", err)
	}
	return id, nil
}
