-- Migrated from Flyway V5__create_initial_user.sql (frozen history: never edit).
-- +goose Up
INSERT INTO users (username, password_hash, email, role_id)
VALUES ('llopes', '$2a$10$G5m.NpltmdvkMljqbjZXIOhMFoBoTL2ro6uEPnBp0bGcToxlu4mni', 'lw98.lopes@gmail.com', 1);
