package metastore

import (
	"encoding/json"
	"net/http"
	"time"

	cerrors "github.com/stackshy/cloudemu/v2/errors"
	"github.com/stackshy/cloudemu/v2/server/wire"
	"github.com/stackshy/cloudemu/v2/server/wire/gcpenum"
	"github.com/stackshy/cloudemu/v2/server/wire/gcprest"
	msdriver "github.com/stackshy/cloudemu/v2/services/metastore/driver"
)

// maxBodyBytes caps a decoded request body.
const maxBodyBytes = 8 << 20

// operationJSON mirrors google.longrunning.Operation. Mutating ops complete
// inline, so `done` is always true; `response` carries the resulting service
// (an Any for create/patch, google.protobuf.Empty for delete).
type operationJSON struct {
	Name     string          `json:"name"`
	Done     bool            `json:"done"`
	Metadata json.RawMessage `json:"metadata,omitempty"`
	Response json.RawMessage `json:"response,omitempty"`
}

// decodeBody normalizes GAPIC integer enums before the provider validates
// their names. Only declared paths are enums, even in a body with map keys.
func decodeBody(w http.ResponseWriter, r *http.Request) (map[string]json.RawMessage, bool) {
	fields := map[string]json.RawMessage{}

	// The enum rewrite reads the first JSON value only, so check the whole body.
	raw, err := wire.PeekBody(r, maxBodyBytes)
	if err == nil {
		err = json.Unmarshal(raw, &fields)
	}

	if err != nil {
		gcprest.WriteCErr(w, cerrors.New(cerrors.InvalidArgument, err.Error()))
		return nil, false
	}

	if !gcpenum.DecodeJSON(w, r, &fields, enumFields()) {
		return nil, false
	}

	return fields, true
}

// toResourceJSON renders a driver service as metastore/v1 wire JSON, merging the
// verbatim body fields (including the seeded output-only and defaulted values)
// with the computed name/createTime/updateTime output fields.
func toResourceJSON(r *msdriver.Resource) (json.RawMessage, error) {
	// r.Fields is populated from the request body. Guard the raw field count
	// against a cap that leaves headroom for the injected computed fields. There
	// is no runtime arithmetic on the request-derived value, so nothing for an
	// overflow check to flag, and the guard bounds the allocation. The map still
	// grows to hold every entry; this only sizes the initial hint.
	const maxResourceFields = 10000

	capHint := len(r.Fields)
	if capHint > maxResourceFields-minComputedFields {
		capHint = maxResourceFields - minComputedFields
	}

	m := make(map[string]json.RawMessage, capHint)
	for k, v := range r.Fields {
		// Proto JSON omits the empty string default even when explicitly set.
		if k == "stateMessage" && string(v) == `""` {
			continue
		}

		m[k] = v
	}

	if err := putJSON(m, "name", resourceName(r.Project, r.Location, r.ID)); err != nil {
		return nil, err
	}

	if err := putJSON(m, "createTime", formatTime(r.CreateTime)); err != nil {
		return nil, err
	}

	if err := putJSON(m, "updateTime", formatTime(r.UpdateTime)); err != nil {
		return nil, err
	}

	return json.Marshal(m)
}

// responseAny wraps a service JSON object as a google.protobuf.Any (adding the
// "@type" discriminator), the shape a completed operation's `response` carries.
func responseAny(resourceJSON json.RawMessage) json.RawMessage {
	var fields map[string]json.RawMessage
	if json.Unmarshal(resourceJSON, &fields) != nil {
		return nil
	}

	fields["@type"] = json.RawMessage(`"` + serviceTypeURL + `"`)

	out, err := json.Marshal(fields)
	if err != nil {
		return nil
	}

	return out
}

// writeService renders a driver service as metastore/v1 wire JSON.
func writeService(w http.ResponseWriter, res *msdriver.Resource) {
	raw, err := toResourceJSON(res)
	if err != nil {
		gcprest.WriteCErr(w, cerrors.New(cerrors.Internal, err.Error()))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

// writeResourceOperation writes a completed operation carrying the service as its
// Any-typed response (create/patch).
func writeResourceOperation(w http.ResponseWriter, op *msdriver.Operation, res *msdriver.Resource) {
	raw, err := toResourceJSON(res)
	if err != nil {
		gcprest.WriteCErr(w, cerrors.New(cerrors.Internal, err.Error()))
		return
	}

	gcprest.WriteJSON(w, http.StatusOK, operationJSON{
		Name: op.Name, Done: true,
		Metadata: gcprest.OperationMetadata(opMetaTypeURL, op.CreateTime, op.TargetName, op.Type),
		Response: responseAny(raw),
	})
}

// putJSON marshals val and stores it under key in m.
func putJSON(m map[string]json.RawMessage, key string, val any) error {
	raw, err := json.Marshal(val)
	if err != nil {
		return err
	}

	m[key] = raw

	return nil
}

// formatTime renders t as RFC3339Nano; a zero time renders as the empty string.
func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}

	return t.UTC().Format(time.RFC3339Nano)
}
