package models

import (
	"encoding/json"
	"errors"
	"mime"
	"strings"
	"time"

	"github.com/volatiletech/null/v9"
)

const (
	// TODO: pick these table names from their respective package/models/models.go
	ModelMessages     = "messages"
	ModelUser         = "users"
	ModelHelpArticles = "help_articles"
	ModelHelpCenters  = "help_centers"
	ModelSettings     = "settings"
	ModelInboxes      = "inboxes"
	ModelOIDC         = "oidc"

	DispositionInline     = "inline"
	DispositionAttachment = "attachment"

	ContentTypeOctetStream = "application/octet-stream"
	ContentTypePDF         = "application/pdf"
)

// Media represents an uploaded object in DB and storage backend.
type Media struct {
	UploadedBy  null.Int        `db:"uploaded_by" json:"-"`
	ID          int             `db:"id" json:"id"`
	CreatedAt   time.Time       `db:"created_at" json:"created_at"`
	UpdatedAt   time.Time       `db:"updated_at" json:"updated_at"`
	UUID        string          `db:"uuid" json:"uuid"`
	Store       string          `db:"store" json:"store"`
	Filename    string          `db:"filename" json:"filename"`
	ContentType string          `db:"content_type" json:"content_type"`
	ContentID   string          `db:"content_id" json:"content_id"`
	ModelID     null.Int        `db:"model_id" json:"model_id"`
	Model       null.String     `db:"model_type" json:"model_type"`
	Disposition null.String     `db:"disposition" json:"disposition"`
	Size        int             `db:"size" json:"size"`
	Meta        json.RawMessage `db:"meta" json:"meta"`
	Private     bool            `db:"private" json:"private"`

	// Pseudo fields
	URL     string `json:"url"`
	Content []byte `json:"-"`
}

// UploadedByUser reports whether the given user uploaded this media.
func (m Media) UploadedByUser(userID int) bool {
	return m.UploadedBy.Valid && m.UploadedBy.Int == userID
}

// PublicModelPermission returns the permission needed to upload media served without authentication.
func PublicModelPermission(modelType string, publicImage bool) (string, string, bool) {
	// Article attachments are public by default. Other uploads need an explicit publication request.
	if !publicImage && modelType != ModelHelpArticles {
		return "", "", false
	}
	switch modelType {
	case ModelHelpArticles, ModelHelpCenters:
		return "help_center", "manage", true
	case ModelSettings:
		return "general_settings", "manage", true
	case ModelInboxes:
		return "inboxes", "manage", true
	case ModelOIDC:
		return "oidc", "manage", true
	default:
		return "", "", false
	}
}

// NormalizeContentType returns the lowercased type/subtype of a Content-Type value, or application/octet-stream if it does not parse.
func NormalizeContentType(contentType string) string {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if (err != nil && !errors.Is(err, mime.ErrInvalidMediaParameter)) || !strings.Contains(mediaType, "/") {
		return ContentTypeOctetStream
	}
	return mediaType
}

// ContentDisposition returns inline for images, video and PDF. XML types such as SVG can run scripts and are always attachments.
func ContentDisposition(contentType string) string {
	contentType = NormalizeContentType(contentType)
	if strings.HasSuffix(contentType, "+xml") {
		return DispositionAttachment
	}
	if strings.HasPrefix(contentType, "image/") || strings.HasPrefix(contentType, "video/") || contentType == ContentTypePDF {
		return DispositionInline
	}
	return DispositionAttachment
}
