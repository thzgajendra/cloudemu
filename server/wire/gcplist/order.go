package gcplist

import (
	"slices"
	"strings"

	cerrors "github.com/stackshy/cloudemu/v2/errors"
	"github.com/stackshy/cloudemu/v2/internal/gcpmask"
)

// OrderTerm is one field and direction from an orderBy query parameter.
type OrderTerm struct {
	Field string
	Desc  bool
}

// ParseOrderBy decodes comma-separated proto or JSON field names and
// optional sort directions against the supplied wire fields.
func ParseOrderBy(raw string, fields ...string) ([]OrderTerm, error) {
	if raw == "" {
		return nil, nil
	}

	terms := strings.Split(raw, ",")
	order := make([]OrderTerm, 0, len(terms))

	for _, term := range terms {
		parts := strings.Fields(term)
		if len(parts) == 0 || len(parts) > 2 {
			return nil, cerrors.New(cerrors.InvalidArgument, "invalid orderBy")
		}

		field := gcpmask.JSONPath(parts[0])
		if !slices.Contains(fields, field) {
			return nil, cerrors.New(cerrors.InvalidArgument, "unknown orderBy field")
		}

		desc := len(parts) == 2 && strings.EqualFold(parts[1], "desc")
		if len(parts) == 2 && !desc && !strings.EqualFold(parts[1], "asc") {
			return nil, cerrors.New(cerrors.InvalidArgument, "invalid orderBy direction")
		}

		order = append(order, OrderTerm{Field: field, Desc: desc})
	}

	return order, nil
}
