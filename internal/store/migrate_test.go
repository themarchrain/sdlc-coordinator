package store

import "testing"

func TestSchemaVersionCoversMergeTargetSHA(t *testing.T) {
	if SchemaVersion < 17 {
		t.Fatalf("schema version = %d, want at least 17 for merge target sha checkpoint column", SchemaVersion)
	}
}

func TestSchemaVersionCoversRepositoryArtifactRetention(t *testing.T) {
	if SchemaVersion < 18 {
		t.Fatalf("schema version = %d, want at least 18 for repository artifact retention column", SchemaVersion)
	}
}
