-- +goose Up
ALTER TABLE accounts 
ADD column `status` INTEGER not null default 1 after balance;

-- +goose Down
ALTER TABLE accounts DROP COLUMN `status`;