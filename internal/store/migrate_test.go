package store

import "testing"

func TestSchemaVersionCoversMergeTargetSHA(t *testing.T) {
	if SchemaVersion != 17 {
		t.Fatalf("schema version = %d, want 17 for merge target sha checkpoint column", SchemaVersion)
	}
}
