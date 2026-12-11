-- Migrated from Flyway V4__create_initial_role.sql (frozen history: never edit).
-- +goose Up
-- inserts system initial role
INSERT INTO roles (name) VALUES ('admin');
