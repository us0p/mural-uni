-- Migrated from Flyway V24__add_is_public_to_documents.sql (frozen history: never edit).
-- +goose Up
ALTER TABLE documents ADD COLUMN is_public BOOLEAN NOT NULL DEFAULT FALSE;
