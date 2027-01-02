package metastore_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/api/googleapi"
	metastore "google.golang.org/api/metastore/v1"
	"google.golang.org/api/option"

	"github.com/stackshy/cloudemu/v2"
	gcpserver "github.com/stackshy/cloudemu/v2/server/gcp"
)

func newSDKClient(t *testing.T) (*metastore.APIService, string) {
	t.Helper()

	cloud := cloudemu.NewGCP()
	srv := gcpserver.NewFromProvider(cloud)

	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)

	svc, err := metastore.NewService(context.Background(),
		option.WithEndpoint(ts.URL),
		option.WithoutAuthentication(),
	)
	if err != nil {
		t.Fatalf("metastore.NewService: %v", err)
	}

	return svc, "mock-project"
}

// TestSDKServiceLifecycle drives the full metastore-service lifecycle through the
// real google.golang.org/api/metastore/v1 client: create (LRO), poll, get, list,
// patch, delete. The create leaves port, databaseType, releaseChannel, and tier
// UNSET, and the test asserts the emulator fills the real API defaults and
// reports them (plus the output-only state/endpointUri/artifactGcsUri/uid/
// createTime) stably, the exact behavior a Terraform plan needs to converge,
// since those attributes are computed. The nested telemetryConfig/
// hiveMetastoreConfig blocks are Optional non-Computed in the provider, so they
// are left absent when the client omits them (asserted below). Injecting a
// default there is the one thing that drifts a plan.
func TestSDKServiceLifecycle(t *testing.T) {
	svc, project := newSDKClient(t)
	ctx := context.Background()
	parent := "projects/" + project + "/locations/us-central1"
	name := parent + "/services/ms"

	// A DEVELOPER-tier service leaving every server-defaulted field unset.
	want := &metastore.Service{
		Tier:    "DEVELOPER",
		Network: "projects/" + project + "/global/networks/default",
	}

	op, err := svc.Projects.Locations.Services.Create(parent, want).
		ServiceId("ms").Context(ctx).Do()
	if err != nil {
		t.Fatalf("Services.Create: %v", err)
	}

	if !op.Done {
		t.Fatalf("create operation not done (would hang a Terraform apply)")
	}

	polled, err := svc.Projects.Locations.Operations.Get(op.Name).Context(ctx).Do()
	if err != nil {
		t.Fatalf("Operations.Get: %v", err)
	}

	if !polled.Done {
		t.Fatalf("polled operation not done")
	}

	got, err := svc.Projects.Locations.Services.Get(name).Context(ctx).Do()
	if err != nil {
		t.Fatalf("Services.Get: %v", err)
	}

	if got.Name != name {
		t.Fatalf("name = %q, want %q", got.Name, name)
	}

	// Output-only state seeded ACTIVE so Terraform reconciles clean.
	if got.State != "ACTIVE" {
		t.Fatalf("state = %q, want ACTIVE", got.State)
	}

	// The classic drift point: server-defaulted fields the client omitted must
	// come back filled with the real API defaults, identically on every read.
	if got.Port != 9083 {
		t.Fatalf("port default not filled: %d, want 9083", got.Port)
	}

	if got.DatabaseType != "MYSQL" {
		t.Fatalf("databaseType default not filled: %q, want MYSQL", got.DatabaseType)
	}

	if got.ReleaseChannel != "STABLE" {
		t.Fatalf("releaseChannel default not filled: %q, want STABLE", got.ReleaseChannel)
	}

	// The nested Optional-non-Computed blocks are NOT injected when omitted, so a
	// Terraform plan that declares no such block stays clean.
	if got.TelemetryConfig != nil {
		t.Fatalf("telemetryConfig injected when omitted (would drift a plan): %+v", got.TelemetryConfig)
	}

	if got.HiveMetastoreConfig != nil {
		t.Fatalf("hiveMetastoreConfig injected when omitted (would drift a plan): %+v", got.HiveMetastoreConfig)
	}

	// Deterministic computed identity fields.
	if got.Uid == "" || got.CreateTime == "" || got.UpdateTime == "" {
		t.Fatalf("computed identity fields missing: uid=%q create=%q update=%q", got.Uid, got.CreateTime, got.UpdateTime)
	}

	if !strings.HasPrefix(got.EndpointUri, "thrift://") {
		t.Fatalf("endpointUri not derived: %q", got.EndpointUri)
	}

	if !strings.HasPrefix(got.ArtifactGcsUri, "gs://") || !strings.HasSuffix(got.ArtifactGcsUri, "/hive-metastore") {
		t.Fatalf("artifactGcsUri not derived: %q", got.ArtifactGcsUri)
	}

	// Stable across reads (no Terraform drift).
	second, err := svc.Projects.Locations.Services.Get(name).Do()
	if err != nil {
		t.Fatalf("second Get: %v", err)
	}

	if second.Port != got.Port || second.DatabaseType != got.DatabaseType ||
		second.ReleaseChannel != got.ReleaseChannel || second.State != got.State ||
		second.Uid != got.Uid || second.EndpointUri != got.EndpointUri ||
		second.ArtifactGcsUri != got.ArtifactGcsUri || second.CreateTime != got.CreateTime {
		t.Fatalf("computed fields unstable across reads (drift): %+v vs %+v", got, second)
	}

	// List.
	list, err := svc.Projects.Locations.Services.List(parent).Do()
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	if len(list.Services) != 1 || !strings.HasSuffix(list.Services[0].Name, "/ms") {
		t.Fatalf("list = %+v", list.Services)
	}

	// Patch labels via updateMask -> LRO, applied; tier/network untouched.
	patchOp, err := svc.Projects.Locations.Services.Patch(name, &metastore.Service{
		Labels: map[string]string{"env": "prod"},
	}).UpdateMask("labels").Context(ctx).Do()
	if err != nil {
		t.Fatalf("Services.Patch: %v", err)
	}

	if !patchOp.Done {
		t.Fatalf("patch operation not done")
	}

	updated, err := svc.Projects.Locations.Services.Get(name).Do()
	if err != nil {
		t.Fatalf("Get after patch: %v", err)
	}

	if updated.Labels["env"] != "prod" {
		t.Fatalf("labels after patch = %+v, want env=prod", updated.Labels)
	}

	if updated.Tier != "DEVELOPER" {
		t.Fatalf("tier mutated by masked patch: %q", updated.Tier)
	}

	// The defaulted fields survive an unrelated masked patch, still stable.
	if updated.Port != 9083 || updated.DatabaseType != "MYSQL" || updated.State != "ACTIVE" {
		t.Fatalf("defaulted fields disturbed by patch: port=%d db=%q state=%q", updated.Port, updated.DatabaseType, updated.State)
	}

	delOp, err := svc.Projects.Locations.Services.Delete(name).Context(ctx).Do()
	if err != nil {
		t.Fatalf("Services.Delete: %v", err)
	}

	if !delOp.Done {
		t.Fatalf("delete operation not done")
	}

	if _, err := svc.Projects.Locations.Services.Get(name).Do(); err == nil {
		t.Fatalf("expected 404 after delete")
	}
}

// TestSDKServiceExplicitValuesPreserved verifies a client-supplied value for a
// server-defaulted field is never overwritten by the default (only an absent
// field is filled), and that a rich nested block (hiveMetastoreConfig) round
// trips verbatim with its version preserved.
func TestSDKServiceExplicitValuesPreserved(t *testing.T) {
	svc, project := newSDKClient(t)
	parent := "projects/" + project + "/locations/us-central1"
	name := parent + "/services/custom"

	want := &metastore.Service{
		Tier:           "ENTERPRISE",
		Port:           9084,
		DatabaseType:   "SPANNER",
		ReleaseChannel: "CANARY",
		TelemetryConfig: &metastore.TelemetryConfig{
			LogFormat: "LEGACY",
		},
		HiveMetastoreConfig: &metastore.HiveMetastoreConfig{
			Version:         "3.1.2",
			ConfigOverrides: map[string]string{"hive.metastore.warehouse.dir": "/tmp/warehouse"},
		},
	}

	if _, err := svc.Projects.Locations.Services.Create(parent, want).ServiceId("custom").Do(); err != nil {
		t.Fatalf("Create (explicit values): %v", err)
	}

	got, err := svc.Projects.Locations.Services.Get(name).Do()
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	if got.Port != 9084 || got.DatabaseType != "SPANNER" || got.ReleaseChannel != "CANARY" || got.Tier != "ENTERPRISE" {
		t.Fatalf("explicit values overwritten by defaults: %+v", got)
	}

	if got.TelemetryConfig.LogFormat != "LEGACY" {
		t.Fatalf("explicit logFormat overwritten: %q", got.TelemetryConfig.LogFormat)
	}

	if got.HiveMetastoreConfig.Version != "3.1.2" ||
		got.HiveMetastoreConfig.ConfigOverrides["hive.metastore.warehouse.dir"] != "/tmp/warehouse" {
		t.Fatalf("hiveMetastoreConfig not round-tripped verbatim: %+v", got.HiveMetastoreConfig)
	}

	// endpointUri reflects the caller-supplied port.
	if !strings.HasSuffix(got.EndpointUri, ":9084") {
		t.Fatalf("endpointUri does not reflect explicit port: %q", got.EndpointUri)
	}
}

func TestSDKServiceNotFoundAndDuplicate(t *testing.T) {
	svc, project := newSDKClient(t)
	parent := "projects/" + project + "/locations/us-central1"

	if _, err := svc.Projects.Locations.Services.Get(parent + "/services/ghost").Do(); err == nil {
		t.Fatalf("expected NOT_FOUND")
	}

	c := &metastore.Service{Tier: "DEVELOPER"}

	if _, err := svc.Projects.Locations.Services.Create(parent, c).ServiceId("dup").Do(); err != nil {
		t.Fatalf("first create: %v", err)
	}

	if _, err := svc.Projects.Locations.Services.Create(parent, c).ServiceId("dup").Do(); err == nil {
		t.Fatalf("expected ALREADY_EXISTS on duplicate create")
	}
}

const (
	sdkParent = "projects/mock-project/locations/us-central1"
	sdkName   = sdkParent + "/services/ms"
)

func sdkService(t *testing.T, body *metastore.Service) *metastore.ProjectsLocationsServicesService {
	t.Helper()

	client, _ := newSDKClient(t)
	api := client.Projects.Locations.Services

	if _, err := api.Create(sdkParent, body).ServiceId("ms").Do(); err != nil {
		t.Fatal(err)
	}

	return api
}

func wantStatus(t *testing.T, err error, code int) {
	t.Helper()

	var response *googleapi.Error
	if !errors.As(err, &response) || response.Code != code {
		t.Fatalf("want HTTP %d, got %v", code, err)
	}
}

func TestSDKMaskedPaths(t *testing.T) {
	api := sdkService(t, &metastore.Service{MaintenanceWindow: &metastore.MaintenanceWindow{DayOfWeek: "MONDAY", HourOfDay: 3}})
	before, err := api.Get(sdkName).Do()
	if err != nil {
		t.Fatal(err)
	}

	change := &metastore.Service{MaintenanceWindow: &metastore.MaintenanceWindow{HourOfDay: 5}, DeletionProtection: true}
	mask := "deletion_protection,maintenanceWindow.hourOfDay,state,uid,endpointUri"
	if _, err := api.Patch(sdkName, change).UpdateMask(mask).Do(); err != nil {
		t.Fatal(err)
	}

	got, err := api.Get(sdkName).Do()
	if err != nil {
		t.Fatal(err)
	}

	if !got.DeletionProtection || got.MaintenanceWindow.HourOfDay != 5 || got.MaintenanceWindow.DayOfWeek != "MONDAY" {
		t.Errorf("masked service: %+v, window %+v", got, got.MaintenanceWindow)
	}

	if got.State != "ACTIVE" || got.Uid != before.Uid || got.EndpointUri != before.EndpointUri {
		t.Errorf("lost computed fields: %+v", got)
	}
}

func TestSDKProtection(t *testing.T) {
	api := sdkService(t, &metastore.Service{DeletionProtection: true})
	_, err := api.Delete(sdkName).Do()
	wantStatus(t, err, 400)

	if _, err := api.Get(sdkName).Do(); err != nil {
		t.Fatal(err)
	}
}

func TestSDKListQuery(t *testing.T) {
	api := sdkService(t, &metastore.Service{Port: 9000})
	const other = "projects/mock-project/locations/europe-west1"

	for i, port := range []int64{8000, 10000} {
		if _, err := api.Create(other, &metastore.Service{Port: port}).ServiceId(fmt.Sprintf("ms%d", i)).Do(); err != nil {
			t.Fatal(err)
		}
	}

	list, err := api.List("projects/mock-project/locations/-").Filter("port >= 9000").OrderBy("port desc").Do()
	if err != nil {
		t.Fatal(err)
	}

	if len(list.Services) != 2 || list.Services[0].Port != 10000 || list.Services[1].Name != sdkName {
		t.Fatalf("unexpected services: %+v", list.Services)
	}
}

func TestSDKPageSize(t *testing.T) {
	api := sdkService(t, &metastore.Service{})
	_, err := api.List(sdkParent).PageSize(-1).Do()
	wantStatus(t, err, 400)

	for i := range 500 {
		if _, err := api.Create(sdkParent, &metastore.Service{}).ServiceId(fmt.Sprintf("ms%d", i)).Do(); err != nil {
			t.Fatal(err)
		}
	}

	list, err := api.List(sdkParent).PageSize(1000).Do()
	if err != nil || len(list.Services) != 501 || list.NextPageToken != "" {
		t.Fatalf("page: %v, %v", list, err)
	}
}

func TestSDKInvalidMasks(t *testing.T) {
	api := sdkService(t, &metastore.Service{})
	for _, mask := range []string{"", "unknown", "network"} {
		_, err := api.Patch(sdkName, &metastore.Service{Network: "other"}).UpdateMask(mask).Do()
		wantStatus(t, err, 400)
	}
}

func TestSDKInvalidCreate(t *testing.T) {
	client, _ := newSDKClient(t)
	api := client.Projects.Locations.Services

	for _, id := range []string{"", "a", "1x", "ab-", "bad_id", strings.Repeat("a", 64)} {
		_, err := api.Create(sdkParent, &metastore.Service{Name: sdkName}).ServiceId(id).Do()
		wantStatus(t, err, 400)
	}

	_, err := api.Create(sdkParent, &metastore.Service{Tier: "UNKNOWN"}).ServiceId("ms").Do()
	wantStatus(t, err, 400)

	body := &metastore.Service{NullFields: []string{"Tier", "Port"}}
	api = sdkService(t, body)
	got, err := api.Get(sdkName).Do()
	if err != nil || got.Port != 9083 || got.Tier != "DEVELOPER" {
		t.Fatalf("defaults: %+v, %v", got, err)
	}
}

func TestSDKEndpoints(t *testing.T) {
	api := sdkService(t, &metastore.Service{HiveMetastoreConfig: &metastore.HiveMetastoreConfig{EndpointProtocol: "GRPC"}})
	if _, err := api.Patch(sdkName, &metastore.Service{Port: 9443}).UpdateMask("port").Do(); err != nil {
		t.Fatal(err)
	}

	got, err := api.Get(sdkName).Do()
	if err != nil || !strings.HasPrefix(got.EndpointUri, "https://") || !strings.HasSuffix(got.EndpointUri, ":9443") {
		t.Fatalf("endpoint: %+v, %v", got, err)
	}
}

func TestSDKRetry(t *testing.T) {
	client, _ := newSDKClient(t)
	api := client.Projects.Locations.Services

	for _, id := range []string{"bad", "00000000-0000-0000-0000-000000000000"} {
		_, err := api.Create(sdkParent, &metastore.Service{}).ServiceId("ms").RequestId(id).Do()
		wantStatus(t, err, 400)
	}

	const uuid = "aa111111-1111-4111-8111-111111111111"
	first, err := api.Create(sdkParent, &metastore.Service{}).ServiceId("ms").RequestId(uuid).Do()
	if err != nil {
		t.Fatal(err)
	}

	retry, err := api.Create(sdkParent, &metastore.Service{}).ServiceId("ms").RequestId(strings.ToUpper(uuid)).Do()
	if err != nil || retry.Name != first.Name || !bytes.Equal(first.Response, retry.Response) {
		t.Fatalf("retry: %+v, %v", retry, err)
	}
}

func TestSDKEmptyFields(t *testing.T) {
	client, _ := newSDKClient(t)
	api := client.Projects.Locations.Services
	list, err := api.List(sdkParent).Do()
	if err != nil || list.Services != nil {
		t.Fatalf("empty list: %+v, %v", list, err)
	}

	op, err := api.Create(sdkParent, &metastore.Service{}).ServiceId("ms").Do()
	if err != nil || bytes.Contains(op.Response, []byte("stateMessage")) {
		t.Fatalf("create: %+v, %v", op, err)
	}
}

// TestServiceWireValues covers invalid JSON field types the SDK cannot send
// and omitted keys that decode to identical Go zero values.
func TestServiceWireValues(t *testing.T) {
	srv := gcpserver.NewFromProvider(cloudemu.NewGCP())

	for _, tc := range []struct {
		method, query, body string
		status              int
	}{
		{"GET", "?pageSize=abc", "", 400},
		{"POST", "?serviceId=ms", `{"tier":1.5}`, 400},
		{"POST", "?serviceId=ms", `{"port":"text"}`, 400},
		{"POST", "", `{"name":"projects/mock-project/locations/us-central1/services/ms"}`, 400},
		{"GET", "", "", 200},
	} {
		req := httptest.NewRequest(tc.method, "/v1/"+sdkParent+"/services"+tc.query, strings.NewReader(tc.body))
		req.Host = "metastore.googleapis.com"
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)

		if rec.Code != tc.status || (rec.Code == 200 && strings.TrimSpace(rec.Body.String()) != "{}") {
			t.Errorf("%+v: got %d %s", tc, rec.Code, rec.Body.String())
		}
	}
}

func TestServiceMaskDetails(t *testing.T) {
	srv := gcpserver.NewFromProvider(cloudemu.NewGCP())
	do := func(method, path, body string, want int) string {
		t.Helper()

		req := httptest.NewRequest(method, "/v1/"+sdkParent+"/services"+path, strings.NewReader(body))
		req.Host = "metastore.googleapis.com"
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)

		if rec.Code != want {
			t.Errorf("%s %s %s = %d %s, want %d", method, path, body, rec.Code, rec.Body.String(), want)
		}

		return strings.ReplaceAll(rec.Body.String(), " ", "")
	}

	do("POST", "?serviceId=ms", `{"port":9e3,"labels":{"a_b":"1","c":"2"},
		"networkConfig":{"consumers":[{"subnetwork":"s"}]}}`, 200)
	do("PATCH", "/ms?updateMask=labels.a_b", `{"labels":{"a_b":"3","c":"9"}}`, 200)
	do("PATCH", "/ms?updateMask=networkConfig", `{"networkConfig":{"consumers":[{"subnetwork":"s","endpointUri":"x"}]}}`, 200)
	do("PATCH", "/ms?updateMask=networkConfig", `{"networkConfig":{"consumers":[{"subnetwork":"other"}]}}`, 400)
	do("PATCH", "/ms?updateMask=tier,scheduledBackup.latestBackup.state", `{"tier":"ENTERPRISE"}`, 200)

	got := do("GET", "/ms", "", 200)
	for _, want := range []string{`"port":9000`, `"a_b":"3"`, `"c":"2"`, `"tier":"ENTERPRISE"`} {
		if !strings.Contains(got, want) {
			t.Errorf("service %s has no %s", got, want)
		}
	}

	do("PATCH", "/ms?updateMask=labels.c", `{}`, 200)
	do("PATCH", "/ms?updateMask=labels.", `{}`, 400)
	do("PATCH", "/ms?updateMask=port", `{"port":9000} trailing`, 400)
	do("PATCH", "/ms?updateMask=port", `{"port":9000.5}`, 400)
	do("POST", "?serviceId=twice", `{"releaseChannel":"CANARY","release_channel":"STABLE"}`, 400)
	do("PATCH", "/ms?updateMask=*", `{"labels":{"d":"4"}}`, 200)

	got = do("GET", "/ms", "", 200)
	if !strings.Contains(got, `"tier":"DEVELOPER"`) || !strings.Contains(got, `"labels":{"d":"4"}`) {
		t.Errorf("after a full replacement: %s", got)
	}
}
