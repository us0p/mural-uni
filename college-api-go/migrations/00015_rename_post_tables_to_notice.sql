-- Migrated from Flyway V15__rename_post_tables_to_notice.sql (frozen history: never edit).
-- +goose Up
ALTER TABLE posts RENAME TO notices;
ALTER TABLE post_category RENAME TO notice_category;
