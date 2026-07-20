package knowledge

import "errors"

var (
	ErrNotFound                = errors.New("knowledge resource not found")
	ErrNameTaken               = errors.New("knowledge base name is already taken")
	ErrInvalidTransition       = errors.New("invalid document state transition")
	ErrUnsupportedDocument     = errors.New("unsupported document type")
	ErrDocumentTooLarge        = errors.New("document is too large")
	ErrDocumentTextUnavailable = errors.New("document text unavailable")
	ErrConsentRequired         = errors.New("third-party processing consent is required")
)
