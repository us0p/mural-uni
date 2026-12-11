-- Migrated from Flyway V28__open_chat_to_public.sql (frozen history: never edit).
-- +goose Up
INSERT INTO route_access_rules (path_pattern, http_method, allowed_roles, priority)
VALUES ('/api/chat', 'POST', 'PUBLIC', 530);
