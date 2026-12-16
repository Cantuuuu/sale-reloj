package reloj_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"modulo/internal/reloj"
	"modulo/kit/sale"
	"modulo/kit/saletest"
	"modulo/migrations"
)

type module struct {
	core   *saletest.Core
	db     *pgxpool.Pool
	clock  *reloj.Service
	logs   *bytes.Buffer
	routes http.Handler
}

func newModule(t *testing.T) module {
	t.Helper()
	db, core := saletest.DB(t, migrations.FS), saletest.NewCore(t)
	origins := sale.Origins{
		Customer: "https://sale.example",
		Team:     "https://cobros.example",
		Merchant: "https://negocio.example",
	}
	logs := &bytes.Buffer{}
	log := slog.New(slog.NewJSONHandler(logs, nil))
	clock := reloj.New(db, core.Client(t, "reloj"), origins, log)
	routes := http.NewServeMux()
	clock.Routes(routes)
	return module{core: core, db: db, clock: clock, logs: logs, routes: routes}
}

func (m module) do(method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	m.routes.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

func (m module) as(install uuid.UUID, method, path, body string) *httptest.ResponseRecorder {
	m.core.SignIn(&sale.Merchant{InstallID: install})
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer owner-pass")
	w := httptest.NewRecorder()
	m.routes.ServeHTTP(w, r)
	return w
}

func addTable(t *testing.T, m module, install uuid.UUID, name string) uuid.UUID {
	t.Helper()
	w := m.as(install, http.MethodPost, "/settings/tables", fmt.Sprintf(`{"name":%q}`, name))
	if w.Code != http.StatusCreated {
		t.Fatalf("agregar mesa: %d %s", w.Code, w.Body)
	}
	var out struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.ID == uuid.Nil {
		t.Fatalf("id de mesa inválido: %s (%v)", w.Body, err)
	}
	return out.ID
}

func saveRate(t *testing.T, m module, install uuid.UUID, rate reloj.Rate) {
	t.Helper()
	body, err := json.Marshal(rate)
	if err != nil {
		t.Fatal(err)
	}
	if w := m.as(install, http.MethodPut, "/settings/rate", string(body)); w.Code != http.StatusNoContent {
		t.Fatalf("guardar tarifa: %d %s", w.Code, w.Body)
	}
}

func startTable(t *testing.T, m module, install, table uuid.UUID) uuid.UUID {
	t.Helper()
	w := m.as(install, http.MethodPost, "/settings/tables/"+table.String()+"/start", "")
	if w.Code != http.StatusCreated {
		t.Fatalf("iniciar mesa: %d %s", w.Code, w.Body)
	}
	var out struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.ID == uuid.Nil {
		t.Fatalf("id de sesión inválido: %s (%v)", w.Body, err)
	}
	return out.ID
}

func (m module) receiver(t *testing.T) http.Handler {
	t.Helper()
	receiver, err := sale.Receiver(m.db, slog.New(slog.NewJSONHandler(m.logs, nil)), "reloj",
		saletest.Secret, m.clock.Handlers())
	if err != nil {
		t.Fatal(err)
	}
	return receiver
}

func sessionChargePath(source string, session uuid.UUID) string {
	if source == "team" {
		return fmt.Sprintf("/team/sessions/%s/charge", session)
	}
	return fmt.Sprintf("/sessions/%s/charge", session)
}

// asPayer sends a request with the pass of the customer or team screen of the install.
func (m module) asPayer(source string, install uuid.UUID, method, path string) *httptest.ResponseRecorder {
	if source == "team" {
		m.core.SignInTeam(&sale.Team{InstallID: install})
	} else {
		m.core.OpenAsCustomer(&sale.Customer{InstallID: install})
	}
	r := httptest.NewRequest(method, path, strings.NewReader(""))
	r.Header.Set("Authorization", "Bearer payer-pass")
	w := httptest.NewRecorder()
	m.routes.ServeHTTP(w, r)
	return w
}

func proposeSessionCharge(t *testing.T, m module, source string, session, install uuid.UUID) uuid.UUID {
	t.Helper()
	before := len(m.core.Proposals())
	w := m.asPayer(source, install, http.MethodPost, sessionChargePath(source, session))
	if w.Code != http.StatusCreated {
		t.Fatalf("proponer cobro %s: %d %s", source, w.Code, w.Body)
	}
	proposals := m.core.Proposals()
	if len(proposals) != before+1 {
		t.Fatalf("SALE recibió %d propuestas nuevas; quería 1", len(proposals)-before)
	}
	id, err := uuid.Parse(proposals[before].Metadata["charge_id"])
	if err != nil {
		t.Fatalf("charge_id inválido: %v", err)
	}
	return id
}

func sendPaid(t *testing.T, m module, install, charge, payment uuid.UUID, eventID string) int {
	t.Helper()
	proposal := sale.Payment{
		InstallID:   install,
		PaymentID:   payment,
		AmountCents: 1,
		Metadata:    map[string]string{"charge_id": charge.String()},
	}
	return saletest.SendEvent(t, m.receiver(t), eventID, sale.PaymentPaid, proposal)
}

func TestCalculateTotalUsesToleranceFractionsMinimumAndRounding(t *testing.T) {
	for _, test := range []struct {
		name      string
		elapsed   time.Duration
		rate      reloj.Rate
		fractions int64
		total     int64
	}{
		{
			name:      "under tolerance still charges one fraction",
			elapsed:   2 * time.Minute,
			rate:      reloj.Rate{HourCents: 6000, FractionMinutes: 15, ToleranceMinutes: 3},
			fractions: 1,
			total:     1500,
		},
		{
			name:      "exact fraction boundary",
			elapsed:   15 * time.Minute,
			rate:      reloj.Rate{HourCents: 6000, FractionMinutes: 15},
			fractions: 1,
			total:     1500,
		},
		{
			name:      "fraction boundary plus tolerance",
			elapsed:   18 * time.Minute,
			rate:      reloj.Rate{HourCents: 6000, FractionMinutes: 15, ToleranceMinutes: 3},
			fractions: 1,
			total:     1500,
		},
		{
			name:      "one second after boundary plus tolerance",
			elapsed:   18*time.Minute + time.Second,
			rate:      reloj.Rate{HourCents: 6000, FractionMinutes: 15, ToleranceMinutes: 3},
			fractions: 2,
			total:     3000,
		},
		{
			name:      "minimum applies",
			elapsed:   time.Second,
			rate:      reloj.Rate{HourCents: 6000, FractionMinutes: 15, MinimumCents: 5000},
			fractions: 1,
			total:     5000,
		},
		{
			name:      "one minute fraction",
			elapsed:   time.Minute,
			rate:      reloj.Rate{HourCents: 6000, FractionMinutes: 1},
			fractions: 1,
			total:     100,
		},
		{
			name:      "55 pesos per hour rounds a ten minute fraction",
			elapsed:   10 * time.Minute,
			rate:      reloj.Rate{HourCents: 5500, FractionMinutes: 10},
			fractions: 1,
			total:     917,
		},
		{
			name:      "rounds each ten minute fraction before summing",
			elapsed:   20 * time.Minute,
			rate:      reloj.Rate{HourCents: 5500, FractionMinutes: 10},
			fractions: 2,
			total:     1834,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := reloj.CalculateTotal(test.elapsed, test.rate)
			if got.Fractions != test.fractions || got.TotalCents != test.total {
				t.Errorf("CalculateTotal(%s, %+v) = %+v, quería %d fracciones y %d centavos",
					test.elapsed, test.rate, got, test.fractions, test.total)
			}
		})
	}
}

func TestMerchantScopePreventsCrossInstallTableAccess(t *testing.T) {
	m := newModule(t)
	owner, other := uuid.New(), uuid.New()
	table := addTable(t, m, owner, "Mesa 1")
	saveRate(t, m, owner, reloj.Rate{HourCents: 9000, FractionMinutes: 15})
	startTable(t, m, owner, table)

	m.core.SignIn(nil)
	if w := m.do(http.MethodGet, "/settings/tables", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("sin pase: %d %s", w.Code, w.Body)
	}
	read := m.as(other, http.MethodGet, "/settings/tables", "")
	if read.Code != http.StatusOK || strings.Contains(read.Body.String(), "Mesa 1") {
		t.Errorf("el otro comercio leyó la mesa: %d %s", read.Code, read.Body)
	}
	rateReply := m.as(other, http.MethodGet, "/settings/rate", "")
	var otherRate reloj.Rate
	if rateReply.Code != http.StatusOK || json.Unmarshal(rateReply.Body.Bytes(), &otherRate) != nil || otherRate.HourCents != 6000 {
		t.Errorf("el otro comercio leyó la tarifa: %d %s", rateReply.Code, rateReply.Body)
	}
	saveRate(t, m, other, reloj.Rate{HourCents: 12000, FractionMinutes: 10})
	if w := m.as(other, http.MethodPut, "/settings/tables/"+table.String(), `{"active":false}`); w.Code != http.StatusNotFound {
		t.Errorf("el otro comercio cambió la mesa: %d %s", w.Code, w.Body)
	}
	if w := m.as(other, http.MethodPost, "/settings/tables/"+table.String()+"/start", ""); w.Code != http.StatusNotFound {
		t.Errorf("el otro comercio inició la mesa: %d %s", w.Code, w.Body)
	}

	read = m.as(owner, http.MethodGet, "/settings/tables", "")
	if read.Code != http.StatusOK || !strings.Contains(read.Body.String(), "Mesa 1") || !strings.Contains(read.Body.String(), `"running":true`) {
		t.Errorf("cambió la mesa del comercio original: %d %s", read.Code, read.Body)
	}
	rateReply = m.as(owner, http.MethodGet, "/settings/rate", "")
	if rateReply.Code != http.StatusOK || json.Unmarshal(rateReply.Body.Bytes(), &otherRate) != nil || otherRate.HourCents != 9000 {
		t.Errorf("el otro comercio cambió la tarifa original: %d %s", rateReply.Code, rateReply.Body)
	}
}

func TestTableRunsOnceAndCannotBeDeactivatedWhileRunning(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	table := addTable(t, m, install, "Mesa 1")
	saveRate(t, m, install, reloj.Rate{HourCents: 6000, FractionMinutes: 15})
	session := startTable(t, m, install, table)

	if w := m.as(install, http.MethodPost, "/settings/tables/"+table.String()+"/start", ""); w.Code != http.StatusConflict {
		t.Errorf("inició una segunda sesión: %d %s", w.Code, w.Body)
	}
	if w := m.as(install, http.MethodPut, "/settings/tables/"+table.String(), `{"active":false}`); w.Code != http.StatusConflict {
		t.Errorf("dio de baja una mesa corriendo: %d %s", w.Code, w.Body)
	}
	if w := m.as(install, http.MethodPost, "/settings/sessions/"+session.String()+"/cancel", ""); w.Code != http.StatusNoContent {
		t.Fatalf("canceló la sesión: %d %s", w.Code, w.Body)
	}
	if w := m.as(install, http.MethodPost, "/settings/tables/"+table.String()+"/start", ""); w.Code != http.StatusCreated {
		t.Errorf("no pudo iniciar después de cancelar: %d %s", w.Code, w.Body)
	}
}

func TestSettingsValidationBounds(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	for _, body := range []string{
		`{}`,
		`{"name":""}`,
		`{"name":"   "}`,
		fmt.Sprintf(`{"name":%q}`, strings.Repeat("a", 31)),
		`{`,
	} {
		if w := m.as(install, http.MethodPost, "/settings/tables", body); w.Code != http.StatusBadRequest {
			t.Errorf("aceptó nombre inválido %q: %d %s", body, w.Code, w.Body)
		}
	}
	addTable(t, m, install, "Mesa 1")
	if w := m.as(install, http.MethodPost, "/settings/tables", `{"name":"me sa 1"}`); w.Code != http.StatusConflict {
		t.Errorf("aceptó un nombre que solo cambia en espacios y mayúsculas: %d %s", w.Code, w.Body)
	}

	for _, rate := range []reloj.Rate{
		{HourCents: 99, FractionMinutes: 15},
		{HourCents: 500001, FractionMinutes: 15},
		{HourCents: 6000, FractionMinutes: 7},
		{HourCents: 6000, FractionMinutes: 15, ToleranceMinutes: -1},
		{HourCents: 6000, FractionMinutes: 15, ToleranceMinutes: 15},
		{HourCents: 6000, FractionMinutes: 15, MinimumCents: -1},
		{HourCents: 6000, FractionMinutes: 15, MinimumCents: 500001},
	} {
		body, err := json.Marshal(rate)
		if err != nil {
			t.Fatal(err)
		}
		if w := m.as(install, http.MethodPut, "/settings/rate", string(body)); w.Code != http.StatusBadRequest {
			t.Errorf("aceptó tarifa inválida %+v: %d %s", rate, w.Code, w.Body)
		}
	}
}

func TestActiveTableLimit(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	for i := range 50 {
		if _, err := m.db.Exec(t.Context(), `INSERT INTO tables (id, install_id, name) VALUES ($1, $2, $3)`,
			uuid.New(), install, fmt.Sprintf("Mesa %02d", i+1)); err != nil {
			t.Fatal(err)
		}
	}
	if w := m.as(install, http.MethodPost, "/settings/tables", `{"name":"Mesa 51"}`); w.Code != http.StatusConflict {
		t.Errorf("aceptó más de 50 mesas activas: %d %s", w.Code, w.Body)
	}
}

func TestStartingCopiesTheConfiguredRate(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	table := addTable(t, m, install, "Mesa 1")
	saveRate(t, m, install, reloj.Rate{HourCents: 6000, FractionMinutes: 15, ToleranceMinutes: 2, MinimumCents: 1000})
	session := startTable(t, m, install, table)
	saveRate(t, m, install, reloj.Rate{HourCents: 12000, FractionMinutes: 10, ToleranceMinutes: 1, MinimumCents: 2000})

	var got reloj.Rate
	if err := m.db.QueryRow(t.Context(), `
		SELECT hour_cents, fraction_minutes, tolerance_minutes, minimum_cents
		FROM sessions WHERE install_id = $1 AND id = $2`, install, session).
		Scan(&got.HourCents, &got.FractionMinutes, &got.ToleranceMinutes, &got.MinimumCents); err != nil {
		t.Fatal(err)
	}
	want := reloj.Rate{HourCents: 6000, FractionMinutes: 15, ToleranceMinutes: 2, MinimumCents: 1000}
	if got != want {
		t.Errorf("tarifa copiada = %+v; quería %+v", got, want)
	}
}

func TestPayerTableListIncludesServerClockAndOnlyActiveTables(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	active := addTable(t, m, install, "Mesa 1")
	inactive := addTable(t, m, install, "Mesa 2")
	if w := m.as(install, http.MethodPut, "/settings/tables/"+inactive.String(), `{"active":false}`); w.Code != http.StatusNoContent {
		t.Fatalf("dar de baja: %d %s", w.Code, w.Body)
	}
	saveRate(t, m, install, reloj.Rate{HourCents: 6000, FractionMinutes: 15})
	startTable(t, m, install, active)

	w := m.asPayer("customer", install, http.MethodGet, "/tables")
	if w.Code != http.StatusOK {
		t.Fatalf("leer mesas públicas: %d %s", w.Code, w.Body)
	}
	var out struct {
		Now    time.Time         `json:"now"`
		Rate   reloj.Rate        `json:"rate"`
		Tables []reloj.TableView `json:"tables"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Now.IsZero() || out.Rate.HourCents != 6000 || len(out.Tables) != 1 || out.Tables[0].ID != active ||
		!out.Tables[0].Running || out.Tables[0].StartedAt == nil || out.Tables[0].TotalCents != 1500 {
		t.Errorf("respuesta pública inesperada: %+v", out)
	}
}

func TestPayerRoutesRequireTheirOwnScreenPass(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	table := addTable(t, m, install, "Mesa 1")
	session := startTable(t, m, install, table)

	m.core.OpenAsCustomer(nil)
	m.core.SignInTeam(nil)
	for _, path := range []string{"/tables", "/team/tables"} {
		if w := m.do(http.MethodGet, path+"?install_id="+install.String(), ""); w.Code != http.StatusUnauthorized {
			t.Errorf("GET %s sin pase: %d %s", path, w.Code, w.Body)
		}
	}
	for _, source := range []string{"customer", "team"} {
		path := sessionChargePath(source, session) + "?install_id=" + install.String()
		if w := m.do(http.MethodPost, path, ""); w.Code != http.StatusUnauthorized {
			t.Errorf("proponer %s sin pase: %d %s", source, w.Code, w.Body)
		}
	}
	if got := len(m.core.Proposals()); got != 0 {
		t.Errorf("rutas sin pase crearon %d propuestas", got)
	}

	proposeSessionCharge(t, m, "team", session, install)
	proposeSessionCharge(t, m, "customer", session, install)
	screens := []sale.Screen{m.core.Proposals()[0].Screen, m.core.Proposals()[1].Screen}
	if screens[0] != sale.TeamScreen || screens[1] != sale.CustomerScreen {
		t.Errorf("pantallas propuestas = %v; quería team y customer", screens)
	}
}

func TestCustomerAndTeamScreensShowRunningTableFlows(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	for _, test := range []struct {
		path    string
		heading string
		script  string
	}{
		{"/?install_id=" + install.String(), "Elige tu mesa", "data-charge-source=\"customer\""},
		{"/team?install_id=" + install.String(), "Mesas corriendo", "data-charge-source=\"team\""},
	} {
		path := test.path
		w := m.do(http.MethodGet, path, "")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), test.heading) ||
			!strings.Contains(w.Body.String(), test.script) || !strings.Contains(w.Body.String(), "running.js") ||
			!strings.Contains(w.Body.String(), "data-sale-origin") ||
			!strings.Contains(w.Body.String(), "Cargando mesas…") {
			t.Errorf("%s no muestra la pantalla: %d %s", path, w.Code, w.Body)
		}
		if strings.Contains(w.Body.String(), "Próximamente") || strings.Contains(w.Body.String(), "Esta pantalla estará disponible pronto.") {
			t.Errorf("%s sigue siendo placeholder: %d %s", path, w.Code, w.Body)
		}
	}
}

func TestChargeProposalSnapshotsSessionAndTruncatesConcept(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	table := addTable(t, m, install, strings.Repeat("ñ", 30))
	saveRate(t, m, install, reloj.Rate{HourCents: 6000, FractionMinutes: 15})
	session := startTable(t, m, install, table)
	saveRate(t, m, install, reloj.Rate{HourCents: 12000, FractionMinutes: 10})
	if _, err := m.db.Exec(t.Context(), `
		UPDATE sessions SET started_at = now() - interval '2 hours 5 minutes 1 second'
		WHERE install_id = $1 AND id = $2`, install, session); err != nil {
		t.Fatal(err)
	}

	charge := proposeSessionCharge(t, m, "team", session, install)
	proposal := m.core.Proposals()[0]
	if proposal.AmountCents != 13_500 {
		t.Errorf("proposed %d cents, want 13500", proposal.AmountCents)
	}
	if got := utf8.RuneCountInString(proposal.Concept); got > 40 {
		t.Errorf("concept has %d runes: %q", got, proposal.Concept)
	}
	if !strings.HasSuffix(proposal.Concept, " · 2 h 06 min") ||
		!strings.HasPrefix(proposal.Concept, strings.Repeat("ñ", 27)) {
		t.Errorf("concept = %q, want truncated table and 2 h 06 min", proposal.Concept)
	}

	var gotSession uuid.UUID
	var source string
	var endedAt time.Time
	var minutes, fractions, total int64
	if err := m.db.QueryRow(t.Context(), `
		SELECT session_id, source, ended_at, minutes, fractions, total_cents
		FROM charges WHERE install_id = $1 AND id = $2`, install, charge).
		Scan(&gotSession, &source, &endedAt, &minutes, &fractions, &total); err != nil {
		t.Fatal(err)
	}
	if gotSession != session || source != "team" || minutes != 126 || fractions != 9 ||
		total != proposal.AmountCents || endedAt.IsZero() {
		t.Errorf("saved charge = session %s, source %s, %d min, %d fractions, %d cents, ended %s",
			gotSession, source, minutes, fractions, total, endedAt)
	}
	var status string
	if err := m.db.QueryRow(t.Context(), `SELECT status FROM sessions WHERE install_id = $1 AND id = $2`,
		install, session).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "running" {
		t.Errorf("proposal changed session status to %q", status)
	}
}

func TestChargeProposalRequiresOwnedRunningSession(t *testing.T) {
	m := newModule(t)
	owner, other := uuid.New(), uuid.New()
	table := addTable(t, m, owner, "Mesa 1")
	session := startTable(t, m, owner, table)

	if w := m.asPayer("customer", other, http.MethodPost, sessionChargePath("customer", session)); w.Code != http.StatusNotFound {
		t.Errorf("otro comercio inició una propuesta: %d %s", w.Code, w.Body)
	}
	if got := len(m.core.Proposals()); got != 0 {
		t.Errorf("otro comercio creó %d propuestas", got)
	}
	if w := m.as(owner, http.MethodPost, "/settings/sessions/"+session.String()+"/cancel", ""); w.Code != http.StatusNoContent {
		t.Fatalf("cancelar sesión: %d %s", w.Code, w.Body)
	}
	w := m.asPayer("customer", owner, http.MethodPost, sessionChargePath("customer", session))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Esa mesa ya no está corriendo.") {
		t.Errorf("cobró una sesión detenida: %d %s", w.Code, w.Body)
	}
	if got := len(m.core.Proposals()); got != 0 {
		t.Errorf("sesión detenida creó %d propuestas", got)
	}
}

func TestRejectedChargeProposalReleasesConnectionAndLeavesNoCharge(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	table := addTable(t, m, install, "Mesa 1")
	session := startTable(t, m, install, table)

	proposalStarted := make(chan struct{})
	releaseProposal := make(chan struct{})
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(proposalStarted)
		<-releaseProposal
		sale.Reply(w, http.StatusConflict, map[string]any{
			"error": map[string]string{"code": "rejected", "message": "Pase vencido."},
		})
	}))
	defer core.Close()
	client, err := sale.NewClient(core.URL, "reloj", saletest.Secret)
	if err != nil {
		t.Fatal(err)
	}

	config := m.db.Config().Copy()
	config.MaxConns = 1
	db, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	service := reloj.New(db, client, sale.Origins{}, slog.Default())
	proposalResult := make(chan error, 1)
	go func() {
		_, err := service.ProposeCharge(t.Context(), "expired", install, session, sale.CustomerScreen)
		proposalResult <- err
	}()

	select {
	case <-proposalStarted:
	case <-time.After(10 * time.Second):
		t.Fatal("SALE proposal request did not start")
	}

	queryCtx, cancel := context.WithTimeout(t.Context(), time.Second)
	var one int
	queryErr := db.QueryRow(queryCtx, `SELECT 1`).Scan(&one)
	cancel()
	close(releaseProposal)
	proposalErr := <-proposalResult
	if queryErr != nil {
		t.Errorf("database connection was held while SALE checked the pass: %v", queryErr)
	}
	if proposalErr == nil {
		t.Error("expected SALE to reject the expired pass")
	}

	var charges int
	if err := m.db.QueryRow(t.Context(), `
		SELECT count(*) FROM charges WHERE install_id = $1 AND session_id = $2`,
		install, session).Scan(&charges); err != nil {
		t.Fatal(err)
	}
	if charges != 0 {
		t.Errorf("rejected proposal left %d charges", charges)
	}
}

func TestPaymentPaidClosesSessionFromSavedChargeSnapshot(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	table := addTable(t, m, install, "Mesa 1")
	session := startTable(t, m, install, table)
	charge := proposeSessionCharge(t, m, "customer", session, install)

	var chargeSource string
	var chargeEndedAt time.Time
	var chargeTotal int64
	var extra bool
	if err := m.db.QueryRow(t.Context(), `SELECT source, ended_at, total_cents, extra FROM charges WHERE id = $1 AND install_id = $2`,
		charge, install).Scan(&chargeSource, &chargeEndedAt, &chargeTotal, &extra); err != nil {
		t.Fatal(err)
	}
	if chargeSource != "customer" || extra {
		t.Errorf("charge source = %q, extra = %v; want customer and not extra", chargeSource, extra)
	}
	payment := uuid.New()
	receiver := m.receiver(t)
	event := sale.Payment{
		InstallID:   install,
		PaymentID:   payment,
		AmountCents: 1,
		Metadata:    map[string]string{"charge_id": charge.String()},
	}
	if status := saletest.SendEvent(t, receiver, "evt_reloj_paid", sale.PaymentPaid, event); status != http.StatusNoContent {
		t.Fatalf("payment.paid: %d", status)
	}
	if status := saletest.SendEvent(t, receiver, "evt_reloj_paid", sale.PaymentPaid, event); status != http.StatusNoContent {
		t.Fatalf("repeated event: %d", status)
	}
	if status := saletest.SendEvent(t, receiver, "evt_reloj_paid_again", sale.PaymentPaid, event); status != http.StatusNoContent {
		t.Fatalf("payment repeated with another event ID: %d", status)
	}

	var gotPayment pgtype.UUID
	var paidAt pgtype.Timestamptz
	if err := m.db.QueryRow(t.Context(), `
		SELECT payment_id, paid_at FROM charges WHERE install_id = $1 AND id = $2`, install, charge).
		Scan(&gotPayment, &paidAt); err != nil {
		t.Fatal(err)
	}
	var status string
	var endedAt pgtype.Timestamptz
	var total int64
	var paidTwice bool
	if err := m.db.QueryRow(t.Context(), `
		SELECT status, ended_at, total_cents, paid_twice
		FROM sessions WHERE install_id = $1 AND id = $2`, install, session).
		Scan(&status, &endedAt, &total, &paidTwice); err != nil {
		t.Fatal(err)
	}
	if !gotPayment.Valid || uuid.UUID(gotPayment.Bytes) != payment || !paidAt.Valid {
		t.Errorf("charge payment snapshot: payment=%v paid_at=%v", gotPayment, paidAt)
	}
	if status != "paid" || !endedAt.Valid || !endedAt.Time.Equal(chargeEndedAt) ||
		total != chargeTotal || paidTwice {
		t.Errorf("session after payment: status=%q ended=%v total=%d paid_twice=%v", status, endedAt, total, paidTwice)
	}
}

func TestCashClosureRechecksTotalAndScopesInstall(t *testing.T) {
	m := newModule(t)
	owner, other := uuid.New(), uuid.New()
	ownerTable := addTable(t, m, owner, "Mesa 1")
	otherTable := addTable(t, m, other, "Mesa 2")
	saveRate(t, m, owner, reloj.Rate{HourCents: 6000, FractionMinutes: 15})
	saveRate(t, m, other, reloj.Rate{HourCents: 6000, FractionMinutes: 15})
	ownerSession := startTable(t, m, owner, ownerTable)
	otherSession := startTable(t, m, other, otherTable)
	path := "/settings/sessions/" + ownerSession.String() + "/cash"

	m.core.SignIn(nil)
	if w := m.do(http.MethodPost, path, `{"amount_cents":1500}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("sin pase pudo anotar efectivo: %d %s", w.Code, w.Body)
	}

	w := m.as(owner, http.MethodPost, path, `{"amount_cents":1499}`)
	var conflict struct {
		AmountCents int64  `json:"amount_cents"`
		Error       string `json:"error"`
	}
	if w.Code != http.StatusConflict || json.Unmarshal(w.Body.Bytes(), &conflict) != nil ||
		conflict.AmountCents != 1500 || conflict.Error != "El total cambió a $15.00. Revísalo y confirma." {
		t.Fatalf("el total desactualizado no pidió confirmación: %d %s", w.Code, w.Body)
	}

	var status string
	if err := m.db.QueryRow(t.Context(), `SELECT status FROM sessions WHERE install_id = $1 AND id = $2`,
		owner, ownerSession).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "running" {
		t.Fatalf("un total desactualizado cerró la sesión: %q", status)
	}

	if w := m.as(owner, http.MethodPost, "/settings/sessions/"+otherSession.String()+"/cash", `{"amount_cents":1500}`); w.Code != http.StatusNotFound {
		t.Errorf("el comercio encontró una sesión ajena: %d %s", w.Code, w.Body)
	}

	if w := m.as(owner, http.MethodPost, path, `{"amount_cents":1500}`); w.Code != http.StatusNoContent {
		t.Fatalf("cerrar en efectivo: %d %s", w.Code, w.Body)
	}
	var endedAt pgtype.Timestamptz
	var total int64
	if err := m.db.QueryRow(t.Context(), `
		SELECT status, ended_at, total_cents FROM sessions WHERE install_id = $1 AND id = $2`,
		owner, ownerSession).Scan(&status, &endedAt, &total); err != nil {
		t.Fatal(err)
	}
	if status != "cash" || !endedAt.Valid || total != 1500 {
		t.Errorf("cierre en efectivo = status %q, ended %v, total %d", status, endedAt, total)
	}
	var charges int
	if err := m.db.QueryRow(t.Context(), `SELECT count(*) FROM charges WHERE install_id = $1 AND session_id = $2`,
		owner, ownerSession).Scan(&charges); err != nil {
		t.Fatal(err)
	}
	if charges != 0 {
		t.Errorf("el cierre en efectivo creó %d cargos SALE", charges)
	}

	if err := m.db.QueryRow(t.Context(), `SELECT status FROM sessions WHERE install_id = $1 AND id = $2`,
		other, otherSession).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "running" {
		t.Errorf("la sesión de otro comercio cambió a %q", status)
	}
}

func TestLatePaymentAfterCashClosureMarksChargeExtra(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	table := addTable(t, m, install, "Mesa 1")
	session := startTable(t, m, install, table)
	charge := proposeSessionCharge(t, m, "customer", session, install)
	if _, err := m.db.Exec(t.Context(), `
		UPDATE sessions SET status = 'cash', ended_at = now(), total_cents = 1500
		WHERE install_id = $1 AND id = $2`, install, session); err != nil {
		t.Fatal(err)
	}

	if status := sendPaid(t, m, install, charge, uuid.New(), "evt_reloj_paid_after_cash"); status != http.StatusNoContent {
		t.Fatalf("payment.paid después del cierre en efectivo: %d", status)
	}
	var extra, paidTwice bool
	var status string
	if err := m.db.QueryRow(t.Context(), `
		SELECT c.extra, s.status, s.paid_twice
		FROM charges c JOIN sessions s ON s.install_id = c.install_id AND s.id = c.session_id
		WHERE c.install_id = $1 AND c.id = $2`, install, charge).
		Scan(&extra, &status, &paidTwice); err != nil {
		t.Fatal(err)
	}
	if !extra || status != "cash" || !paidTwice {
		t.Errorf("pago extra: extra=%v status=%q paid_twice=%v", extra, status, paidTwice)
	}
}

func TestDailySummaryUsesCDMXBoundariesAndIsolatesInstall(t *testing.T) {
	m := newModule(t)
	install, other := uuid.New(), uuid.New()
	location, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		t.Fatal(err)
	}
	previousDay := time.Now().In(location).AddDate(0, 0, -1)
	dayStart := time.Date(previousDay.Year(), previousDay.Month(), previousDay.Day(), 0, 0, 0, 0, location)
	date := dayStart.Format("2006-01-02")

	paidTable := addTable(t, m, install, "Mesa SALE")
	cashTable := addTable(t, m, install, "Mesa efectivo")
	cancelledTable := addTable(t, m, install, "Mesa cancelada")
	nextDayTable := addTable(t, m, install, "Mesa madrugada")
	otherTable := addTable(t, m, other, "Mesa ajena")
	paidSession := startTable(t, m, install, paidTable)
	cashSession := startTable(t, m, install, cashTable)
	cancelledSession := startTable(t, m, install, cancelledTable)
	nextDaySession := startTable(t, m, install, nextDayTable)
	otherSession := startTable(t, m, other, otherTable)

	paidAt := dayStart.Add(23*time.Hour + 59*time.Minute)
	nextDayPaidAt := dayStart.AddDate(0, 0, 1).Add(time.Minute)
	cashEndedAt := dayStart.Add(23*time.Hour + 50*time.Minute)
	cancelledAt := dayStart.Add(23*time.Hour + 59*time.Minute)
	for _, session := range []struct {
		install uuid.UUID
		id      uuid.UUID
		status  string
		endedAt time.Time
		total   int64
	}{
		{install, paidSession, "paid", paidAt, 1200},
		{install, cashSession, "cash", cashEndedAt, 2500},
		{install, cancelledSession, "cancelled", cancelledAt, 0},
		{install, nextDaySession, "paid", nextDayPaidAt, 3400},
		{other, otherSession, "paid", paidAt, 9900},
	} {
		if _, err := m.db.Exec(t.Context(), `
			UPDATE sessions SET started_at = $3::timestamptz - interval '1 hour', status = $4,
				ended_at = $3, total_cents = $5
			WHERE install_id = $1 AND id = $2`,
			session.install, session.id, session.endedAt, session.status, session.total); err != nil {
			t.Fatal(err)
		}
	}

	insertCharge := func(owner, session uuid.UUID, cents int64, paid time.Time, extra bool) {
		t.Helper()
		if _, err := m.db.Exec(t.Context(), `
			INSERT INTO charges (id, install_id, session_id, source, ended_at, minutes, fractions,
				total_cents, payment_id, paid_at, extra)
			VALUES ($1, $2, $3, 'customer', $4, 1, 1, $5, $6, $4, $7)`,
			uuid.New(), owner, session, paid, cents, uuid.New(), extra); err != nil {
			t.Fatal(err)
		}
	}
	insertCharge(install, paidSession, 1200, paidAt, false)
	insertCharge(install, nextDaySession, 3400, nextDayPaidAt, false)
	insertCharge(install, cashSession, 500, paidAt, true)
	insertCharge(other, otherSession, 9900, paidAt, false)

	type summary struct {
		Date          string `json:"date"`
		SaleCents     int64  `json:"sale_cents"`
		CashCents     int64  `json:"cash_cents"`
		Sessions      int64  `json:"sessions"`
		Cancelled     int64  `json:"cancelled"`
		ExtraCents    int64  `json:"extra_cents"`
		ExtraPayments []struct {
			TableName   string `json:"table_name"`
			Time        string `json:"time"`
			AmountCents int64  `json:"amount_cents"`
		} `json:"extra_payments"`
	}
	w := m.as(install, http.MethodGet, "/settings/summary?date="+date, "")
	var got summary
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("resumen del día: %d %s", w.Code, w.Body)
	}
	if got.Date != date || got.SaleCents != 1200 || got.CashCents != 2500 ||
		got.Sessions != 2 || got.Cancelled != 1 || got.ExtraCents != 500 {
		t.Errorf("resumen del día = %+v", got)
	}
	if len(got.ExtraPayments) != 1 || got.ExtraPayments[0].TableName != "Mesa efectivo" ||
		got.ExtraPayments[0].Time != "23:59" || got.ExtraPayments[0].AmountCents != 500 {
		t.Errorf("pagos extra = %+v", got.ExtraPayments)
	}

	w = m.as(other, http.MethodGet, "/settings/summary?date="+date, "")
	var otherSummary summary
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &otherSummary) != nil ||
		otherSummary.SaleCents != 9900 || otherSummary.CashCents != 0 || otherSummary.ExtraCents != 0 {
		t.Errorf("resumen de otro comercio: %d %s", w.Code, w.Body)
	}
}

func TestDailySummaryDefaultsToTodayAndRejectsInvalidOrFutureDates(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	location, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().In(location).Format("2006-01-02")

	w := m.as(install, http.MethodGet, "/settings/summary", "")
	var out struct {
		Date string `json:"date"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Date != today {
		t.Errorf("fecha predeterminada = %d %s, quiero %s", w.Code, w.Body, today)
	}
	for _, date := range []string{
		"no-es-fecha",
		time.Now().In(location).AddDate(0, 0, 1).Format("2006-01-02"),
	} {
		if w := m.as(install, http.MethodGet, "/settings/summary?date="+date, ""); w.Code != http.StatusBadRequest {
			t.Errorf("aceptó fecha inválida o futura %q: %d %s", date, w.Code, w.Body)
		}
	}
}

func TestSecondPaidChargeMarksSessionPaidTwice(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	table := addTable(t, m, install, "Mesa 1")
	session := startTable(t, m, install, table)
	first := proposeSessionCharge(t, m, "team", session, install)
	second := proposeSessionCharge(t, m, "customer", session, install)
	if first == second {
		t.Fatal("proposals reused a charge ID")
	}
	firstPayment, secondPayment := uuid.New(), uuid.New()
	receiver := m.receiver(t)
	for index, charge := range []uuid.UUID{first, second} {
		eventID := fmt.Sprintf("evt_reloj_paid_twice_%d", index)
		if status := saletest.SendEvent(t, receiver, eventID, sale.PaymentPaid, sale.Payment{
			InstallID: install, PaymentID: []uuid.UUID{firstPayment, secondPayment}[index],
			AmountCents: 1, Metadata: map[string]string{"charge_id": charge.String()},
		}); status != http.StatusNoContent {
			t.Fatalf("payment %d: %d", index+1, status)
		}
	}
	var status string
	var sessionEndedAt pgtype.Timestamptz
	var sessionTotal int64
	var paidTwice bool
	if err := m.db.QueryRow(t.Context(), `
		SELECT status, ended_at, total_cents, paid_twice
		FROM sessions WHERE install_id = $1 AND id = $2`,
		install, session).Scan(&status, &sessionEndedAt, &sessionTotal, &paidTwice); err != nil {
		t.Fatal(err)
	}
	var firstEndedAt time.Time
	var firstTotal int64
	if err := m.db.QueryRow(t.Context(), `
		SELECT ended_at, total_cents FROM charges WHERE install_id = $1 AND id = $2`,
		install, first).Scan(&firstEndedAt, &firstTotal); err != nil {
		t.Fatal(err)
	}
	if status != "paid" || !sessionEndedAt.Valid || !sessionEndedAt.Time.Equal(firstEndedAt) ||
		sessionTotal != firstTotal || !paidTwice {
		t.Errorf("session after second payment: status=%q ended=%v total=%d paid_twice=%v",
			status, sessionEndedAt, sessionTotal, paidTwice)
	}
	var extra bool
	if err := m.db.QueryRow(t.Context(), `SELECT extra FROM charges WHERE install_id = $1 AND id = $2`,
		install, second).Scan(&extra); err != nil {
		t.Fatal(err)
	}
	if !extra {
		t.Error("second payment was not marked extra")
	}
}

func TestPaymentAfterCancellationMarksPaidTwiceWithoutReopeningSession(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	table := addTable(t, m, install, "Mesa 1")
	session := startTable(t, m, install, table)
	charge := proposeSessionCharge(t, m, "customer", session, install)
	if w := m.as(install, http.MethodPost, "/settings/sessions/"+session.String()+"/cancel", ""); w.Code != http.StatusNoContent {
		t.Fatalf("cancelar sesión: %d %s", w.Code, w.Body)
	}
	var cancelledAt pgtype.Timestamptz
	if err := m.db.QueryRow(t.Context(), `SELECT ended_at FROM sessions WHERE install_id = $1 AND id = $2`,
		install, session).Scan(&cancelledAt); err != nil {
		t.Fatal(err)
	}
	if status := sendPaid(t, m, install, charge, uuid.New(), "evt_reloj_cancelled_paid"); status != http.StatusNoContent {
		t.Fatalf("payment after cancellation: %d", status)
	}
	var status string
	var endedAt pgtype.Timestamptz
	var total int64
	var paidTwice bool
	var extra bool
	if err := m.db.QueryRow(t.Context(), `
		SELECT s.status, s.ended_at, s.total_cents, s.paid_twice, c.extra
		FROM sessions s JOIN charges c ON c.install_id = s.install_id AND c.session_id = s.id
		WHERE s.install_id = $1 AND s.id = $2`, install, session).
		Scan(&status, &endedAt, &total, &paidTwice, &extra); err != nil {
		t.Fatal(err)
	}
	if status != "cancelled" || !endedAt.Valid || !endedAt.Time.Equal(cancelledAt.Time) ||
		total != 0 || !paidTwice || !extra {
		t.Errorf("session after late payment: status=%q ended=%v total=%d paid_twice=%v extra=%v",
			status, endedAt, total, paidTwice, extra)
	}
}

func TestUnknownAndCrossInstallPaidEventsAreAcknowledged(t *testing.T) {
	m := newModule(t)
	owner, other := uuid.New(), uuid.New()
	table := addTable(t, m, owner, "Mesa 1")
	session := startTable(t, m, owner, table)
	charge := proposeSessionCharge(t, m, "team", session, owner)
	receiver := m.receiver(t)

	unknownCharge := uuid.New()
	for _, test := range []struct {
		install uuid.UUID
		charge  uuid.UUID
		eventID string
	}{
		{other, charge, "evt_reloj_other_install"},
		{owner, unknownCharge, "evt_reloj_unknown_charge"},
	} {
		if status := saletest.SendEvent(t, receiver, test.eventID, sale.PaymentPaid, sale.Payment{
			InstallID: test.install, PaymentID: uuid.New(), Metadata: map[string]string{"charge_id": test.charge.String()},
		}); status != http.StatusNoContent {
			t.Errorf("unknown charge response: %d", status)
		}
	}
	if status := saletest.SendEvent(t, receiver, "evt_reloj_payer_forgotten", sale.PayerForgotten, sale.Payment{
		InstallID: owner,
	}); status != http.StatusNoContent {
		t.Errorf("payer.forgotten response: %d", status)
	}
	if got := m.logs.String(); !strings.Contains(got, unknownCharge.String()) {
		t.Errorf("unknown charge was not safely logged: %s", got)
	}
	var paidAt pgtype.Timestamptz
	if err := m.db.QueryRow(t.Context(), `SELECT paid_at FROM charges WHERE install_id = $1 AND id = $2`,
		owner, charge).Scan(&paidAt); err != nil {
		t.Fatal(err)
	}
	if paidAt.Valid {
		t.Errorf("unknown or cross-install event paid the charge at %s", paidAt.Time)
	}
}

func TestPaymentClosedOutsideClosesRunningSessionAsCash(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	table := addTable(t, m, install, "Mesa 1")
	session := startTable(t, m, install, table)
	charge := proposeSessionCharge(t, m, "team", session, install)
	closed := sale.Payment{
		InstallID: install, PaymentID: uuid.New(), AmountCents: 2500,
		Metadata: map[string]string{"charge_id": charge.String()},
	}
	receiver := m.receiver(t)
	for _, eventID := range []string{"evt_reloj_closed", "evt_reloj_closed", "evt_reloj_closed_again"} {
		if status := saletest.SendEvent(t, receiver, eventID, reloj.EventClosedOutside, closed); status != http.StatusNoContent {
			t.Fatalf("payment.closed_outside: %d", status)
		}
	}

	var status string
	var total int64
	if err := m.db.QueryRow(t.Context(), `SELECT status, total_cents FROM sessions WHERE install_id = $1 AND id = $2`,
		install, session).Scan(&status, &total); err != nil {
		t.Fatal(err)
	}
	if status != "cash" || total != 2500 {
		t.Errorf("session = %q with %d cents; want cash with 2500", status, total)
	}
	var paid int
	if err := m.db.QueryRow(t.Context(), `SELECT count(*) FROM charges WHERE install_id = $1 AND payment_id IS NOT NULL`,
		install).Scan(&paid); err != nil {
		t.Fatal(err)
	}
	if paid != 0 {
		t.Errorf("closing outside SALE marked %d charges as SALE payments", paid)
	}

	other := sale.Payment{InstallID: uuid.New(), PaymentID: uuid.New(), AmountCents: 1, Metadata: closed.Metadata}
	if got := saletest.SendEvent(t, receiver, "evt_reloj_closed_other", reloj.EventClosedOutside, other); got != http.StatusNoContent {
		t.Errorf("closed event of another install: %d", got)
	}
}
