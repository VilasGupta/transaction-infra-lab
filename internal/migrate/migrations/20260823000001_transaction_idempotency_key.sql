-- +goose Up
ALTER TABLE transactions
ADD COLUMN idempotency_key VARCHAR(36) DEFAULT NULL AFTER transfer_id;

ALTER TABLE transactions
ADD UNIQUE INDEX idx_transactions_idempotency_key (idempotency_key);

-- +goose Down
ALTER TABLE transactions
DROP INDEX idx_transactions_idempotency_key;

ALTER TABLE transactions
DROP COLUMN idempotency_key;
