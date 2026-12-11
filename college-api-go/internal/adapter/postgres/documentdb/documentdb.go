// Package documentdb implements the document-module ports (documents,
// document_recipients and the user lookups they need) on PostgreSQL.
package documentdb

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"mural-uni.local/college-api-go/internal/adapter/postgres"
	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/document"
)

var _ document.Repository = (*Repository)(nil)

// Repository persists documents. It joins the transaction carried by ctx.
type Repository struct{ db postgres.DB }

// NewRepository returns a Repository.
func NewRepository(db postgres.DB) *Repository { return &Repository{db: db} }

// selectWithRecipient reads documents with owner and (optional) recipient in
// one query.
const selectWithRecipient = `
SELECT d.id, d.user_id, u.username, d.file_name, d.description, d.file_size,
       d.bucket_url, d.knowledge_base, d.is_public, dr.recipient_id, ru.username
FROM documents d
JOIN users u ON u.id = d.user_id
LEFT JOIN document_recipients dr ON dr.document_id = d.id
LEFT JOIN users ru ON ru.id = dr.recipient_id`

// ListDocuments returns every document with its recipient, by id.
func (r *Repository) ListDocuments(ctx context.Context) ([]domain.Document, error) {
	return r.list(ctx, selectWithRecipient+` ORDER BY d.id`)
}

// ListPublicDocuments returns the public documents, by id, without recipient
// (the legacy /public response never included it).
func (r *Repository) ListPublicDocuments(ctx context.Context) ([]domain.Document, error) {
	docs, err := r.list(ctx, selectWithRecipient+` WHERE d.is_public ORDER BY d.id`)
	for i := range docs {
		docs[i].Recipient = nil
	}
	return docs, err
}

// ListDocumentsByRecipient returns the documents assigned to a user, by id.
func (r *Repository) ListDocumentsByRecipient(ctx context.Context, recipientID int) ([]domain.Document, error) {
	return r.list(ctx, selectWithRecipient+` WHERE dr.recipient_id = $1 ORDER BY d.id`, recipientID)
}

// GetDocument returns one document with its recipient.
func (r *Repository) GetDocument(ctx context.Context, id int) (domain.Document, error) {
	d, err := scanDocument(postgres.Conn(ctx, r.db).QueryRow(ctx, selectWithRecipient+` WHERE d.id = $1`, id))
	return d, postgres.Classify(err)
}

// CreateDocument inserts a document and returns its id.
func (r *Repository) CreateDocument(ctx context.Context, d domain.Document) (int, error) {
	var id int
	err := postgres.Conn(ctx, r.db).QueryRow(ctx, `
		INSERT INTO documents (user_id, file_name, description, file_size, bucket_url, knowledge_base, is_public)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
		d.UserID, d.FileName, d.Description, d.FileSize, d.BucketURL, d.KnowledgeBase, d.IsPublic,
	).Scan(&id)
	return id, classify(err)
}

// AddRecipient assigns a document to a user.
func (r *Repository) AddRecipient(ctx context.Context, documentID, recipientID int) error {
	_, err := postgres.Conn(ctx, r.db).Exec(ctx,
		`INSERT INTO document_recipients (document_id, recipient_id) VALUES ($1, $2)`, documentID, recipientID)
	return classify(err)
}

// DeleteDocument removes a document; recipient and embeddings cascade.
func (r *Repository) DeleteDocument(ctx context.Context, id int) error {
	tag, err := postgres.Conn(ctx, r.db).Exec(ctx, `DELETE FROM documents WHERE id = $1`, id)
	if err != nil {
		return classify(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// FindUser returns a user with its role name.
func (r *Repository) FindUser(ctx context.Context, id int) (domain.DocumentUser, error) {
	var u domain.DocumentUser
	err := postgres.Conn(ctx, r.db).QueryRow(ctx, `
		SELECT u.id, u.username, ro.name FROM users u JOIN roles ro ON ro.id = u.role_id WHERE u.id = $1`, id,
	).Scan(&u.ID, &u.Username, &u.Role)
	return u, postgres.Classify(err)
}

func (r *Repository) list(ctx context.Context, sql string, args ...any) ([]domain.Document, error) {
	rows, err := postgres.Conn(ctx, r.db).Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Document, error) {
		return scanDocument(row)
	})
}

func scanDocument(row pgx.Row) (domain.Document, error) {
	var (
		d                 domain.Document
		recipientID       *int
		recipientUsername *string
	)
	err := row.Scan(&d.ID, &d.UserID, &d.Username, &d.FileName, &d.Description, &d.FileSize,
		&d.BucketURL, &d.KnowledgeBase, &d.IsPublic, &recipientID, &recipientUsername)
	if err != nil {
		return domain.Document{}, err
	}
	if recipientID != nil {
		d.Recipient = &domain.DocumentRecipient{UserID: *recipientID}
		if recipientUsername != nil {
			d.Recipient.Username = *recipientUsername
		}
	}
	return d, nil
}

// classify extends postgres.Classify with SQLSTATE class 22 (e.g. 22001, a
// file name longer than VARCHAR(100)), which Hibernate reported as a
// DataException and Spring as DataIntegrityViolationException → 409.
func classify(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && strings.HasPrefix(pgErr.Code, "22") {
		return errors.Join(domain.ErrConflict, err)
	}
	return postgres.Classify(err)
}
