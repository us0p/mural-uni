-- Migrated from Flyway V6__add_title_to_posts.sql (frozen history: never edit).
-- +goose Up
ALTER TABLE posts ADD COLUMN title VARCHAR(200) NOT NULL DEFAULT '';
ALTER TABLE posts ALTER COLUMN title DROP DEFAULT;
