// Package driver defines the portable interface for the Google Dataproc
// Metastore control plane (metastore.googleapis.com/v1). It is control-plane
// only: the single location-scoped resource collection a Terraform google
// provider or a real google.golang.org/api/metastore client CRUDs is modeled:
//
//	projects/{p}/locations/{region}/services/{id}
//
// and the long-running operations its mutating RPCs return, which are
// location-scoped and share the operations space the shared GCP LRO poller owns:
//
//	projects/{p}/locations/{region}/operations/{op}
//
// The provider fills server defaults and computed fields so clients see
// consistent values on refresh. Optional Hive and telemetry blocks stay
// absent when omitted, as Terraform expects.
//
// metadataImports, backups, federations, and any real Hive metastore data plane
// are out of scope (see BUILDOUT_BACKLOG.md).
package driver

import (
	"context"
	"encoding/json"
	"time"
)

// Resource is one Dataproc Metastore service. Name components are stored
// separately so the full resource name and location scoping can be rebuilt
// without re-parsing. CreateTime/UpdateTime are derived deterministically and
// stay stable across reads. Fields holds normalized inputs, defaults and
// output fields, including the endpoint derived from protocol and port.
type Resource struct {
	Project    string
	Location   string
	ID         string
	CreateTime time.Time
	UpdateTime time.Time
	Fields     map[string]json.RawMessage
}

// Config is the input to a create or patch. Fields carries the caller-supplied
// body. The provider ignores output-only values and fills defaults.
type Config struct {
	RequestID string
	Project   string
	Location  string
	ID        string
	Fields    map[string]json.RawMessage
}

// Operation is a completed long-running operation. Every CloudEmu mutation
// finishes synchronously, so Done is always true; the shared poller replays it
// so an SDK or Terraform LRO wait terminates on the first poll.
type Operation struct {
	Name       string // projects/{p}/locations/{region}/operations/{op}
	Done       bool
	TargetName string    // the service the operation acted on
	Type       string    // create | update | delete
	CreateTime time.Time // when the operation ran; it finished at the same moment
}

// Metastore is the control-plane interface a provider implements for the
// services collection.
//
//cloudemu:primary
type Metastore interface {
	CreateService(ctx context.Context, cfg *Config) (*Resource, *Operation, error)
	GetService(ctx context.Context, project, location, id string) (*Resource, error)
	ListServices(ctx context.Context, project, location string) ([]Resource, error)
	PatchService(ctx context.Context, cfg *Config, mask []string) (*Resource, *Operation, error)
	DeleteService(ctx context.Context, project, location, id string) (*Operation, error)

	// GetOperation resolves a (done) long-running operation by name, for a
	// standalone package server's own operations poll.
	GetOperation(ctx context.Context, name string) (*Operation, error)

	// OwnsService reports whether the named service exists. The server routes the
	// services path, shared with Cloud Run, by it.
	OwnsService(project, location, id string) bool
}
