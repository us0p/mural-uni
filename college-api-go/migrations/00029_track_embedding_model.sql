-- First migration owned by the Go service (goose). Embeddings from different
-- models live in different vector spaces and must never be compared: record
-- which model produced each row so retrieval can filter by the active model
-- and `api reindex` can re-embed documents after a model switch.
-- +goose Up
ALTER TABLE document_embedding ADD COLUMN embedding_model VARCHAR(100);
UPDATE document_embedding SET embedding_model = 'nomic-embed-text' WHERE embedding_model IS NULL;
ALTER TABLE document_embedding ALTER COLUMN embedding_model SET NOT NULL;

-- Neither index existed: deletes cascade through document_id and retrieval
-- filters by model.
CREATE INDEX idx_document_embedding_document_id ON document_embedding (document_id);
CREATE INDEX idx_document_embedding_model ON document_embedding (embedding_model);

-- +goose Down
DROP INDEX IF EXISTS idx_document_embedding_model;
DROP INDEX IF EXISTS idx_document_embedding_document_id;
ALTER TABLE document_embedding DROP COLUMN embedding_model;
