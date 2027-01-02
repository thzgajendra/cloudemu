package metastore

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"testing"

	msdriver "github.com/stackshy/cloudemu/v2/services/metastore/driver"
)

// TestConcurrentPatchService patches two fields of one service while a third
// goroutine reads it and scribbles on what it got. A stored value is never
// written in place and a caller only gets copies, so the race detector must
// stay quiet and neither field may lose its last write.
func TestConcurrentPatchService(t *testing.T) {
	const writes = 50

	m, ctx := newMock(t), context.Background()
	patch := func(field string, n int) *msdriver.Config {
		value := fmt.Sprint(n)
		if field == "labels" {
			value = fmt.Sprintf(`{"n":"%d"}`, n)
		}

		return &msdriver.Config{
			Project: "p", Location: "us-central1", ID: "one",
			Fields: map[string]json.RawMessage{field: json.RawMessage(value)},
		}
	}

	if _, _, err := m.CreateService(ctx, patch("port", 0)); err != nil {
		t.Fatalf("CreateService: %v", err)
	}

	var wg sync.WaitGroup

	for _, field := range []string{"port", "labels"} {
		wg.Go(func() {
			for n := range writes {
				r, _, err := m.PatchService(ctx, patch(field, n), []string{field})
				if err != nil {
					t.Errorf("PatchService: %v", err)
					return
				}

				clear(r.Fields)
			}
		})
	}

	wg.Go(func() {
		for range writes {
			r, err := m.GetService(ctx, "p", "us-central1", "one")
			if err != nil {
				t.Errorf("GetService: %v", err)
				return
			}

			clear(r.Fields)
		}
	})

	wg.Wait()

	got, err := m.GetService(ctx, "p", "us-central1", "one")
	if err != nil {
		t.Fatalf("GetService: %v", err)
	}

	last := strconv.Itoa(writes - 1)
	for _, field := range []string{"port", "labels"} {
		if field == "labels" {
			last = fmt.Sprintf(`{"n":"%s"}`, last)
		}

		if string(got.Fields[field]) != last {
			t.Errorf("%s = %s, want %s", field, got.Fields[field], last)
		}
	}
}
