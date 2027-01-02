package metastore

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/stackshy/cloudemu/v2/internal/gcperr"
	"github.com/stackshy/cloudemu/v2/internal/gcpmask"
	msdriver "github.com/stackshy/cloudemu/v2/services/metastore/driver"
)

const jsonTrue = "true"

// validateEnums treats unspecified values like omitted fields.
func validateEnums(out object) error {
	for path, names := range msdriver.EnumNames() {
		raw := fieldValue(out, path)
		if raw == nil {
			continue
		}

		var name string
		if json.Unmarshal(raw, &name) != nil || !slices.Contains(names, name) {
			return gcperr.Invalid("invalid enum for " + path)
		}

		if name == names[0] {
			if err := replacePath(out, nil, path); err != nil {
				return err
			}
		}
	}

	return nil
}

// serviceInput drops null and computed fields before applying defaults or a mask.
func serviceInput(fields object) (object, error) {
	out, err := messageInput(fields, "")
	if err != nil {
		return nil, err
	}

	if err := validateEnums(out); err != nil {
		return nil, err
	}

	if raw := out["port"]; raw != nil {
		port, e := strconv.ParseInt(strings.Trim(string(raw), `"`), 10, 32)
		if e != nil {
			return nil, gcperr.Invalid("port must be an int32")
		}

		out["port"] = json.RawMessage(strconv.FormatInt(port, 10))
	}

	if raw := out["deletionProtection"]; raw != nil && string(raw) != jsonTrue && string(raw) != "false" {
		return nil, gcperr.Invalid("deletionProtection must be boolean")
	}

	return out, nil
}

// messageInput descends through declared messages only, preserving map keys.
func messageInput(fields object, prefix string) (object, error) {
	out := object{}

	leaves := strings.Fields(serviceLeaves)

	for key, value := range fields {
		name := gcpmask.JSONPath(key)
		path := prefix + name

		if outputField(path) || string(value) == "null" {
			continue
		}

		if !slices.Contains(leaves, path) {
			if !slices.ContainsFunc(leaves, func(leaf string) bool { return strings.HasPrefix(leaf, path+".") }) {
				return nil, gcperr.Invalid("unknown service field " + path)
			}

			child := object{}
			if !readObject(value, child) {
				return nil, gcperr.Invalid("invalid message " + path)
			}

			clean, err := messageInput(child, path+".")
			if err != nil {
				return nil, err
			}

			value, err = json.Marshal(clean)
			if err != nil {
				return nil, gcperr.Invalid("invalid message " + path)
			}
		}

		out[name] = value
	}

	return out, nil
}
