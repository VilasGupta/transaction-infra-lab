-- +goose Up
ALTER table transactions
ADD COLUMN transfer_id VARCHAR(36) DEFAULT NULL after transaction_id;


INSERT IGNORE INTO operation_types (operation_type_id, description) VALUES
    (5, 'Transfer In'),
    (6, 'Transfer Out');

-- +goose Down
ALTER table transactions
DROP column transfer_id;