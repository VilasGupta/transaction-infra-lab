-- +goose Up
CREATE INDEX idx_transactions_account_event ON transactions (account_id, event_date, transaction_id);

-- +goose Down
DROP INDEX idx_transactions_account_event ON transactions;
