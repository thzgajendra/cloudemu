// Package metastore provides an in-memory mock of the Google Dataproc Metastore
// control plane (metastore.googleapis.com/v1). It models metastore services and
// the long-running operations their mutating RPCs return. It is control-plane
// only: metadataImports, backups, federations, and any real Hive metastore data
// plane are out of scope.
package metastore

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"sync"

	"github.com/stackshy/cloudemu/v2/config"
	cerrors "github.com/stackshy/cloudemu/v2/errors"
	"github.com/stackshy/cloudemu/v2/internal/gcperr"
	"github.com/stackshy/cloudemu/v2/internal/idempotency"
	"github.com/stackshy/cloudemu/v2/internal/memstore"
	"github.com/stackshy/cloudemu/v2/providers/operations"
	msdriver "github.com/stackshy/cloudemu/v2/services/metastore/driver"
	opdriver "github.com/stackshy/cloudemu/v2/services/operations/driver"
)

var _ msdriver.Metastore = (*Mock)(nil)

const servicesColl = "services"

// Mock is the in-memory Dataproc Metastore control-plane implementation. Each
// service is keyed by its full GCP resource name.
type Mock struct {
	mu       sync.RWMutex
	requests idempotency.Keys

	services *memstore.Store[msdriver.Resource]

	opts *config.Options
	// ops holds the operations the mutating calls return.
	ops opdriver.Store

	writes *memstore.Counter // of the whole state, for Generation
}

// New creates a new Dataproc Metastore mock.
// The operations it returns are recorded in ops and read back from it.
func New(opts *config.Options, ops opdriver.Store) *Mock {
	writes := memstore.NewCounter()
	counted := memstore.WithCounter(writes)

	return &Mock{
		writes:   writes,
		services: memstore.New[msdriver.Resource](counted),
		opts:     opts,
		ops:      ops,
	}
}

// resourceName builds the full service resource name.
func resourceName(project, location, id string) string {
	return "projects/" + project + "/locations/" + location + "/" + servicesColl + "/" + id
}

// newOp records a completed operation after releasing the service mutex.
func (m *Mock) newOp(project, location, opType, target, requestID string, res *msdriver.Resource) (*msdriver.Operation, error) {
	start := operations.LocationStart(m.opts.Clock, msdriver.OperationService, project, location, opType, target)
	start.RequestID = requestID

	rec, err := operations.RecordResult(m.ops, start, res)
	if err != nil {
		return nil, err
	}

	return toOperation(&rec), nil
}

// toOperation is a record in the driver's shape.
func toOperation(rec *opdriver.Operation) *msdriver.Operation {
	return &msdriver.Operation{Name: rec.Name, Done: rec.Done, TargetName: rec.Target, Type: rec.Type, CreateTime: rec.Created}
}

var requestUUID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

var serviceID = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9-]{0,61}[a-zA-Z0-9]$`)

// validateCreate checks the required query ID and the optional nonzero UUID.
func validateCreate(cfg *msdriver.Config, requestID string) error {
	if cfg.ID == "" {
		return gcperr.MissingID(servicesColl)
	}

	if !serviceID.MatchString(cfg.ID) {
		return gcperr.Invalid("invalid serviceId")
	}

	if cfg.Location == "" {
		return cerrors.New(cerrors.InvalidArgument, "location is required")
	}

	if requestID != "" && (!requestUUID.MatchString(requestID) || requestID == "00000000-0000-0000-0000-000000000000") {
		return gcperr.Invalid("requestId must be a nonzero UUID")
	}

	return nil
}

// CreateService provisions a service with defaults and stable computed fields.
func (m *Mock) CreateService(ctx context.Context, cfg *msdriver.Config) (
	*msdriver.Resource, *msdriver.Operation, error,
) {
	requestID := strings.ToLower(cfg.RequestID)
	if err := validateCreate(cfg, requestID); err != nil {
		return nil, nil, err
	}

	key := resourceName(cfg.Project, cfg.Location, cfg.ID)

	if requestID != "" {
		release := m.requests.HoldKeys(ctx, key)
		defer release()

		previous, err := m.ops.FirstOperation(ctx, requestID, "create", key)
		if err == nil && previous.Service == msdriver.OperationService {
			return replayCreate(previous)
		}

		if err != nil && !cerrors.IsNotFound(err) {
			return nil, nil, err
		}
	}

	fields, err := serviceInput(cfg.Fields)
	if err != nil {
		return nil, nil, err
	}

	out, err := m.insert(cfg, key, fields)
	if err != nil {
		return nil, nil, err
	}

	op, err := m.newOp(cfg.Project, cfg.Location, "create", key, requestID, out)
	if err != nil {
		return nil, nil, err
	}

	return out, op, nil
}

// replayCreate returns the original operation snapshot even after later patches.
func replayCreate(previous *opdriver.Operation) (*msdriver.Resource, *msdriver.Operation, error) {
	var result msdriver.Resource
	if json.Unmarshal(previous.Result, &result) != nil {
		return nil, nil, cerrors.New(cerrors.Internal, "invalid stored service")
	}

	return &result, toOperation(previous), nil
}

func (m *Mock) insert(cfg *msdriver.Config, key string, fields object) (*msdriver.Resource, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.services.Has(key) {
		return nil, cerrors.Newf(cerrors.AlreadyExists, "service %q already exists", cfg.ID)
	}

	now := m.opts.Clock.Now().UTC()
	res := msdriver.Resource{
		Project:    cfg.Project,
		Location:   cfg.Location,
		ID:         cfg.ID,
		CreateTime: now,
		UpdateTime: now,
		Fields:     fields,
	}

	seedService(fields, key)
	m.services.Set(key, res.Clone())

	return &res, nil
}

// GetService returns a service by identity, cloned.
func (m *Mock) GetService(_ context.Context, project, location, id string) (*msdriver.Resource, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	r, ok := m.services.Get(resourceName(project, location, id))
	if !ok {
		return nil, notFoundErr(project, location, id)
	}

	out := r.Clone()

	return &out, nil
}

// ListServices returns services in one location or across the project for "-".
func (m *Mock) ListServices(_ context.Context, project, location string) ([]msdriver.Resource, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	all := m.services.SortedValues()
	out := make([]msdriver.Resource, 0, len(all))

	for i := range all {
		if all[i].Project == project && (location == "-" || all[i].Location == location) {
			out = append(out, all[i].Clone())
		}
	}

	return out, nil
}

// PatchService updates only masked paths and returns the completed LRO.
func (m *Mock) PatchService(_ context.Context, cfg *msdriver.Config, mask []string) (
	*msdriver.Resource, *msdriver.Operation, error,
) {
	fields, err := serviceInput(cfg.Fields)
	if err != nil {
		return nil, nil, err
	}

	key := resourceName(cfg.Project, cfg.Location, cfg.ID)

	out, err := m.update(cfg, key, fields, mask)
	if err != nil {
		return nil, nil, err
	}

	op, err := m.newOp(cfg.Project, cfg.Location, "update", key, "", out)
	if err != nil {
		return nil, nil, err
	}

	return out, op, nil
}

func (m *Mock) update(cfg *msdriver.Config, key string, fields object, mask []string) (*msdriver.Resource, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.services.Get(key)
	if !ok {
		return nil, notFoundErr(cfg.Project, cfg.Location, cfg.ID)
	}

	r = r.Clone()
	if err := applyMask(&r, fields, mask); err != nil {
		return nil, err
	}

	seedString(r.Fields, "tier", defaultTier)
	seedInt(r.Fields, "port", defaultPort)
	refreshEndpoint(r.Fields, key)
	r.UpdateTime = m.opts.Clock.Now().UTC()
	m.services.Set(key, r)

	out := r.Clone()

	return &out, nil
}

// DeleteService removes an unprotected service and returns the completed LRO.
func (m *Mock) DeleteService(_ context.Context, project, location, id string) (*msdriver.Operation, error) {
	m.mu.Lock()

	key := resourceName(project, location, id)

	r, ok := m.services.Get(key)
	if !ok {
		m.mu.Unlock()
		return nil, notFoundErr(project, location, id)
	}

	if string(r.Fields["deletionProtection"]) == jsonTrue {
		m.mu.Unlock()
		return nil, cerrors.New(cerrors.FailedPrecondition, "disable deletionProtection before deleting the service")
	}

	m.services.Delete(key)
	m.mu.Unlock()

	return m.newOp(project, location, "delete", key, "", nil)
}

// GetOperation returns an operation of this service by name, or a NotFound
// error.
func (m *Mock) GetOperation(ctx context.Context, name string) (*msdriver.Operation, error) {
	rec, err := operations.Owned(ctx, m.ops, msdriver.OperationService, name)
	if err != nil {
		return nil, err
	}

	return toOperation(rec), nil
}

// notFoundErr builds the NOT_FOUND error carrying the full resource name, as
// real Dataproc Metastore does for a Get/Patch/Delete of a missing service.
func notFoundErr(project, location, id string) error {
	return cerrors.Newf(cerrors.NotFound, "service %q not found", resourceName(project, location, id))
}
