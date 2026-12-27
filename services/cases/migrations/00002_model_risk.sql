-- +goose Up
-- The model's advisory estimate, 0 to 100. Empty for payments scored before the model existed.
ALTER TABLE payments ADD COLUMN IF NOT EXISTS model_risk int;
