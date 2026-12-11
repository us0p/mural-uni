-- Migrated from Flyway V12__assign_admin_permission_to_admin_role.sql (frozen history: never edit).
-- +goose Up
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, po.id
FROM roles r
CROSS JOIN permission_objects po
WHERE r.name = 'admin'
  AND po.name = 'admin'
ON CONFLICT DO NOTHING;
