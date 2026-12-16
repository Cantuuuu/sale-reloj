package reloj

import (
	"context"
	"errors"
	"fmt"
	"time"
	_ "time/tzdata"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	mexicoCityZone = "America/Mexico_City"
	dateLayout     = "2006-01-02"
)

var (
	ErrInvalidSummaryDate = errors.New("invalid summary date")
	ErrFutureSummaryDate  = errors.New("future summary date")
)

type DailySummary struct {
	Date          string         `json:"date"`
	SaleCents     int64          `json:"sale_cents"`
	CashCents     int64          `json:"cash_cents"`
	Sessions      int64          `json:"sessions"`
	Cancelled     int64          `json:"cancelled"`
	ExtraCents    int64          `json:"extra_cents"`
	ExtraPayments []ExtraPayment `json:"extra_payments"`
}

type ExtraPayment struct {
	TableName   string `json:"table_name"`
	Time        string `json:"time"`
	AmountCents int64  `json:"amount_cents"`
}

func (s *Service) Summary(ctx context.Context, install uuid.UUID, requestedDate string) (DailySummary, error) {
	location, err := time.LoadLocation(mexicoCityZone)
	if err != nil {
		return DailySummary{}, fmt.Errorf("load Mexico City timezone: %w", err)
	}
	date, start, end, err := summaryDateRange(requestedDate, time.Now(), location)
	if err != nil {
		return DailySummary{}, err
	}

	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return DailySummary{}, fmt.Errorf("begin daily summary: %w", err)
	}
	defer tx.Rollback(ctx)

	out := DailySummary{Date: date, ExtraPayments: make([]ExtraPayment, 0)}
	if err := tx.QueryRow(ctx, `
		SELECT
			COALESCE(SUM(total_cents) FILTER (WHERE extra = false), 0),
			COALESCE(SUM(total_cents) FILTER (WHERE extra = true), 0)
		FROM charges
		WHERE install_id = $1 AND payment_id IS NOT NULL
		  AND paid_at >= $2 AND paid_at < $3`,
		install, start, end).Scan(&out.SaleCents, &out.ExtraCents); err != nil {
		return DailySummary{}, fmt.Errorf("read daily payments: %w", err)
	}
	if err := tx.QueryRow(ctx, `
		SELECT
			COALESCE(SUM(total_cents) FILTER (WHERE status = 'cash'), 0),
			COUNT(*) FILTER (WHERE status IN ('paid', 'cash')),
			COUNT(*) FILTER (WHERE status = 'cancelled')
		FROM sessions
		WHERE install_id = $1 AND ended_at >= $2 AND ended_at < $3`,
		install, start, end).Scan(&out.CashCents, &out.Sessions, &out.Cancelled); err != nil {
		return DailySummary{}, fmt.Errorf("read daily sessions: %w", err)
	}

	rows, err := tx.Query(ctx, `
		SELECT t.name, to_char(c.paid_at AT TIME ZONE 'America/Mexico_City', 'HH24:MI'), c.total_cents
		FROM charges c
		JOIN sessions s ON s.install_id = c.install_id AND s.id = c.session_id
		JOIN tables t ON t.install_id = s.install_id AND t.id = s.table_id
		WHERE c.install_id = $1 AND c.payment_id IS NOT NULL AND c.extra
		  AND c.paid_at >= $2 AND c.paid_at < $3
		ORDER BY c.paid_at, c.id`, install, start, end)
	if err != nil {
		return DailySummary{}, fmt.Errorf("list extra payments: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var payment ExtraPayment
		if err := rows.Scan(&payment.TableName, &payment.Time, &payment.AmountCents); err != nil {
			return DailySummary{}, fmt.Errorf("scan extra payment: %w", err)
		}
		out.ExtraPayments = append(out.ExtraPayments, payment)
	}
	if err := rows.Err(); err != nil {
		return DailySummary{}, fmt.Errorf("iterate extra payments: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return DailySummary{}, fmt.Errorf("commit daily summary: %w", err)
	}
	return out, nil
}

func summaryDateRange(requestedDate string, now time.Time, location *time.Location) (string, time.Time, time.Time, error) {
	today := now.In(location)
	if requestedDate == "" {
		requestedDate = today.Format(dateLayout)
	}
	start, err := time.ParseInLocation(dateLayout, requestedDate, location)
	if err != nil || start.Format(dateLayout) != requestedDate {
		return "", time.Time{}, time.Time{}, ErrInvalidSummaryDate
	}
	todayStart := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, location)
	if start.After(todayStart) {
		return "", time.Time{}, time.Time{}, ErrFutureSummaryDate
	}
	return requestedDate, start, start.AddDate(0, 0, 1), nil
}
