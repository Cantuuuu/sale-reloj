package reloj

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"modulo/kit/sale"
)

var ErrTotalChanged = errors.New("session total changed")

func (s *Service) RecordCash(ctx context.Context, install, sessionID uuid.UUID, amountCents int64) (int64, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin cash closure: %w", err)
	}
	defer tx.Rollback(ctx)

	if err := lockInstall(ctx, tx, install); err != nil {
		return 0, fmt.Errorf("lock cash closure: %w", err)
	}

	var status string
	var startedAt, now time.Time
	var rate Rate
	err = tx.QueryRow(ctx, `
		SELECT status, started_at, hour_cents, fraction_minutes, tolerance_minutes, minimum_cents, now()
		FROM sessions WHERE install_id = $1 AND id = $2
		FOR UPDATE`, install, sessionID).
		Scan(&status, &startedAt, &rate.HourCents, &rate.FractionMinutes,
			&rate.ToleranceMinutes, &rate.MinimumCents, &now)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("read cash session: %w", err)
	}
	if status != "running" {
		return 0, ErrSessionNotRunning
	}

	totalCents := CalculateTotal(now.Sub(startedAt), rate).TotalCents
	if amountCents != totalCents {
		return totalCents, ErrTotalChanged
	}

	if _, err := tx.Exec(ctx, `
		UPDATE sessions SET status = 'cash', ended_at = now(), total_cents = $3
		WHERE install_id = $1 AND id = $2 AND status = 'running'`,
		install, sessionID, totalCents); err != nil {
		return 0, fmt.Errorf("close cash session: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit cash closure: %w", err)
	}
	return totalCents, nil
}

func formatCents(cents int64) string {
	return fmt.Sprintf("$%d.%02d", cents/100, cents%100)
}

func (s *Service) recordCash(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		sale.ReplyError(w, http.StatusBadRequest, "No encontramos ese turno.")
		return
	}
	var in struct {
		AmountCents *int64 `json:"amount_cents"`
	}
	if !sale.ReadJSON(w, r, &in) {
		return
	}
	if in.AmountCents == nil {
		sale.ReplyError(w, http.StatusBadRequest, "Revisa el total que aparece en pantalla.")
		return
	}

	totalCents, err := s.RecordCash(r.Context(), merchant.InstallID, id, *in.AmountCents)
	if errors.Is(err, ErrTotalChanged) {
		sale.Reply(w, http.StatusConflict, map[string]any{
			"amount_cents": totalCents,
			"error":        fmt.Sprintf("El total cambió a %s. Revísalo y confirma.", formatCents(totalCents)),
		})
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
