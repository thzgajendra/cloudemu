package cloudrun_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stackshy/cloudemu/v2"
	"github.com/stackshy/cloudemu/v2/config"
	cerrors "github.com/stackshy/cloudemu/v2/errors"
	"github.com/stackshy/cloudemu/v2/features/inject"
	gcpserver "github.com/stackshy/cloudemu/v2/server/gcp"
)

// TestSDKKnativeReplaceReadsLocationLabel replaces, on a host without a region,
// the service of the location the manifest is labeled with.
func TestSDKKnativeReplaceReadsLocationLabel(t *testing.T) {
	_, url := newRunWithURL(t)
	global := v1Client(t, url).Namespaces

	const (
		ns  = "namespaces/" + project
		svc = ns + "/services/kn"
	)

	for _, region := range []string{"us-central1", "europe-west1"} {
		if _, err := regionalV1Client(t, url, region).Services.Create(ns, knSpec("img:v1")).Do(); err != nil {
			t.Fatal(err)
		}
	}

	spec := knSpec("img:v2")
	spec.Metadata.Labels = map[string]string{"cloud.googleapis.com/location": "europe-west1"}

	if _, err := global.Services.ReplaceService(svc, spec).Do(); err != nil {
		t.Fatal(err)
	}

	for region, want := range map[string]string{"us-central1": "img:v1", "europe-west1": "img:v2"} {
		got, err := regionalV1Client(t, url, region).Services.Get(svc).Do()
		if err != nil || got.Spec.Template.Spec.Containers[0].Image != want {
			t.Errorf("%s = %+v, %v, want image %s", region, got, err, want)
		}
	}
}

// TestSDKGlobalReplaceFindsAServiceWithoutARegion replaces a service and a job
// that were created without a region by manifests labeled with another one.
func TestSDKGlobalReplaceFindsAServiceWithoutARegion(t *testing.T) {
	_, url := newRunWithURL(t)
	global := v1Client(t, url).Namespaces

	const ns = "namespaces/" + project

	label := map[string]string{"cloud.googleapis.com/location": "europe-west1"}

	if _, err := global.Services.Create(ns, knSpec("img:v1")).Do(); err != nil {
		t.Fatal(err)
	}

	spec := knSpec("img:v2")
	spec.Metadata.Labels = label

	got, err := global.Services.ReplaceService(ns+"/services/kn", spec).Do()
	if err != nil || got.Spec.Template.Spec.Containers[0].Image != "img:v2" {
		t.Errorf("replace service = %+v, %v", got, err)
	}

	if _, err = global.Jobs.Create(ns, knJobBody()).Do(); err != nil {
		t.Fatal(err)
	}

	job := knJobBody()
	job.Metadata.Labels = label

	if _, err = global.Jobs.ReplaceJob(ns+"/jobs/jc", job).Do(); err != nil {
		t.Errorf("replace job: %v", err)
	}
}

// TestV2ListKeepsItsOperationName injects a fault by the name the list of
// services always had.
func TestV2ListKeepsItsOperationName(t *testing.T) {
	inj := inject.NewInjector()
	inj.Set(inject.Rule{Operation: "ListServices"}, cerrors.New(cerrors.Throttled, "injected"), inject.Always{})

	cloud := cloudemu.NewGCP(config.WithGCPProjects(project), config.WithInterceptors(inj))
	ts := httptest.NewServer(gcpserver.NewFromProvider(cloud))
	t.Cleanup(ts.Close)

	if code, body := rawCall(t, http.MethodGet, ts.URL+"/v2/"+parent+"/services", ""); code != http.StatusTooManyRequests {
		t.Errorf("list = %d %s, want 429", code, body)
	}
}
