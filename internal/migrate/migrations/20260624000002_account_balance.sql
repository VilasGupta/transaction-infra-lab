-- +goose Up
ALTER TABLE accounts 
ADD column `balance` decimal(15, 2) not null default 0 after document_number;

-- +goose Down
ALTER TABLE accounts DROP COLUMN balance;
