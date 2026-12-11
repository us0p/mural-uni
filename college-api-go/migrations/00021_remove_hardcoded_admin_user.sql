-- Migrated from Flyway V21__remove_hardcoded_admin_user.sql (frozen history: never edit).
-- +goose Up
DELETE FROM users WHERE username = 'llopes';
