package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"quota-api/internal/quota"
)

type EmailStore interface {
	SetEmail(ctx context.Context, groupID, email string) error
	GetEmail(ctx context.Context, groupID string) (string, error)
}

type Handler struct {
	checker    *quota.Checker
	emailStore EmailStore
}

type EmailRequest struct {
	Email string `json:"email"`
}

type EmailResponse struct {
	GroupID string `json:"group_id"`
	Email   string `json:"email"`
}

type ErrorResponse struct {
	Error   string `json:"error"`
	Code    string `json:"code"`
	Details any    `json:"details,omitempty"`
}

type UploadResponse struct {
	Allowed    bool  `json:"allowed"`
	CurrentUse int64 `json:"current_use"`
	MaxBytes   int64 `json:"max_bytes"`
	FileSize   int64 `json:"file_size"`
	AfterUse   int64 `json:"after_use"`
}

type RollbackResponse struct {
	RolledBack bool  `json:"rolled_back"`
	FileSize   int64 `json:"file_size"`
}

func New(checker *quota.Checker, emailStore EmailStore) *Handler {
	return &Handler{checker: checker, emailStore: emailStore}
}

func (h *Handler) SetEmail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "only POST is allowed")
		return
	}

	groupID := r.Header.Get("X-Group-ID")
	if groupID == "" {
		writeError(w, http.StatusBadRequest, "MISSING_GROUP_ID", "X-Group-ID header is required")
		return
	}

	var req EmailRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}

	if req.Email == "" || !strings.Contains(req.Email, "@") {
		writeError(w, http.StatusBadRequest, "INVALID_EMAIL", "valid email is required")
		return
	}

	if err := h.emailStore.SetEmail(r.Context(), groupID, req.Email); err != nil {
		writeError(w, http.StatusInternalServerError, "SET_EMAIL_FAILED", err.Error())
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(EmailResponse{
		GroupID: groupID,
		Email:   req.Email,
	})
}

func (h *Handler) GetEmail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "only GET is allowed")
		return
	}

	groupID := r.Header.Get("X-Group-ID")
	if groupID == "" {
		writeError(w, http.StatusBadRequest, "MISSING_GROUP_ID", "X-Group-ID header is required")
		return
	}

	email, err := h.emailStore.GetEmail(r.Context(), groupID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "GET_EMAIL_FAILED", err.Error())
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(EmailResponse{
		GroupID: groupID,
		Email:   email,
	})
}

func (h *Handler) Upload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "only POST is allowed")
		return
	}

	groupID := r.Header.Get("X-Group-ID")
	if groupID == "" {
		writeError(w, http.StatusBadRequest, "MISSING_GROUP_ID", "X-Group-ID header is required")
		return
	}

	fileSizeStr := r.Header.Get("X-File-Size")
	if fileSizeStr == "" {
		writeError(w, http.StatusBadRequest, "MISSING_FILE_SIZE", "X-File-Size header is required")
		return
	}

	fileSize, err := strconv.ParseInt(fileSizeStr, 10, 64)
	if err != nil || fileSize < 0 {
		writeError(w, http.StatusBadRequest, "INVALID_FILE_SIZE", "X-File-Size must be a non-negative integer")
		return
	}

	result, err := h.checker.Check(r.Context(), groupID, fileSize)
	if err != nil {
		if errors.Is(err, quota.ErrQuotaExceeded) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			json.NewEncoder(w).Encode(ErrorResponse{
				Error: "quota exceeded",
				Code:  "QUOTA_EXCEEDED",
				Details: map[string]int64{
					"current_use": result.CurrentUse,
					"max_bytes":   result.MaxBytes,
					"file_size":   result.FileSize,
					"after_use":   result.AfterUse,
				},
			})
			return
		}
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(UploadResponse{
		Allowed:    result.Allowed,
		CurrentUse: result.CurrentUse,
		MaxBytes:   result.MaxBytes,
		FileSize:   result.FileSize,
		AfterUse:   result.AfterUse,
	})
}

func (h *Handler) UploadAndReserve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "only POST is allowed")
		return
	}

	groupID := r.Header.Get("X-Group-ID")
	if groupID == "" {
		writeError(w, http.StatusBadRequest, "MISSING_GROUP_ID", "X-Group-ID header is required")
		return
	}

	fileSizeStr := r.Header.Get("X-File-Size")
	if fileSizeStr == "" {
		writeError(w, http.StatusBadRequest, "MISSING_FILE_SIZE", "X-File-Size header is required")
		return
	}

	fileSize, err := strconv.ParseInt(fileSizeStr, 10, 64)
	if err != nil || fileSize < 0 {
		writeError(w, http.StatusBadRequest, "INVALID_FILE_SIZE", "X-File-Size must be a non-negative integer")
		return
	}

	result, err := h.checker.CheckAndReserve(r.Context(), groupID, fileSize)
	if err != nil {
		if errors.Is(err, quota.ErrQuotaExceeded) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			json.NewEncoder(w).Encode(ErrorResponse{
				Error: "quota exceeded",
				Code:  "QUOTA_EXCEEDED",
				Details: map[string]int64{
					"current_use": result.CurrentUse,
					"max_bytes":   result.MaxBytes,
					"file_size":   result.FileSize,
					"after_use":   result.AfterUse,
				},
			})
			return
		}
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(UploadResponse{
		Allowed:    result.Allowed,
		CurrentUse: result.CurrentUse,
		MaxBytes:   result.MaxBytes,
		FileSize:   result.FileSize,
		AfterUse:   result.AfterUse,
	})
}

func (h *Handler) Rollback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "only POST is allowed")
		return
	}

	groupID := r.Header.Get("X-Group-ID")
	if groupID == "" {
		writeError(w, http.StatusBadRequest, "MISSING_GROUP_ID", "X-Group-ID header is required")
		return
	}

	fileSizeStr := r.Header.Get("X-File-Size")
	if fileSizeStr == "" {
		writeError(w, http.StatusBadRequest, "MISSING_FILE_SIZE", "X-File-Size header is required")
		return
	}

	fileSize, err := strconv.ParseInt(fileSizeStr, 10, 64)
	if err != nil || fileSize < 0 {
		writeError(w, http.StatusBadRequest, "INVALID_FILE_SIZE", "X-File-Size must be a non-negative integer")
		return
	}

	if err := h.checker.Rollback(r.Context(), groupID, fileSize); err != nil {
		writeError(w, http.StatusInternalServerError, "ROLLBACK_FAILED", err.Error())
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(RollbackResponse{
		RolledBack: true,
		FileSize:   fileSize,
	})
}

func writeError(w http.ResponseWriter, status int, code string, msg string) {
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(ErrorResponse{
		Error: msg,
		Code:  code,
	})
}
