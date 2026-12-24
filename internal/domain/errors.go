package domain

import "errors"

var (
	ErrValidation       = errors.New("validation error")
	ErrUnauthorized     = errors.New("unauthorized")
	ErrForbidden        = errors.New("forbidden")
	ErrNotFound         = errors.New("not found")
	ErrConflict         = errors.New("conflict")
	ErrUpstreamFailure  = errors.New("upstream dependency failure")
	ErrInvalidTransition = errors.New("invalid commission status transition")
)
