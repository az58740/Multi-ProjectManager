package holding

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/az58740/multi-project-manager/backend/internal/auth"
)

type Handler struct{ store Store }

func NewHandler(store Store) *Handler { return &Handler{store: store} }

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/companies", h.list)
	mux.HandleFunc("POST /api/v1/companies", h.create)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	items, err := h.store.ListCompanies(r.Context())
	if err != nil { writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "دریافت شرکت‌ها ممکن نشد."}); return }
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	user, ok := auth.UserFromContext(r.Context())
	if !ok || user.Role != "admin" || user.Status != "active" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "دسترسی مدیر لازم است."})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var input CompanyInput
	if err := decoder.Decode(&input); err != nil { writeJSON(w, http.StatusBadRequest, map[string]string{"error": "بدنهٔ درخواست معتبر نیست."}); return }
	var extra any
	if decoder.Decode(&extra) != io.EOF { writeJSON(w, http.StatusBadRequest, map[string]string{"error": "بدنهٔ درخواست معتبر نیست."}); return }
	item, err := h.store.CreateCompany(r.Context(), input)
	switch {
	case errors.Is(err, ErrInvalidInput):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "اطلاعات شرکت معتبر نیست."})
	case errors.Is(err, ErrConflict):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "کد شرکت تکراری است."})
	case errors.Is(err, ErrNotFound):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "شرکت مادر پیدا نشد."})
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "ثبت شرکت ممکن نشد."})
	default:
		writeJSON(w, http.StatusCreated, item)
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
