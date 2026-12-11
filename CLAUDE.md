# Project Context

## Database Schema Documentation

The authoritative database schema is documented in `college-api-go/DATABASE.md`.

**Rule: any change that affects the database schema must update `college-api-go/DATABASE.md` in the same commit/PR.**

This includes:
- Adding, renaming, or dropping a goose migration file (`college-api-go/migrations/`). Files `00001`–`00028` are frozen Flyway history and must never be edited.
- Adding, modifying, or removing a column, table, constraint, or index in a `.sql` migration
- Adding or removing a table that a repository in `college-api-go/internal/adapter/postgres/` reads or writes
- Changing a column's type, length, nullability, uniqueness, or default value

`DATABASE.md` must stay in sync with the running schema at all times. It is used as context by Claude Code and by developers onboarding to the project.
