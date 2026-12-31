package domain

import "errors"

var (
	ErrNoteNotFound      = errors.New("note not found")
	ErrNoteAlreadyExists = errors.New("note already exists")
	ErrInvalidPath       = errors.New("invalid path")
	ErrInvalidVaultID    = errors.New("invalid vault id")
	ErrConflict          = errors.New("sync conflict")
	ErrUnauthorized      = errors.New("unauthorized")
	ErrRemoteUnavailable = errors.New("remote unavailable")
	ErrInvalidConfig     = errors.New("invalid configuration")
)
