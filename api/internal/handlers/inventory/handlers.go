// Package inventory serves the certificate and domain inventory
// (shared/certinventory): the certificates and domain registrations the
// workspace's monitors observe. All three routes are reads, open to every
// role that can read monitors; the ingest is the only writer.
package inventory

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	apierrors "github.com/yassinebenameur/probara/api/internal/errors"
	"github.com/yassinebenameur/probara/api/internal/httpx"
	"github.com/yassinebenameur/probara/shared/certinventory"
	"github.com/yassinebenameur/probara/shared/logger"
)

// Handlers reads the inventory of the request's workspace.
type Handlers struct {
	db     certinventory.Querier
	logger *logger.Logger
	now    func() time.Time
}

// NewHandlers returns the inventory handlers.
func NewHandlers(db certinventory.Querier, log *logger.Logger) *Handlers {
	return &Handlers{db: db, logger: log, now: time.Now}
}

// maxFilterDays bounds the day filters (a certificate term is at most a few
// years; a registration ten).
const maxFilterDays = 3650

// daysParam reads an optional day-count filter: absent is nil, anything but
// an integer in 0..maxFilterDays is a validation error.
func daysParam(r *http.Request, name string) (*int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return nil, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n > maxFilterDays {
		return nil, errors.New(name + " must be a whole number of days between 0 and " + strconv.Itoa(maxFilterDays))
	}
	return &n, nil
}

// ListCertificates handles GET /api/v1/inventory/certificates: the distinct
// certificates in use, soonest expiry first, optionally filtered by
// ?expiring_within_days=, ?changed_within_days=, ?q= and ?monitor_id= (404
// when that monitor is not the workspace's).
func (h *Handlers) ListCertificates(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := httpx.TenantID(w, r)
	if !ok {
		return
	}
	var filter certinventory.CertificateFilter
	var err error
	if filter.ExpiringWithinDays, err = daysParam(r, "expiring_within_days"); err != nil {
		apierrors.WriteValidationError(w, err.Error())
		return
	}
	if filter.ChangedWithinDays, err = daysParam(r, "changed_within_days"); err != nil {
		apierrors.WriteValidationError(w, err.Error())
		return
	}
	filter.Query = r.URL.Query().Get("q")
	if raw := strings.TrimSpace(r.URL.Query().Get("monitor_id")); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			apierrors.WriteValidationError(w, "monitor_id must be a monitor ID")
			return
		}
		filter.MonitorID = &id
	}
	page, size := httpx.PageWithLimits(r, certinventory.DefaultPageSize, certinventory.MaxPageSize)
	result, err := certinventory.ListCertificates(r.Context(), h.db, tenantID, filter, page, size, h.now())
	if errors.Is(err, certinventory.ErrNotFound) {
		apierrors.WriteNotFoundError(w, "monitor not found")
		return
	}
	if err != nil {
		h.fail(w, "list certificate inventory", tenantID, uuid.Nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, result)
}

// CertificateHistory handles GET
// /api/v1/inventory/certificates/{monitor_id}/history: every certificate the
// monitor has seen, in use first.
func (h *Handlers) CertificateHistory(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := httpx.TenantID(w, r)
	if !ok {
		return
	}
	monitorID, err := uuid.Parse(chi.URLParam(r, "monitor_id"))
	if err != nil {
		apierrors.WriteValidationError(w, "invalid monitor ID")
		return
	}
	result, err := certinventory.CertificateHistoryFor(r.Context(), h.db, tenantID, monitorID, h.now())
	if errors.Is(err, certinventory.ErrNotFound) {
		apierrors.WriteNotFoundError(w, "monitor not found")
		return
	}
	if err != nil {
		h.fail(w, "read certificate history", tenantID, monitorID, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, result)
}

// ListDomains handles GET /api/v1/inventory/domains: the domain monitors'
// registrations, soonest expiry first.
func (h *Handlers) ListDomains(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := httpx.TenantID(w, r)
	if !ok {
		return
	}
	page, size := httpx.PageWithLimits(r, certinventory.DefaultPageSize, certinventory.MaxPageSize)
	result, err := certinventory.ListDomains(r.Context(), h.db, tenantID, page, size, h.now())
	if err != nil {
		h.fail(w, "list domain inventory", tenantID, uuid.Nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, result)
}

func (h *Handlers) fail(w http.ResponseWriter, what string, tenantID, monitorID uuid.UUID, err error) {
	fields := map[string]interface{}{"error": err.Error(), "tenant_id": tenantID}
	if monitorID != uuid.Nil {
		fields["monitor_id"] = monitorID
	}
	h.logger.WithFields(fields).Error("Failed to " + what)
	apierrors.WriteInternalError(w, "failed to "+what)
}
