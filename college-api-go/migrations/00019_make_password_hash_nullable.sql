-- Migrated from Flyway V19__make_password_hash_nullable.sql (frozen history: never edit).
-- +goose Up
ALTER TABLE users ALTER COLUMN password_hash DROP NOT NULL;
