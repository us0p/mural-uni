// Package migrations embeds the SQL schema migrations (goose format).
//
// 00001–00028 are the frozen Flyway history V1–V28 of the retired Java
// service; never edit them. Add new files as 000NN_description.sql with
// "-- +goose Up" / "-- +goose Down" sections, and update docs/DATABASE.md in
// the same change.
package migrations

import "embed"

// FS holds every migration file.
//
//go:embed *.sql
var FS embed.FS

// FlywayBaseline is the last version applied by Flyway in existing databases.
const FlywayBaseline = 28
