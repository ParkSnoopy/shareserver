//go:build api

package httpx

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	"shareserver/internal/share"
)

// APIEnabled reports whether the optional public API was compiled in.
const APIEnabled = true

const maxPrivateKeyBytes = 64 << 10

func (h *Handler) registerAPI(r chi.Router) {
	r.Get("/api/", h.apiPage)
	r.Post("/api/v0/upload", h.uploadPost)
	r.Post("/api/v0/list", h.apiPrivateListPost)
	r.Get("/api/v0/download/{id}", h.downloadGet)
	r.Post("/api/v0/download/{id}", h.downloadPost)
}

type apiPageData struct {
	pageContext
	Archives []share.Share
}

func (h *Handler) apiPage(w http.ResponseWriter, r *http.Request) {
	archives, _ := h.archivesForKey(r, "")
	h.renderTemplate(w, http.StatusOK, "api.html", apiPageData{
		pageContext: h.pageContext(r, "API"),
		Archives:    archives,
	})
}

type privateArchiveResponse struct {
	ID              string          `json:"id"`
	Title           string          `json:"title"`
	URL             string          `json:"url"`
	DownloadURL     string          `json:"download_url"`
	Size            int64           `json:"size"`
	ExpiresAt       string          `json:"expires_at"`
	CreatedAt       string          `json:"created_at"`
	CipherMeta      json.RawMessage `json:"cipher_meta"`
	Encryption      string          `json:"encryption"`
	SecurityWarning bool            `json:"security_warning"`
	AdminMessage    string          `json:"admin_message"`
}

// apiPrivateListPost returns active private archives matching one body-only lookup key.
func (h *Handler) apiPrivateListPost(w http.ResponseWriter, r *http.Request) {
	if !h.secureRequest(r) {
		http.Error(w, "HTTPS required", http.StatusUpgradeRequired)
		return
	}
	privateKey, err := requestBodyValue(r, "private_key", maxPrivateKeyBytes)
	if err != nil {
		http.Error(w, "invalid private key request", http.StatusBadRequest)
		return
	}
	h.ReconcileBlobStore()
	matches := h.Store.ListByKey(share.ActiveAt(requestTime(r)), h.privateHash(privateKey))
	archives := make([]privateArchiveResponse, 0, len(matches))
	for _, match := range matches {
		cipherMeta := json.RawMessage(match.CipherMeta)
		encryption := "client"
		if match.IsPlainZIP() {
			encryption, cipherMeta = "none", nil
		} else if !json.Valid(cipherMeta) {
			cipherMeta = json.RawMessage(`{}`)
		}
		expiresAt := ""
		if match.ExpiresAt.Valid {
			expiresAt = match.ExpiresAt.String
		}
		archives = append(archives, privateArchiveResponse{
			ID: match.ID, Title: match.Title, URL: "/s/" + match.ID,
			DownloadURL: "/api/v0/download/" + match.ID,
			ExpiresAt:   expiresAt, CreatedAt: match.CreatedAt, Encryption: encryption,
			Size: match.Size, CipherMeta: cipherMeta,
			SecurityWarning: match.SecurityWarning, AdminMessage: match.AdminMessage,
		})
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"archives": archives})
}
