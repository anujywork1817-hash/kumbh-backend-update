-- Discount coupons, admin-managed. Redemption at checkout isn't wired up
-- yet — this migration and the endpoints below are just create/list/toggle/
-- delete from the admin panel, matching what was actually asked for.
CREATE TABLE IF NOT EXISTS coupons (
    id             UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    code           VARCHAR(30) NOT NULL UNIQUE,
    discount_type  VARCHAR(10) NOT NULL CHECK (discount_type IN ('percent', 'flat')),
    discount_value NUMERIC(10, 2) NOT NULL CHECK (discount_value > 0),
    is_active      BOOLEAN NOT NULL DEFAULT true,
    expires_at     DATE,
    max_uses       INT, -- NULL = unlimited
    used_count     INT NOT NULL DEFAULT 0,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_coupons_code ON coupons(code);
