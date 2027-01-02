package metastore

import (
	"encoding/json"
	"reflect"
	"strings"

	"github.com/stackshy/cloudemu/v2/internal/gcperr"
	"github.com/stackshy/cloudemu/v2/internal/gcpmask"
	msdriver "github.com/stackshy/cloudemu/v2/services/metastore/driver"
)

type object = map[string]json.RawMessage

// applyMask copies the selected leaves into a private clone of the service.
func applyMask(r *msdriver.Resource, desired object, mask []string) error {
	if len(mask) == 0 {
		return gcperr.Invalid("updateMask is required")
	}

	if r.Fields == nil {
		r.Fields = object{}
	}

	for _, path := range mask {
		if err := applyPath(r.Fields, desired, gcpmask.JSONPath(path)); err != nil {
			return err
		}
	}

	return nil
}

// Service leaves from the Metastore v1 discovery document. Maps and lists
// are terminal paths. Expanding messages keeps server-owned children intact.
const serviceLeaves = `
labels tier port deletionProtection network databaseType releaseChannel tags encryptionConfig.kmsKey networkConfig.consumers
scheduledBackup.cronSchedule scheduledBackup.backupLocation scheduledBackup.enabled scheduledBackup.timeZone
telemetryConfig.logFormat metadataIntegration.dataCatalogConfig.enabled
hiveMetastoreConfig.version hiveMetastoreConfig.endpointProtocol hiveMetastoreConfig.configOverrides hiveMetastoreConfig.auxiliaryVersions
hiveMetastoreConfig.kerberosConfig.keytab.cloudSecret hiveMetastoreConfig.kerberosConfig.principal
hiveMetastoreConfig.kerberosConfig.krb5ConfigGcsUri maintenanceWindow.hourOfDay maintenanceWindow.dayOfWeek
scalingConfig.scalingFactor scalingConfig.instanceSize scalingConfig.autoscalingConfig.autoscalingEnabled
scalingConfig.autoscalingConfig.limitConfig.maxScalingFactor scalingConfig.autoscalingConfig.limitConfig.minScalingFactor`

func applyPath(dst, src object, path string) error {
	if outputField(path) {
		return nil
	}

	matched := false

	for _, leaf := range strings.Fields(serviceLeaves) {
		if path != "*" && leaf != path && !strings.HasPrefix(leaf, path+".") {
			continue
		}

		matched = true

		if immutable(leaf) {
			if err := checkImmutable(dst, src, leaf, path == leaf); err != nil {
				return err
			}

			continue
		}

		if err := replacePath(dst, src, leaf); err != nil {
			return err
		}
	}

	if !matched {
		return gcperr.Invalid("unknown updateMask path " + path)
	}

	return nil
}

func immutable(path string) bool {
	switch path {
	case "network", "databaseType", "releaseChannel", "tags", "encryptionConfig.kmsKey",
		"networkConfig.consumers", "hiveMetastoreConfig.version":
		return true
	}

	return false
}

func fieldValue(fields object, path string) json.RawMessage {
	head, tail, more := strings.Cut(path, ".")
	if !more {
		return fields[head]
	}

	child := object{}
	readObject(fields[head], child)

	return fieldValue(child, tail)
}

func checkImmutable(dst, src object, path string, explicit bool) error {
	raw := fieldValue(src, path)
	if raw == nil && !explicit {
		return nil
	}

	var before, after any

	_ = json.Unmarshal(fieldValue(dst, path), &before)
	_ = json.Unmarshal(raw, &after)

	if !reflect.DeepEqual(before, after) {
		return gcperr.Invalid("immutable field " + path)
	}

	return nil
}

// replacePath descends into messages without replacing unmasked siblings.
func replacePath(dst, src object, path string) error {
	field, rest, nested := strings.Cut(path, ".")
	if !nested {
		if value, ok := src[field]; ok {
			dst[field] = append(json.RawMessage(nil), value...)
		} else {
			delete(dst, field)
		}

		return nil
	}

	left, right := object{}, object{}
	if !readObject(dst[field], left) || !readObject(src[field], right) {
		return gcperr.Invalid("invalid message field " + field)
	}

	if err := replacePath(left, right, rest); err != nil {
		return err
	}

	if len(left) == 0 {
		delete(dst, field)
		return nil
	}

	raw, err := json.Marshal(left)
	if err != nil {
		return gcperr.Invalid("invalid field " + field)
	}

	dst[field] = raw

	return nil
}

func readObject(raw json.RawMessage, dst object) bool {
	return len(raw) == 0 || json.Unmarshal(raw, &dst) == nil
}

const nameField = "name"

// outputField identifies server-owned Service fields in the v1 discovery document.
func outputField(path string) bool {
	switch path {
	case nameField, "createTime", "updateTime", "uid", "endpointUri", "artifactGcsUri", "state", "stateMessage",
		"metadataManagementActivity", "lakehouseProxyConfig", "scheduledBackup.nextScheduledTime", "scheduledBackup.latestBackup",
		"scalingConfig.autoscalingConfig.autoscalingFactor":
		return true
	}

	return false
}
