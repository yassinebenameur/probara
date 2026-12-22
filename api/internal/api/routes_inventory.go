package api

import (
	"github.com/go-chi/chi/v5"

	inventoryhandlers "github.com/yassinebenameur/probara/api/internal/handlers/inventory"
	"github.com/yassinebenameur/probara/shared/certinventory"
	"github.com/yassinebenameur/probara/shared/logger"
)

// mountInventoryRoutes mounts the certificate and domain inventory reads on
// the protected router. The scheduler's ingest writes the inventory through
// shared/certinventory; these routes only read it.
func mountInventoryRoutes(r chi.Router, db certinventory.Querier, log *logger.Logger) {
	h := inventoryhandlers.NewHandlers(db, log)
	r.Get("/inventory/certificates", h.ListCertificates)
	r.Get("/inventory/certificates/{monitor_id}/history", h.CertificateHistory)
	r.Get("/inventory/domains", h.ListDomains)
}
