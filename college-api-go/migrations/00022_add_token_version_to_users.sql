-- Migrated from Flyway V22__add_token_version_to_users.sql (frozen history: never edit).
-- +goose Up
ALTER TABLE users ADD COLUMN token_version INT NOT NULL DEFAULT 1;
