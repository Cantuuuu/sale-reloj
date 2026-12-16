package reloj

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"modulo/kit/sale"
)

var ErrSessionNotRunning = errors.New("session is not running")

func (s *Service) ProposeCharge(ctx context.Context, pass string, install, sessionID uuid.UUID, screen sale.Screen) (string, error) {
	if install == uuid.Nil || sessionID == uuid.Nil || (screen != sale.CustomerScreen && screen != sale.TeamScreen) {
		return "", ErrInvalidTable
	}

	var tableName, status string
	var startedAt, endedAt time.Time
	var rate Rate
	err := s.db.QueryRow(ctx, `
		SELECT t.name, s.status, s.started_at, s.hour_cents, s.fraction_minutes,
		       s.tolerance_minutes, s.minimum_cents, now()
		FROM sessions s
		JOIN tables t ON t.install_id = s.install_id AND t.id = s.table_id
		WHERE s.install_id = $1 AND s.id = $2
		`, install, sessionID).
		Scan(&tableName, &status, &startedAt, &rate.HourCents, &rate.FractionMinutes,
			&rate.ToleranceMinutes, &rate.MinimumCents, &endedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("read running session: %w", err)
	}
	if status != "running" {
		return "", ErrSessionNotRunning
	}

	calculation := CalculateTotal(endedAt.Sub(startedAt), rate)
	concept := chargeConcept(tableName, calculation.Minutes)
	chargeID := uuid.New()
	proposalID, err := s.sale.ProposeFrom(ctx, screen, sale.Proposal{
		SessionToken: pass,
		InstallID:    install,
		AmountCents:  calculation.TotalCents,
		Concept:      concept,
		Metadata:     map[string]string{"charge_id": chargeID.String()},
	})
	if err != nil {
		return "", err
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("begin time charge confirmation: %w", err)
	}
	defer tx.Rollback(ctx)

	var currentStatus string
	err = tx.QueryRow(ctx, `
		SELECT status FROM sessions
		WHERE install_id = $1 AND id = $2
		FOR UPDATE`, install, sessionID).Scan(&currentStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("confirm running session: %w", err)
	}
	if currentStatus != "running" {
		return "", ErrSessionNotRunning
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO charges (id, install_id, session_id, source, ended_at, minutes, fractions, total_cents)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		chargeID, install, sessionID, string(screen), endedAt, calculation.Minutes,
		calculation.Fractions, calculation.TotalCents); err != nil {
		return "", fmt.Errorf("save time charge: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit time charge: %w", err)
	}
	return proposalID, nil
}

func chargeConcept(tableName string, minutes int64) string {
	timeLabel := fmt.Sprintf(" · %d h %02d min", minutes/60, minutes%60)
	table := []rune(tableName)
	maxTableRunes := 40 - utf8.RuneCountInString(timeLabel)
	if len(table) > maxTableRunes {
		table = table[:maxTableRunes]
	}
	return string(table) + timeLabel
}

func (s *Service) MarkPaid(ctx context.Context, tx pgx.Tx, paid sale.Payment) error {
	chargeID, err := uuid.Parse(paid.Metadata["charge_id"])
	if err != nil {
		s.log.Warn("payment has no charge id", "install_id", paid.InstallID)
		return nil
	}

	var sessionID uuid.UUID
	var chargeEndedAt time.Time
	var chargeTotal int64
	var paymentID pgtype.UUID
	var sessionStatus string
	err = tx.QueryRow(ctx, `
		SELECT c.session_id, c.ended_at, c.total_cents, c.payment_id, s.status
		FROM charges c
		JOIN sessions s ON s.install_id = c.install_id AND s.id = c.session_id
		WHERE c.install_id = $1 AND c.id = $2
		FOR UPDATE OF c, s`, paid.InstallID, chargeID).
		Scan(&sessionID, &chargeEndedAt, &chargeTotal, &paymentID, &sessionStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		s.log.Warn("payment references an unknown charge", "install_id", paid.InstallID, "charge_id", chargeID)
		return nil
	}
	if err != nil {
		return fmt.Errorf("read paid time charge: %w", err)
	}
	if paymentID.Valid {
		return nil
	}
	if paid.PaymentID == uuid.Nil {
		return errors.New("payment has no payment id")
	}
	extra := sessionStatus != "running"
	if _, err := tx.Exec(ctx, `
		UPDATE charges SET payment_id = $3, paid_at = $4, extra = $5
		WHERE install_id = $1 AND id = $2 AND payment_id IS NULL`,
		paid.InstallID, chargeID, paid.PaymentID, paid.PaidAt, extra); err != nil {
		return fmt.Errorf("mark time charge paid: %w", err)
	}

	switch sessionStatus {
	case "running":
		_, err = tx.Exec(ctx, `
			UPDATE sessions SET status = 'paid', ended_at = $3, total_cents = $4
			WHERE install_id = $1 AND id = $2`, paid.InstallID, sessionID, chargeEndedAt, chargeTotal)
	case "paid", "cash", "cancelled":
		_, err = tx.Exec(ctx, `
			UPDATE sessions SET paid_twice = true WHERE install_id = $1 AND id = $2`,
			paid.InstallID, sessionID)
	default:
		return fmt.Errorf("unexpected session status %q", sessionStatus)
	}
	if err != nil {
		return fmt.Errorf("close paid time session: %w", err)
	}
	return nil
}

// EventClosedOutside is sent when the business closes a charge as paid outside SALE, for example in cash.
const EventClosedOutside = "payment.closed_outside"

// Handlers are the events the module listens to.
func (s *Service) Handlers() sale.Handlers {
	return sale.Handlers{sale.PaymentPaid: s.MarkPaid, EventClosedOutside: s.MarkClosedOutside}
}

// MarkClosedOutside closes a running table as cash when the owner closed its charge outside SALE.
// It is not a SALE payment: the amount is what the owner says they received.
func (s *Service) MarkClosedOutside(ctx context.Context, tx pgx.Tx, closed sale.Payment) error {
	chargeID, err := uuid.Parse(closed.Metadata["charge_id"])
	if err != nil {
		s.log.Warn("closed charge has no charge id", "install_id", closed.InstallID)
		return nil
	}
	var sessionID uuid.UUID
	var chargeEndedAt time.Time
	var chargeTotal int64
	var sessionStatus string
	err = tx.QueryRow(ctx, `
		SELECT c.session_id, c.ended_at, c.total_cents, s.status
		FROM charges c
		JOIN sessions s ON s.install_id = c.install_id AND s.id = c.session_id
		WHERE c.install_id = $1 AND c.id = $2
		FOR UPDATE OF s`, closed.InstallID, chargeID).
		Scan(&sessionID, &chargeEndedAt, &chargeTotal, &sessionStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		s.log.Warn("closed charge is unknown", "install_id", closed.InstallID, "charge_id", chargeID)
		return nil
	}
	if err != nil {
		return fmt.Errorf("read closed time charge: %w", err)
	}
	if sessionStatus != "running" {
		return nil
	}
	total := closed.AmountCents
	if total <= 0 {
		total = chargeTotal
	}
	if _, err := tx.Exec(ctx, `
		UPDATE sessions SET status = 'cash', ended_at = $3, total_cents = $4
		WHERE install_id = $1 AND id = $2 AND status = 'running'`,
		closed.InstallID, sessionID, chargeEndedAt, total); err != nil {
		return fmt.Errorf("close session paid outside SALE: %w", err)
	}
	return nil
}
