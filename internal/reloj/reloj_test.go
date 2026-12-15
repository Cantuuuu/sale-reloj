package reloj_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"modulo/internal/reloj"
	"modulo/kit/sale"
	"modulo/kit/saletest"
	"modulo/migrations"
)

type module struct {
	core   *saletest.Core
	db     *pgxpool.Pool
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
	clock := reloj.New(db, core.Client(t, "reloj"), origins, slog.New(slog.DiscardHandler))
	routes := http.NewServeMux()
	clock.Routes(routes)
	return module{core: core, db: db, routes: routes}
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

func TestPublicTableListIncludesServerClockAndOnlyActiveTables(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	active := addTable(t, m, install, "Mesa 1")
	inactive := addTable(t, m, install, "Mesa 2")
	if w := m.as(install, http.MethodPut, "/settings/tables/"+inactive.String(), `{"active":false}`); w.Code != http.StatusNoContent {
		t.Fatalf("dar de baja: %d %s", w.Code, w.Body)
	}
	saveRate(t, m, install, reloj.Rate{HourCents: 6000, FractionMinutes: 15})
	startTable(t, m, install, active)

	w := m.do(http.MethodGet, "/tables?install_id="+install.String(), "")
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

func TestCustomerAndTeamScreensRemainPlaceholders(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	for _, path := range []string{"/?install_id=" + install.String(), "/team?install_id=" + install.String()} {
		w := m.do(http.MethodGet, path, "")
		if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "sale:ready") {
			t.Errorf("%s no es un placeholder: %d %s", path, w.Code, w.Body)
		}
		if strings.HasPrefix(path, "/?") && strings.Contains(w.Body.String(), "Cobro por tiempo") {
			t.Errorf("%s repite la marca del módulo: %d %s", path, w.Code, w.Body)
		}
	}
}
