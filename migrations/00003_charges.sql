-- +goose Up
ALTER TABLE sessions
    ADD CONSTRAINT sessions_install_session_unique UNIQUE (install_id, id);

CREATE TABLE charges (
    id uuid PRIMARY KEY,
    install_id uuid NOT NULL,
    session_id uuid NOT NULL,
    source text NOT NULL CHECK (source IN ('customer', 'team')),
    ended_at timestamptz NOT NULL,
    minutes bigint NOT NULL CHECK (minutes >= 0),
    fractions bigint NOT NULL CHECK (fractions >= 1),
    total_cents bigint NOT NULL CHECK (total_cents > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    payment_id uuid UNIQUE,
    paid_at timestamptz,
    FOREIGN KEY (install_id, session_id) REFERENCES sessions (install_id, id),
    CHECK ((payment_id IS NULL) = (paid_at IS NULL))
);

-- +goose Down
DROP TABLE charges;
ALTER TABLE sessions
    DROP CONSTRAINT sessions_install_session_unique;
