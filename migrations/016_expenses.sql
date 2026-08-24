-- Operating Expenses (Phase 3). Tents are self-owned, so this replaces a
-- vendor-payout module with straightforward cost tracking instead.
CREATE TABLE IF NOT EXISTS expenses (
    id             UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    expense_date   DATE NOT NULL,
    category       VARCHAR(30) NOT NULL CHECK (category IN (
                       'tent_maintenance', 'transportation', 'staff_salary', 'cleaning',
                       'electricity', 'marketing', 'rent', 'insurance', 'equipment',
                       'repair', 'other'
                   )),
    amount         NUMERIC(10, 2) NOT NULL CHECK (amount > 0),
    tax            NUMERIC(10, 2) NOT NULL DEFAULT 0,
    payment_mode   VARCHAR(30) NOT NULL DEFAULT 'bank_transfer',
    attachment_url TEXT,
    notes          TEXT,
    created_by     UUID NOT NULL REFERENCES users(id),
    approved_by    UUID REFERENCES users(id),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_expenses_date     ON expenses(expense_date);
CREATE INDEX IF NOT EXISTS idx_expenses_category ON expenses(category);
