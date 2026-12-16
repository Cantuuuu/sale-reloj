-- +goose Up
CREATE TABLE tables (
    id uuid PRIMARY KEY,
    install_id uuid NOT NULL,
    name text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 30),
    active boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (install_id, id)
);
CREATE UNIQUE INDEX tables_active_name ON tables (
    install_id,
    lower(regexp_replace(name, '\s+', '', 'g'))
) WHERE active;

CREATE TABLE rates (
    install_id uuid PRIMARY KEY,
    hour_cents bigint NOT NULL CHECK (hour_cents BETWEEN 100 AND 500000),
    fraction_minutes integer NOT NULL CHECK (fraction_minutes IN (1, 5, 10, 15, 30, 60)),
    tolerance_minutes integer NOT NULL CHECK (tolerance_minutes BETWEEN 0 AND fraction_minutes - 1),
    minimum_cents bigint NOT NULL CHECK (minimum_cents BETWEEN 0 AND 500000)
);

CREATE TABLE sessions (
    id uuid PRIMARY KEY,
    install_id uuid NOT NULL,
    table_id uuid NOT NULL,
    hour_cents bigint NOT NULL CHECK (hour_cents BETWEEN 100 AND 500000),
    fraction_minutes integer NOT NULL CHECK (fraction_minutes IN (1, 5, 10, 15, 30, 60)),
    tolerance_minutes integer NOT NULL CHECK (tolerance_minutes BETWEEN 0 AND fraction_minutes - 1),
    minimum_cents bigint NOT NULL CHECK (minimum_cents BETWEEN 0 AND 500000),
    started_at timestamptz NOT NULL DEFAULT now(),
    ended_at timestamptz,
    total_cents bigint NOT NULL DEFAULT 0 CHECK (total_cents >= 0),
    status text NOT NULL CHECK (status IN ('running', 'paid', 'cash', 'cancelled')),
    paid_twice boolean NOT NULL DEFAULT false,
    FOREIGN KEY (install_id, table_id) REFERENCES tables (install_id, id)
);
CREATE UNIQUE INDEX sessions_one_running_per_table ON sessions (install_id, table_id) WHERE status = 'running';
CREATE INDEX sessions_by_install_status ON sessions (install_id, status, started_at);

-- +goose Down
DROP TABLE sessions;
DROP TABLE rates;
DROP TABLE tables;
