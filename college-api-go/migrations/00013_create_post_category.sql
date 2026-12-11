-- Migrated from Flyway V13__create_post_category.sql (frozen history: never edit).
-- +goose Up
CREATE TABLE IF NOT EXISTS post_category (
    id   SERIAL PRIMARY KEY,
    name VARCHAR(20) UNIQUE NOT NULL
);

INSERT INTO post_category (name) VALUES ('geral');
