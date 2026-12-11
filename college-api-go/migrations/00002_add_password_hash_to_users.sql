-- Migrated from Flyway V2__add_password_hash_to_users.sql (frozen history: never edit).
-- +goose Up
-- BCrypt hashes are always 60 characters; empty string is a sentinel for existing rows
-- that must be migrated out-of-band before the application goes live.
ALTER TABLE users ADD COLUMN password_hash VARCHAR(60) NOT NULL DEFAULT '';
ALTER TABLE users ALTER COLUMN password_hash DROP DEFAULT;
