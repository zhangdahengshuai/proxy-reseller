package api

import "net/http"

type APIError struct {
	Code, HTTP int
	Msg        string
}

var (
	ErrInvalidKey  = APIError{1001, http.StatusUnauthorized, "invalid key"}
	ErrDisabled    = APIError{1002, http.StatusForbidden, "key disabled"}
	ErrExhausted   = APIError{1003, http.StatusForbidden, "quota exhausted"}
	ErrRateLimited = APIError{1004, http.StatusTooManyRequests, "too many requests"}
	ErrLimit       = APIError{1005, http.StatusBadRequest, "request limit exceeded"}
	ErrExpired     = APIError{1006, http.StatusForbidden, "key expired"}
	ErrCountry     = APIError{1007, http.StatusBadRequest, "country not supported"}
	ErrParams      = APIError{1008, http.StatusBadRequest, "invalid parameters"}
	ErrUnavailable = APIError{2001, http.StatusServiceUnavailable, "service temporarily unavailable"}
	ErrMaintenance = APIError{2002, http.StatusServiceUnavailable, "service under maintenance"}
)
