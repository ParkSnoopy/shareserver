//go:build !api

package httpx

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

// APIEnabled reports whether the optional public API was compiled in.
const APIEnabled = false

func (h *Handler) registerAPI(r chi.Router) {
	r.Get("/api/", func(w http.ResponseWriter, r *http.Request) {
		context := h.pageContext(r, "API")
		h.renderTemplate(w, http.StatusOK, "api-disabled.html", context)
	})
}
