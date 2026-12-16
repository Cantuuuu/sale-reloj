package reloj

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"modulo/kit/sale"
)

const maxTables = 50

var (
	ErrInvalidTable = errors.New("invalid table")
	ErrInvalidRate  = errors.New("invalid rate")
	ErrTableLimit   = errors.New("table limit reached")
	ErrDuplicate    = errors.New("duplicate table")
	ErrNotFound     = errors.New("not found")
	ErrRunning      = errors.New("table is running")
	ErrInactive     = errors.New("table is inactive")

	defaultRate = Rate{HourCents: 6000, FractionMinutes: 15}
)

type Service struct {
	db      *pgxpool.Pool
	sale    *sale.Client
	origins sale.Origins
	log     *slog.Logger
}

func New(db *pgxpool.Pool, client *sale.Client, origins sale.Origins, log *slog.Logger) *Service {
	return &Service{db: db, sale: client, origins: origins, log: log}
}

type Rate struct {
	HourCents        int64 `json:"hour_cents"`
	FractionMinutes  int   `json:"fraction_minutes"`
	ToleranceMinutes int   `json:"tolerance_minutes"`
	MinimumCents     int64 `json:"minimum_cents"`
}

type Calculation struct {
	Minutes    int64
	Fractions  int64
	TotalCents int64
}

type TableView struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	Active     bool       `json:"active"`
	Running    bool       `json:"running"`
	SessionID  *uuid.UUID `json:"session_id,omitempty"`
	StartedAt  *time.Time `json:"started_at"`
	Minutes    int64      `json:"minutes"`
	Fractions  int64      `json:"fractions"`
	TotalCents int64      `json:"total_cents"`
	Rate       *Rate      `json:"rate,omitempty"`
}

type TableList struct {
	Now    time.Time   `json:"now"`
	Rate   Rate        `json:"rate"`
	Tables []TableView `json:"tables"`
}

func CalculateTotal(elapsed time.Duration, rate Rate) Calculation {
	if validateRate(rate) != nil {
		return Calculation{}
	}
	seconds := int64(elapsed / time.Second)
	if seconds < 0 {
		seconds = 0
	}
	minutes := (seconds + 59) / 60
	fractionSeconds := int64(rate.FractionMinutes) * 60
	chargeableSeconds := seconds - int64(rate.ToleranceMinutes)*60
	fractions := int64(1)
	if chargeableSeconds > 0 {
		fractions = (chargeableSeconds + fractionSeconds - 1) / fractionSeconds
	}
	perFraction := (rate.HourCents*int64(rate.FractionMinutes) + 30) / 60
	total := fractions * perFraction
	if total < rate.MinimumCents {
		total = rate.MinimumCents
	}
	return Calculation{Minutes: minutes, Fractions: fractions, TotalCents: total}
}

func validateRate(rate Rate) error {
	if rate.HourCents < 100 || rate.HourCents > 500000 ||
		!contains([]int{1, 5, 10, 15, 30, 60}, rate.FractionMinutes) ||
		rate.ToleranceMinutes < 0 || rate.ToleranceMinutes >= rate.FractionMinutes ||
		rate.MinimumCents < 0 || rate.MinimumCents > 500000 {
		return ErrInvalidRate
	}
	return nil
}

func contains(values []int, target int) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func normalizeTableName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 30 {
		return "", ErrInvalidTable
	}
	return name, nil
}

func (s *Service) Rate(ctx context.Context, install uuid.UUID) (Rate, error) {
	var rate Rate
	err := s.db.QueryRow(ctx, `
		SELECT hour_cents, fraction_minutes, tolerance_minutes, minimum_cents
		FROM rates WHERE install_id = $1`, install).
		Scan(&rate.HourCents, &rate.FractionMinutes, &rate.ToleranceMinutes, &rate.MinimumCents)
	if errors.Is(err, pgx.ErrNoRows) {
		return defaultRate, nil
	}
	if err != nil {
		return Rate{}, fmt.Errorf("read rate: %w", err)
	}
	return rate, nil
}

func (s *Service) SetRate(ctx context.Context, install uuid.UUID, rate Rate) error {
	if err := validateRate(rate); err != nil {
		return err
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin rate update: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := lockInstall(ctx, tx, install); err != nil {
		return fmt.Errorf("lock rate update: %w", err)
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO rates (install_id, hour_cents, fraction_minutes, tolerance_minutes, minimum_cents)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (install_id) DO UPDATE
		SET hour_cents = excluded.hour_cents,
		    fraction_minutes = excluded.fraction_minutes,
		    tolerance_minutes = excluded.tolerance_minutes,
		    minimum_cents = excluded.minimum_cents`,
		install, rate.HourCents, rate.FractionMinutes, rate.ToleranceMinutes, rate.MinimumCents)
	if err != nil {
		return fmt.Errorf("save rate: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit rate update: %w", err)
	}
	return nil
}

func (s *Service) AddTable(ctx context.Context, install uuid.UUID, name string) (uuid.UUID, error) {
	name, err := normalizeTableName(name)
	if err != nil {
		return uuid.Nil, err
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("begin table insert: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := lockInstall(ctx, tx, install); err != nil {
		return uuid.Nil, fmt.Errorf("lock table insert: %w", err)
	}
	var active int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM tables WHERE install_id = $1 AND active`, install).Scan(&active); err != nil {
		return uuid.Nil, fmt.Errorf("count tables: %w", err)
	}
	if active >= maxTables {
		return uuid.Nil, ErrTableLimit
	}
	id := uuid.New()
	_, err = tx.Exec(ctx, `INSERT INTO tables (id, install_id, name) VALUES ($1, $2, $3)`, id, install, name)
	if isUniqueViolation(err) {
		return uuid.Nil, ErrDuplicate
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert table: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, fmt.Errorf("commit table insert: %w", err)
	}
	return id, nil
}

func (s *Service) UpdateTable(ctx context.Context, install, id uuid.UUID, name *string, active *bool) error {
	if name == nil && active == nil {
		return ErrInvalidTable
	}
	if name != nil {
		normalized, err := normalizeTableName(*name)
		if err != nil {
			return err
		}
		name = &normalized
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin table update: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := lockInstall(ctx, tx, install); err != nil {
		return fmt.Errorf("lock table update: %w", err)
	}
	var currentName string
	var currentActive bool
	err = tx.QueryRow(ctx, `SELECT name, active FROM tables WHERE install_id = $1 AND id = $2 FOR UPDATE`,
		install, id).Scan(&currentName, &currentActive)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read table: %w", err)
	}
	nextName, nextActive := currentName, currentActive
	if name != nil {
		nextName = *name
	}
	if active != nil {
		nextActive = *active
	}
	if currentActive && !nextActive {
		var running bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM sessions WHERE install_id = $1 AND table_id = $2 AND status = 'running'
			)`, install, id).Scan(&running); err != nil {
			return fmt.Errorf("check running session: %w", err)
		}
		if running {
			return ErrRunning
		}
	}
	if !currentActive && nextActive {
		var count int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM tables WHERE install_id = $1 AND active`, install).Scan(&count); err != nil {
			return fmt.Errorf("count active tables: %w", err)
		}
		if count >= maxTables {
			return ErrTableLimit
		}
	}
	_, err = tx.Exec(ctx, `UPDATE tables SET name = $3, active = $4 WHERE install_id = $1 AND id = $2`,
		install, id, nextName, nextActive)
	if isUniqueViolation(err) {
		return ErrDuplicate
	}
	if err != nil {
		return fmt.Errorf("update table: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit table update: %w", err)
	}
	return nil
}

func (s *Service) Start(ctx context.Context, install, tableID uuid.UUID) (uuid.UUID, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("begin session: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := lockInstall(ctx, tx, install); err != nil {
		return uuid.Nil, fmt.Errorf("lock session: %w", err)
	}
	var active bool
	err = tx.QueryRow(ctx, `SELECT active FROM tables WHERE install_id = $1 AND id = $2 FOR UPDATE`,
		install, tableID).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("read table: %w", err)
	}
	if !active {
		return uuid.Nil, ErrInactive
	}
	var running bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM sessions WHERE install_id = $1 AND table_id = $2 AND status = 'running')`,
		install, tableID).Scan(&running); err != nil {
		return uuid.Nil, fmt.Errorf("check running session: %w", err)
	}
	if running {
		return uuid.Nil, ErrRunning
	}
	rate, err := rateForUpdate(ctx, tx, install)
	if err != nil {
		return uuid.Nil, fmt.Errorf("read session rate: %w", err)
	}
	id := uuid.New()
	_, err = tx.Exec(ctx, `
		INSERT INTO sessions (
			id, install_id, table_id, hour_cents, fraction_minutes, tolerance_minutes, minimum_cents, status
		) VALUES ($1, $2, $3, $4, $5, $6, $7, 'running')`,
		id, install, tableID, rate.HourCents, rate.FractionMinutes, rate.ToleranceMinutes, rate.MinimumCents)
	if isUniqueViolation(err) {
		return uuid.Nil, ErrRunning
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert session: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, fmt.Errorf("commit session: %w", err)
	}
	return id, nil
}

func (s *Service) Cancel(ctx context.Context, install, sessionID uuid.UUID) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin cancellation: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := lockInstall(ctx, tx, install); err != nil {
		return fmt.Errorf("lock cancellation: %w", err)
	}
	result, err := tx.Exec(ctx, `
		UPDATE sessions SET status = 'cancelled', ended_at = now(), total_cents = 0
		WHERE install_id = $1 AND id = $2 AND status = 'running'`, install, sessionID)
	if err != nil {
		return fmt.Errorf("cancel session: %w", err)
	}
	if result.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit cancellation: %w", err)
	}
	return nil
}

func (s *Service) Tables(ctx context.Context, install uuid.UUID, activeOnly bool) (TableList, error) {
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return TableList{}, fmt.Errorf("begin table list: %w", err)
	}
	defer tx.Rollback(ctx)
	var out TableList
	if err := tx.QueryRow(ctx, `SELECT now()`).Scan(&out.Now); err != nil {
		return TableList{}, fmt.Errorf("read server time: %w", err)
	}
	out.Tables = make([]TableView, 0)
	out.Rate, err = rateInTransaction(ctx, tx, install)
	if err != nil {
		return TableList{}, fmt.Errorf("read current rate: %w", err)
	}
	rows, err := tx.Query(ctx, `
		SELECT t.id, t.name, t.active, s.id, s.started_at,
		       s.hour_cents, s.fraction_minutes, s.tolerance_minutes, s.minimum_cents
		FROM tables t
		LEFT JOIN sessions s ON s.install_id = t.install_id AND s.table_id = t.id AND s.status = 'running'
		WHERE t.install_id = $1 AND ($2 = false OR t.active)
		ORDER BY t.created_at, t.name`, install, activeOnly)
	if err != nil {
		return TableList{}, fmt.Errorf("list tables: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item TableView
		var sessionID pgtype.UUID
		var startedAt pgtype.Timestamptz
		var hourCents pgtype.Int8
		var fractionMinutes, toleranceMinutes pgtype.Int4
		var minimumCents pgtype.Int8
		if err := rows.Scan(&item.ID, &item.Name, &item.Active, &sessionID, &startedAt,
			&hourCents, &fractionMinutes, &toleranceMinutes, &minimumCents); err != nil {
			return TableList{}, fmt.Errorf("scan table: %w", err)
		}
		if sessionID.Valid {
			item.Running = true
			id := uuid.UUID(sessionID.Bytes)
			item.SessionID = &id
			start := startedAt.Time
			item.StartedAt = &start
			rate := Rate{
				HourCents:        hourCents.Int64,
				FractionMinutes:  int(fractionMinutes.Int32),
				ToleranceMinutes: int(toleranceMinutes.Int32),
				MinimumCents:     minimumCents.Int64,
			}
			item.Rate = &rate
			result := CalculateTotal(out.Now.Sub(start), rate)
			item.Minutes, item.Fractions, item.TotalCents = result.Minutes, result.Fractions, result.TotalCents
		}
		out.Tables = append(out.Tables, item)
	}
	if err := rows.Err(); err != nil {
		return TableList{}, fmt.Errorf("iterate tables: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return TableList{}, fmt.Errorf("commit table list: %w", err)
	}
	return out, nil
}

func rateInTransaction(ctx context.Context, tx pgx.Tx, install uuid.UUID) (Rate, error) {
	var rate Rate
	err := tx.QueryRow(ctx, `
		SELECT hour_cents, fraction_minutes, tolerance_minutes, minimum_cents
		FROM rates WHERE install_id = $1`, install).
		Scan(&rate.HourCents, &rate.FractionMinutes, &rate.ToleranceMinutes, &rate.MinimumCents)
	if errors.Is(err, pgx.ErrNoRows) {
		return defaultRate, nil
	}
	return rate, err
}

func rateForUpdate(ctx context.Context, tx pgx.Tx, install uuid.UUID) (Rate, error) {
	_, err := tx.Exec(ctx, `
		INSERT INTO rates (install_id, hour_cents, fraction_minutes, tolerance_minutes, minimum_cents)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT (install_id) DO NOTHING`,
		install, defaultRate.HourCents, defaultRate.FractionMinutes, defaultRate.ToleranceMinutes, defaultRate.MinimumCents)
	if err != nil {
		return Rate{}, err
	}
	var rate Rate
	err = tx.QueryRow(ctx, `
		SELECT hour_cents, fraction_minutes, tolerance_minutes, minimum_cents
		FROM rates WHERE install_id = $1 FOR UPDATE`, install).
		Scan(&rate.HourCents, &rate.FractionMinutes, &rate.ToleranceMinutes, &rate.MinimumCents)
	return rate, err
}

func lockInstall(ctx context.Context, tx pgx.Tx, install uuid.UUID) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0))`, install.String())
	return err
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
