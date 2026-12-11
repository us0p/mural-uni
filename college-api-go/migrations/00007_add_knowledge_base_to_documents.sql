-- Migrated from Flyway V7__add_knowledge_base_to_documents.sql (frozen history: never edit).
-- +goose Up
ALTER TABLE documents ADD COLUMN knowledge_base BOOLEAN NOT NULL DEFAULT FALSE;
