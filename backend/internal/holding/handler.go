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
	mux.HandleFunc("GET /api/v1/companies/{companyID}/accounts", h.listAccounts)
	mux.HandleFunc("POST /api/v1/companies/{companyID}/accounts", h.createAccount)
	mux.HandleFunc("GET /api/v1/companies/{companyID}/fiscal-periods", h.listFiscalPeriods)
	mux.HandleFunc("POST /api/v1/companies/{companyID}/fiscal-periods", h.createFiscalPeriod)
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

func (h *Handler) listAccounts(w http.ResponseWriter, r *http.Request) {
	items, err := h.store.ListCompanyAccounts(r.Context(), r.PathValue("companyID"))
	if errors.Is(err, ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "شرکت پیدا نشد."})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "دریافت کدینگ حساب ممکن نشد."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) createAccount(w http.ResponseWriter, r *http.Request) {
	if !isActiveAdmin(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "دسترسی مدیر لازم است."})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var input CompanyAccountInput
	if err := decoder.Decode(&input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "بدنهٔ درخواست معتبر نیست."})
		return
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "بدنهٔ درخواست معتبر نیست."})
		return
	}
	item, err := h.store.CreateCompanyAccount(r.Context(), r.PathValue("companyID"), input)
	switch {
	case errors.Is(err, ErrInvalidAccountingInput):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "اطلاعات حساب معتبر نیست."})
	case errors.Is(err, ErrAccountingConflict):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "کد حساب تکراری است."})
	case errors.Is(err, ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "شرکت یا حساب والد پیدا نشد."})
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "ثبت حساب ممکن نشد."})
	default:
		writeJSON(w, http.StatusCreated, item)
	}
}

func (h *Handler) listFiscalPeriods(w http.ResponseWriter, r *http.Request) {
	items, err := h.store.ListFiscalPeriods(r.Context(), r.PathValue("companyID"))
	if errors.Is(err, ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "شرکت پیدا نشد."})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "دریافت دوره‌های مالی ممکن نشد."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) createFiscalPeriod(w http.ResponseWriter, r *http.Request) {
	if !isActiveAdmin(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "دسترسی مدیر لازم است."})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var input FiscalPeriodInput
	if err := decoder.Decode(&input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "بدنهٔ درخواست معتبر نیست."})
		return
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "بدنهٔ درخواست معتبر نیست."})
		return
	}
	item, err := h.store.CreateFiscalPeriod(r.Context(), r.PathValue("companyID"), input)
	switch {
	case errors.Is(err, ErrInvalidAccountingInput):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "اطلاعات دورهٔ مالی معتبر نیست."})
	case errors.Is(err, ErrAccountingConflict):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "کد دوره تکراری است یا بازهٔ تاریخ با دوره‌ای دیگر هم‌پوشانی دارد."})
	case errors.Is(err, ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "شرکت پیدا نشد."})
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "ثبت دورهٔ مالی ممکن نشد."})
	default:
		writeJSON(w, http.StatusCreated, item)
	}
}

func isActiveAdmin(r *http.Request) bool {
	user, ok := auth.UserFromContext(r.Context())
	return ok && user.Role == "admin" && user.Status == "active"
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
