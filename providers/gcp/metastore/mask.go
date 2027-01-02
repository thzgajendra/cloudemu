package metastore

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"

	"github.com/stackshy/cloudemu/v2/internal/gcperr"
	"github.com/stackshy/cloudemu/v2/internal/gcpmask"
	msdriver "github.com/stackshy/cloudemu/v2/services/metastore/driver"
)

type object = map[string]json.RawMessage

const (
	nameField     = "name"
	consumersLeaf = "networkConfig.consumers"
)

// applyMask copies the selected leaves into a private clone of the service.
func applyMask(r *msdriver.Resource, desired object, mask []string) error {
	if len(mask) == 0 {
		return gcperr.Invalid("updateMask is required")
	}

	if r.Fields == nil {
		r.Fields = object{}
	}

	for _, path := range mask {
		if err := applyPath(r.Fields, desired, path); err != nil {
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

// covers reports whether a mask path selects the leaf.
func covers(path, leaf string) bool {
	return path == "*" || leaf == path || strings.HasPrefix(leaf, path+".")
}

func applyPath(dst, src object, raw string) error {
	path := gcpmask.JSONPath(raw)
	if outputField(path) {
		return nil
	}

	if leaf, key := mapEntry(path, raw); leaf != "" {
		return replaceKey(dst, src, leaf, key)
	}

	matched := false

	for _, leaf := range strings.Fields(serviceLeaves) {
		if !covers(path, leaf) {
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
		consumersLeaf, "hiveMetastoreConfig.version":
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

	if path == consumersLeaf {
		dropOutputs(before)
		dropOutputs(after)
	}

	if !reflect.DeepEqual(before, after) {
		return gcperr.Invalid("immutable field " + path)
	}

	return nil
}

// mapEntry splits a mask path that names one entry of a map field. The key is
// taken from the raw path, because it may hold dots and underscores.
func mapEntry(path, raw string) (leaf, key string) {
	for _, leaf := range []string{"labels", "hiveMetastoreConfig.configOverrides"} {
		if !strings.HasPrefix(path, leaf+".") {
			continue
		}

		key := raw
		for range strings.Split(leaf, ".") {
			_, key, _ = strings.Cut(key, ".")
		}

		return leaf, strings.Trim(key, "`")
	}

	return "", ""
}

// replaceKey copies one entry of the map at leaf.
func replaceKey(dst, src object, leaf, key string) error {
	if key == "" {
		return gcperr.Invalid("updateMask path names no key of " + leaf)
	}

	entries, sent := object{}, object{}
	if !readObject(fieldValue(dst, leaf), entries) || !readObject(fieldValue(src, leaf), sent) {
		return gcperr.Invalid("invalid map " + leaf)
	}

	if value, ok := sent[key]; ok {
		entries[key] = value
	} else {
		delete(entries, key)
	}

	var patch any = entries

	segments := strings.Split(leaf, ".")
	for _, segment := range slices.Backward(segments) {
		patch = map[string]any{segment: patch}
	}

	body, err := json.Marshal(patch)
	if err != nil {
		return gcperr.Invalid("invalid map " + leaf)
	}

	fields := object{}
	readObject(body, fields)

	return replacePath(dst, fields, leaf)
}

// dropOutputs removes the output only fields of network consumers.
func dropOutputs(consumers any) {
	list, _ := consumers.([]any)
	for _, item := range list {
		if consumer, ok := item.(map[string]any); ok {
			delete(consumer, "endpointUri")
			delete(consumer, "endpointLocation")
		}
	}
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

// outputField identifies server-owned Service fields in the v1 discovery document.
func outputField(path string) bool {
	for _, message := range []string{"metadataManagementActivity", "lakehouseProxyConfig", "scheduledBackup.latestBackup"} {
		if path == message || strings.HasPrefix(path, message+".") {
			return true
		}
	}

	switch path {
	case nameField, "createTime", "updateTime", "uid", "endpointUri", "artifactGcsUri", "state", "stateMessage",
		"scheduledBackup.nextScheduledTime",
		"scalingConfig.autoscalingConfig.autoscalingFactor":
		return true
	}

	return false
}
