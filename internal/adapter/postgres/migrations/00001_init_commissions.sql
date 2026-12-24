-- +goose Up
CREATE TABLE commissions (
    id                      UUID PRIMARY KEY,
    patron_id               UUID NOT NULL,
    title                   TEXT NOT NULL,
    description             TEXT NOT NULL DEFAULT '',
    item_category           TEXT NOT NULL CHECK (item_category IN ('blades', 'armor', 'mithril_work', 'runesmithing', 'jewelry', 'archery_fletching', 'restoration')),
    priority                TEXT NOT NULL DEFAULT 'standard' CHECK (priority IN ('standard', 'urgent', 'royal')),
    status                  TEXT NOT NULL DEFAULT 'submitted' CHECK (status IN ('submitted', 'approved', 'materials_expired', 'in_progress', 'completed', 'cancelled')),
    assigned_smith_id       UUID,
    reservation_id          UUID,
    reservation_key         TEXT NOT NULL DEFAULT '',
    reservation_attempt     INT NOT NULL DEFAULT 0 CHECK (reservation_attempt >= 0),
    reservation_status      TEXT NOT NULL DEFAULT 'none' CHECK (reservation_status IN ('none', 'reserved', 'consumed', 'released', 'expired')),
    reservation_expires_at  TIMESTAMPTZ,
    quoted_amount           BIGINT CHECK (quoted_amount IS NULL OR quoted_amount >= 0),
    quoted_currency         TEXT NOT NULL DEFAULT 'silver_pieces',
    quoted_at               TIMESTAMPTZ,
    approved_by             UUID,
    approved_at             TIMESTAMPTZ,
    started_at              TIMESTAMPTZ,
    completed_at            TIMESTAMPTZ,
    cancelled_at            TIMESTAMPTZ,
    cancellation_reason     TEXT NOT NULL DEFAULT '',
    completion_notes        TEXT NOT NULL DEFAULT '',
    created_by              UUID NOT NULL,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_commissions_status ON commissions (status);
CREATE INDEX idx_commissions_patron_id ON commissions (patron_id);
CREATE INDEX idx_commissions_assigned_smith_id ON commissions (assigned_smith_id);
CREATE INDEX idx_commissions_reservation_id ON commissions (reservation_id) WHERE reservation_id IS NOT NULL;

CREATE TABLE commission_materials (
    commission_id UUID NOT NULL REFERENCES commissions(id) ON DELETE CASCADE,
    material_id   UUID NOT NULL,
    quantity      BIGINT NOT NULL CHECK (quantity > 0),
    PRIMARY KEY (commission_id, material_id)
);

CREATE TABLE smith_projections (
    identity_id   UUID PRIMARY KEY,
    display_name  TEXT NOT NULL,
    rank          TEXT NOT NULL DEFAULT 'apprentice',
    availability  TEXT NOT NULL DEFAULT 'available',
    specialties   TEXT[] NOT NULL DEFAULT '{}',
    bio           TEXT NOT NULL DEFAULT '',
    active        BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE processed_events (
    event_id      UUID PRIMARY KEY,
    subject       TEXT NOT NULL,
    processed_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE outbox_events (
    id              BIGSERIAL PRIMARY KEY,
    event_id        UUID NOT NULL UNIQUE,
    subject         TEXT NOT NULL,
    payload         BYTEA NOT NULL,
    correlation_id  TEXT NOT NULL DEFAULT '',
    causation_id    TEXT NOT NULL DEFAULT '',
    traceparent     TEXT NOT NULL DEFAULT '',
    tracestate      TEXT NOT NULL DEFAULT '',
    attempts        INT NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_error      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    published_at    TIMESTAMPTZ
);

CREATE INDEX idx_outbox_events_pending ON outbox_events (next_attempt_at, id) WHERE published_at IS NULL;

-- +goose Down
DROP TABLE IF EXISTS outbox_events;
DROP TABLE IF EXISTS processed_events;
DROP TABLE IF EXISTS smith_projections;
DROP TABLE IF EXISTS commission_materials;
DROP TABLE IF EXISTS commissions;
