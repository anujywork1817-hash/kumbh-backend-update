-- Refund workflow audit log: Requested -> Approved -> Processed (or ->
-- Rejected / Failed), each transition logged with its own amount,
-- transaction id and reason rather than only the current status on the
-- refunds row. In this system Approve triggers the Razorpay call directly
-- (no separate "approved but not yet sent" state), so a single Approve
-- click that succeeds logs both an 'approved' and a 'processed' (or
-- 'failed') event — the sequence is preserved even though it happens in
-- one request. A later webhook confirmation logs its own 'processed' event.
CREATE TABLE IF NOT EXISTS refund_events (
    id             UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    refund_id      UUID NOT NULL REFERENCES refunds(id) ON DELETE CASCADE,
    event          VARCHAR(20) NOT NULL
                       CHECK (event IN ('requested','approved','processed','failed','rejected')),
    amount         NUMERIC(10, 2),
    transaction_id VARCHAR(100),
    reason         TEXT,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_refund_events_refund ON refund_events(refund_id);
