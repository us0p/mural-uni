package domain

import "strings"

// MaxDocumentSize is the largest accepted upload (Spring's
// spring.servlet.multipart.max-file-size=50MB).
const MaxDocumentSize = 50 << 20

// Document is a row of the documents table, with its owner's username and,
// when the document was assigned to an aluno, its recipient.
type Document struct {
	ID            int
	UserID        int
	Username      string
	FileName      string
	Description   *string
	FileSize      int
	BucketURL     string
	KnowledgeBase bool
	IsPublic      bool
	Recipient     *DocumentRecipient
}

// DocumentRecipient is the aluno a document was assigned to
// (document_recipients; at most one per document).
type DocumentRecipient struct {
	UserID   int
	Username string
}

// DocumentUser is the slice of a user the documents module needs: who
// uploads, and whether a recipient is an aluno.
type DocumentUser struct {
	ID       int
	Username string
	Role     string
}

// InvalidDocumentError rejects an upload; Message is shown verbatim (the
// legacy IllegalArgumentException messages, e.g. "File must not be empty").
type InvalidDocumentError struct {
	Message string
}

func (e *InvalidDocumentError) Error() string { return e.Message }

// Is makes errors.Is(err, ErrInvalid) true.
func (*InvalidDocumentError) Is(target error) bool { return target == ErrInvalid }

// fileNameReplacer implements the legacy regex ["\\/:*?<>|\r\n] → "_".
var fileNameReplacer = strings.NewReplacer(
	`"`, "_", `\`, "_", "/", "_", ":", "_", "*", "_", "?", "_",
	"<", "_", ">", "_", "|", "_", "\r", "_", "\n", "_",
)

// SanitizeFileName replaces the characters that are unsafe in file names and
// in Content-Disposition headers with "_", exactly like the Java controller.
func SanitizeFileName(name string) string { return fileNameReplacer.Replace(name) }

// StorageKey extracts the storage key from a documents.bucket_url value: the
// text after the last "/" (the whole value for local-storage rows, which store
// the bare key; the object name for legacy S3 URLs).
func StorageKey(bucketURL string) string {
	return bucketURL[strings.LastIndex(bucketURL, "/")+1:]
}
