-- Records every mutating admin-panel action (POST/PUT/PATCH/DELETE under
-- /api/v1/admin/*) so "who changed what, and when" is answerable later.
-- Read-only GETs aren't logged — they'd dominate the table and add nothing.
CREATE TABLE IF NOT EXISTS audit_logs (
    id           UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    actor_id     UUID,
    actor_email  VARCHAR(255) NOT NULL,
    method       VARCHAR(10) NOT NULL,
    path         VARCHAR(500) NOT NULL,
    status_code  INT NOT NULL,
    ip_address   VARCHAR(64),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_audit_logs_created_at ON audit_logs(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_audit_logs_actor ON audit_logs(actor_email);
