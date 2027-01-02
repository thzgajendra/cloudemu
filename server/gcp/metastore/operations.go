package metastore

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/stackshy/cloudemu/v2/server/wire/gcprest"
	msdriver "github.com/stackshy/cloudemu/v2/services/metastore/driver"
)

const (
	defaultPageSize = 500
	maxPageSize     = 1000
)

// createService takes the required serviceId from the query. The provider
// seeds computed fields once so the inline operation and later GETs agree.
func (h *Handler) createService(w http.ResponseWriter, r *http.Request, rt route) {
	fields, ok := decodeBody(w, r)
	if !ok {
		return
	}

	id := r.URL.Query().Get(serviceIDParam)

	res, op, err := h.db.CreateService(r.Context(), &msdriver.Config{
		Project: rt.project, Location: rt.location, ID: id, Fields: fields, RequestID: r.URL.Query().Get("requestId"),
	})
	if err != nil {
		gcprest.WriteCErr(w, err)
		return
	}

	writeResourceOperation(w, op, res)
}

// getService handles GET .../services/{id}.
func (h *Handler) getService(w http.ResponseWriter, r *http.Request, rt route) {
	res, err := h.db.GetService(r.Context(), rt.project, rt.location, rt.name)
	if err != nil {
		gcprest.WriteCErr(w, err)
		return
	}

	writeService(w, res)
}

// listServices filters and orders the project or location before paging.
func (h *Handler) listServices(w http.ResponseWriter, r *http.Request, rt route) {
	all, err := h.db.ListServices(r.Context(), rt.project, rt.location)
	if err != nil {
		gcprest.WriteCErr(w, err)
		return
	}

	items, next, err := servicePage(all, r.URL.Query())
	if err != nil {
		gcprest.WriteCErr(w, err)
		return
	}

	gcprest.WriteJSON(w, http.StatusOK, struct {
		Services      []json.RawMessage `json:"services,omitempty"`
		NextPageToken string            `json:"nextPageToken,omitempty"`
	}{items, next})
}

// patchService passes complete paths to the provider so nested updates
// preserve unmasked siblings. The operation completes inline.
func (h *Handler) patchService(w http.ResponseWriter, r *http.Request, rt route) {
	fields, ok := decodeBody(w, r)
	if !ok {
		return
	}

	mask := parseMask(r.URL.Query().Get("updateMask"))

	res, op, err := h.db.PatchService(r.Context(), &msdriver.Config{
		Project: rt.project, Location: rt.location, ID: rt.name, Fields: fields,
	}, mask)
	if err != nil {
		gcprest.WriteCErr(w, err)
		return
	}

	writeResourceOperation(w, op, res)
}

// deleteService handles DELETE .../services/{id}. The operation completes inline
// with a google.protobuf.Empty response.
func (h *Handler) deleteService(w http.ResponseWriter, r *http.Request, rt route) {
	op, err := h.db.DeleteService(r.Context(), rt.project, rt.location, rt.name)
	if err != nil {
		gcprest.WriteCErr(w, err)
		return
	}

	gcprest.WriteJSON(w, http.StatusOK, operationJSON{
		Name: op.Name, Done: true,
		Metadata: gcprest.OperationMetadata(opMetaTypeURL, op.CreateTime, op.TargetName, op.Type),
		Response: gcprest.EmptyAny(),
	})
}

// parseMask splits a comma-separated updateMask query param into field paths.
func parseMask(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}

	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))

	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}

	return out
}
