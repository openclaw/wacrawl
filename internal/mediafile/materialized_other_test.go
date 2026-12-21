//go:build !darwin

package mediafile

import "testing"

func TestFileMaterializedOther(t *testing.T) {
	if !Materialized(nil) {
		t.Fatal("non-darwin Materialized should treat every file as materialized")
	}
}
