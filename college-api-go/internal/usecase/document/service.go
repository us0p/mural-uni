package document

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"mural-uni.local/college-api-go/internal/domain"
)

// Repository persists documents and their recipients. List and Get results
// carry the recipient (one LEFT JOIN, no N+1) except ListPublic, which the
// legacy API always rendered without recipient.
type Repository interface {
	ListDocuments(ctx context.Context) ([]domain.Document, error)
	ListPublicDocuments(ctx context.Context) ([]domain.Document, error)
	ListDocumentsByRecipient(ctx context.Context, recipientID int) ([]domain.Document, error)
	GetDocument(ctx context.Context, id int) (domain.Document, error)
	// CreateDocument inserts d (ID and Recipient are ignored) and returns its id.
	CreateDocument(ctx context.Context, d domain.Document) (int, error)
	AddRecipient(ctx context.Context, documentID, recipientID int) error
	DeleteDocument(ctx context.Context, id int) error
	// FindUser returns the user with its role name.
	FindUser(ctx context.Context, id int) (domain.DocumentUser, error)
}

// Storage keeps file contents. bucketURL is the value stored in
// documents.bucket_url; the storage derives its key from it.
type Storage interface {
	// Save stores content under a fresh "<uuid>_<fileName>" key and returns
	// the bucket_url to persist.
	Save(ctx context.Context, fileName string, content []byte) (bucketURL string, err error)
	// Open returns a reader over the stored file and its size.
	Open(ctx context.Context, bucketURL string) (io.ReadSeekCloser, int64, error)
	// Delete removes the file; a missing file is not an error.
	Delete(ctx context.Context, bucketURL string) error
}

// Upload is a validated-at-the-edge upload request.
type Upload struct {
	UploaderID    int
	FileName      string // as received; sanitized by the service
	Description   *string
	Content       []byte
	KnowledgeBase bool
	IsPublic      bool
	RecipientID   *int
}

// Download is an open stored file. The caller must close Content.
type Download struct {
	FileName string
	Content  io.ReadSeekCloser
	Size     int64
}

// Service implements the document use cases (legacy DocumentController +
// DocumentService).
type Service struct {
	repo     Repository
	storage  Storage
	detector FileTypeDetector
	indexer  Indexer
	tx       TxRunner
}

// NewService returns a Service. indexer may be disabled (Enabled() false).
func NewService(repo Repository, storage Storage, detector FileTypeDetector, indexer Indexer, tx TxRunner) *Service {
	return &Service{repo: repo, storage: storage, detector: detector, indexer: indexer, tx: tx}
}

// List returns every document with its recipient (admin/professor).
func (s *Service) List(ctx context.Context) ([]domain.Document, error) {
	return s.repo.ListDocuments(ctx)
}

// ListPublic returns the public documents, without recipient info.
func (s *Service) ListPublic(ctx context.Context) ([]domain.Document, error) {
	return s.repo.ListPublicDocuments(ctx)
}

// ListMine returns the documents assigned to an aluno, or every document for
// any other role.
func (s *Service) ListMine(ctx context.Context, p domain.Principal) ([]domain.Document, error) {
	if p.Role == domain.RoleAluno {
		return s.repo.ListDocumentsByRecipient(ctx, p.UserID)
	}
	return s.repo.ListDocuments(ctx)
}

// Upload validates, stores and records a document; knowledge-base documents
// are indexed in the same transaction. On any failure the stored file is
// removed and the error returned.
func (s *Service) Upload(ctx context.Context, u Upload) (domain.Document, error) {
	if len(u.Content) == 0 {
		return domain.Document{}, &domain.InvalidDocumentError{Message: "File must not be empty"}
	}
	fileName := domain.SanitizeFileName(u.FileName)
	contentType := s.detector.Detect(u.Content, fileName)
	if !AllowedContentTypes[contentType] {
		return domain.Document{}, &domain.InvalidDocumentError{Message: "File type not allowed: " + contentType}
	}

	var (
		bucketURL string
		created   domain.Document
	)
	err := s.tx.WithinTx(ctx, func(ctx context.Context) error {
		owner, err := s.findUser(ctx, u.UploaderID)
		if err != nil {
			return err
		}
		knowledgeBase := u.KnowledgeBase
		var recipient *domain.DocumentUser
		if u.RecipientID != nil {
			r, err := s.findUser(ctx, *u.RecipientID)
			if err != nil {
				return err
			}
			if r.Role != domain.RoleAluno {
				return &domain.ForbiddenError{Message: "Document can only be assigned to an aluno"}
			}
			recipient = &r
			knowledgeBase = false
		}

		if bucketURL, err = s.storage.Save(ctx, fileName, u.Content); err != nil {
			return fmt.Errorf("store document: %w", err)
		}

		doc := domain.Document{
			UserID:        owner.ID,
			Username:      owner.Username,
			FileName:      fileName,
			Description:   u.Description,
			FileSize:      len(u.Content),
			BucketURL:     bucketURL,
			KnowledgeBase: knowledgeBase,
			IsPublic:      u.IsPublic,
		}
		if doc.ID, err = s.repo.CreateDocument(ctx, doc); err != nil {
			return err
		}
		if recipient != nil {
			if err := s.repo.AddRecipient(ctx, doc.ID, recipient.ID); err != nil {
				return err
			}
			doc.Recipient = &domain.DocumentRecipient{UserID: recipient.ID, Username: recipient.Username}
		}

		switch {
		case !knowledgeBase:
			slog.InfoContext(ctx, "uploaded without knowledgeBase flag, skipping embedding", "file", fileName)
		case s.indexer == nil || !s.indexer.Enabled():
			slog.WarnContext(ctx, "embedding skipped, embedding service unavailable", "file", fileName)
		default:
			if err := s.indexer.Index(ctx, doc.ID, fileName, contentType, u.Content); err != nil {
				return fmt.Errorf("index document %d: %w", doc.ID, err)
			}
		}
		created = doc
		return nil
	})
	if err != nil {
		if bucketURL != "" {
			if delErr := s.storage.Delete(context.WithoutCancel(ctx), bucketURL); delErr != nil {
				err = errors.Join(err, fmt.Errorf("remove stored file: %w", delErr))
			}
		}
		return domain.Document{}, err
	}
	return created, nil
}

// Download opens a document for p. An aluno may download only documents
// assigned to them.
func (s *Service) Download(ctx context.Context, id int, p domain.Principal) (Download, error) {
	doc, err := s.getDocument(ctx, id)
	if err != nil {
		return Download{}, err
	}
	if p.Role == domain.RoleAluno && (doc.Recipient == nil || doc.Recipient.UserID != p.UserID) {
		return Download{}, &domain.ForbiddenError{Message: "Access denied"}
	}
	return s.open(ctx, doc)
}

// DownloadPublic opens a public document for anyone.
func (s *Service) DownloadPublic(ctx context.Context, id int) (Download, error) {
	doc, err := s.getDocument(ctx, id)
	if err != nil {
		return Download{}, err
	}
	if !doc.IsPublic {
		return Download{}, &domain.ForbiddenError{Message: "Document is not publicly accessible"}
	}
	return s.open(ctx, doc)
}

// Delete removes the stored file, then the row (embeddings and recipient
// cascade in the database).
func (s *Service) Delete(ctx context.Context, id int) error {
	doc, err := s.getDocument(ctx, id)
	if err != nil {
		return err
	}
	if err := s.storage.Delete(ctx, doc.BucketURL); err != nil {
		return fmt.Errorf("delete stored file: %w", err)
	}
	if err := s.repo.DeleteDocument(ctx, id); err != nil {
		return notFound(err, "Document", id)
	}
	return nil
}

func (s *Service) open(ctx context.Context, doc domain.Document) (Download, error) {
	r, size, err := s.storage.Open(ctx, doc.BucketURL)
	if err != nil {
		return Download{}, fmt.Errorf("read document %d: %w", doc.ID, err)
	}
	return Download{FileName: doc.FileName, Content: r, Size: size}, nil
}

func (s *Service) getDocument(ctx context.Context, id int) (domain.Document, error) {
	doc, err := s.repo.GetDocument(ctx, id)
	return doc, notFound(err, "Document", id)
}

func (s *Service) findUser(ctx context.Context, id int) (domain.DocumentUser, error) {
	u, err := s.repo.FindUser(ctx, id)
	return u, notFound(err, "User", id)
}

// notFound turns a bare ErrNotFound into the legacy "<Resource> not found
// with id: <id>" error.
func notFound(err error, resource string, id int) error {
	var nf *domain.NotFoundError
	if errors.Is(err, domain.ErrNotFound) && !errors.As(err, &nf) {
		return &domain.NotFoundError{Resource: resource, ID: id}
	}
	return err
}
