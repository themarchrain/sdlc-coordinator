package controlplane_test

import (
	"context"
	"testing"
	"time"

	"sdlc-coordinator/internal/controlplane"
	"sdlc-coordinator/internal/store"
	"sdlc-coordinator/internal/store/storetest"
)

func TestControlPlaneMigrateIdempotentOnMySQL(t *testing.T) {
	admin := storetest.RequireMySQL(t)
	db := storetest.OpenDatabase(t, admin, "cp_migrate")
	repository := controlplane.NewRepository(db)
	if err := repository.Migrate(); err != nil {
		t.Fatalf("first migrate: %v", err)
	}
	if err := repository.Migrate(); err != nil {
		t.Fatalf("second migrate must be idempotent on mysql: %v", err)
	}
}

func TestControlPlaneUpgradesRouteVersionsOnMySQL(t *testing.T) {
	ctx := context.Background()
	db := storetest.OpenDatabase(t, storetest.RequireMySQL(t), "cp_route_version")
	if err := db.AutoMigrate(&store.SchemaMigration{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&store.SchemaMigration{Component: "controlplane", Version: 6, AppliedAt: time.Now().UTC()}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE repo_route_index (
		id bigint unsigned NOT NULL AUTO_INCREMENT PRIMARY KEY,
		provider varchar(64) NOT NULL, base_url varchar(255) NOT NULL,
		path_with_namespace varchar(255) NOT NULL, tenant_id bigint unsigned NOT NULL,
		repo_fingerprint varchar(255) NOT NULL DEFAULT '',
		created_at datetime(3) NULL, updated_at datetime(3) NULL,
		UNIQUE KEY idx_repo_route_identity (provider, base_url, path_with_namespace)
	) ENGINE=InnoDB`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO repo_route_index (provider, base_url, path_with_namespace, tenant_id, repo_fingerprint) VALUES (?, ?, ?, ?, ?)",
		"gitlab", "https://gitlab.example.com", "group/repo", 7, "repo").Error; err != nil {
		t.Fatal(err)
	}
	repo := controlplane.NewRepository(db)
	if err := store.MigrateGuarded(ctx, db, "controlplane", repo.Migrate); err != nil {
		t.Fatal(err)
	}
	row, err := repo.GetRepoRouteIndex(ctx, controlplane.RepoRouteIdentity{
		Provider: "gitlab", BaseURL: "https://gitlab.example.com", PathWithNamespace: "group/repo",
	})
	if err != nil || row.Version != 1 || row.TenantID != 7 || row.RepoFingerprint != "repo" {
		t.Fatalf("upgrade did not preserve and version the route: row=%+v err=%v", row, err)
	}
}

// 控制面迁移建立平台 Runner 实例登记：端点全局唯一索引与可选租户归属索引。
func TestControlPlaneMigrateCreatesRunnerInstancesOnMySQL(t *testing.T) {
	admin := storetest.RequireMySQL(t)
	db := storetest.OpenDatabase(t, admin, "cp_migrate_runners")
	repository := controlplane.NewRepository(db)
	if err := store.MigrateGuarded(context.Background(), db, "controlplane", repository.Migrate); err != nil {
		t.Fatalf("migrate controlplane: %v", err)
	}
	if version, err := store.CurrentSchemaVersion(context.Background(), db, "controlplane"); err != nil || version != store.SchemaVersion {
		t.Fatalf("schema version = %d (%v), want %d", version, err, store.SchemaVersion)
	}
	if !db.Migrator().HasTable(&controlplane.RunnerInstance{}) {
		t.Fatal("migration did not create runner_instances")
	}
	if !db.Migrator().HasIndex(&controlplane.RunnerInstance{}, "idx_runner_instances_endpoint") {
		t.Fatal("migration did not create endpoint uniqueness index")
	}
	if !db.Migrator().HasIndex(&controlplane.RunnerInstance{}, "idx_runner_instances_tenant") {
		t.Fatal("migration did not create tenant ownership index")
	}
	if !db.Migrator().HasTable(&controlplane.RunnerPoolCursor{}) {
		t.Fatal("migration did not create runner_pool_cursors")
	}
	if err := db.Exec("INSERT INTO runner_instances (name, endpoint_url, created_at, updated_at) VALUES (?, ?, NOW(6), NOW(6))", "a", "http://runner-a:8081").Error; err != nil {
		t.Fatalf("insert runner instance: %v", err)
	}
	if err := db.Exec("INSERT INTO runner_instances (name, endpoint_url, created_at, updated_at) VALUES (?, ?, NOW(6), NOW(6))", "b", "http://runner-a:8081").Error; err == nil {
		t.Fatal("duplicate normalized endpoint insert must fail on unique index")
	}
}

func TestControlPlaneV3SchemaUpgradesOnMySQL(t *testing.T) {
	admin := storetest.RequireMySQL(t)
	db := storetest.OpenDatabase(t, admin, "cp_migrate_v3")
	if err := db.AutoMigrate(&store.SchemaMigration{}); err != nil {
		t.Fatalf("create migration table: %v", err)
	}
	if err := db.Create(&store.SchemaMigration{Component: "controlplane", Version: 3, AppliedAt: time.Now().UTC()}).Error; err != nil {
		t.Fatalf("seed v3 schema version: %v", err)
	}
	if err := db.Exec("CREATE TABLE login_failures (id bigint unsigned NOT NULL AUTO_INCREMENT, `key` varchar(255) NOT NULL, failed_at datetime(3) NOT NULL, PRIMARY KEY (id), KEY idx_login_failures_key_time (`key`, failed_at), KEY idx_login_failures_failed_at (failed_at)) ENGINE=InnoDB").Error; err != nil {
		t.Fatalf("create v3 login_failures table: %v", err)
	}
	if err := db.Exec("INSERT INTO login_failures (`key`, failed_at) VALUES ('v3-user|192.0.2.20', NOW(6))").Error; err != nil {
		t.Fatalf("seed v3 active failure: %v", err)
	}
	repository := controlplane.NewRepository(db)
	if err := store.MigrateGuarded(context.Background(), db, "controlplane", repository.Migrate); err != nil {
		t.Fatalf("upgrade controlplane schema v3: %v", err)
	}
	if version, err := store.CurrentSchemaVersion(context.Background(), db, "controlplane"); err != nil || version != store.SchemaVersion {
		t.Fatalf("schema version = %d (%v), want %d", version, err, store.SchemaVersion)
	}
	if !db.Migrator().HasColumn(&controlplane.LoginFailure{}, "Pending") {
		t.Fatal("v3 upgrade did not add login_failures.pending")
	}
	if !db.Migrator().HasTable("login_failure_capacity_guards") {
		t.Fatal("v3 upgrade did not create login failure capacity guard table")
	}
	var guards int64
	if err := db.Table("login_failure_capacity_guards").Count(&guards).Error; err != nil {
		t.Fatalf("count capacity guard rows: %v", err)
	}
	if guards != 1 {
		t.Fatalf("capacity guard rows = %d, want 1", guards)
	}
	count, err := repository.CountRecentLoginFailures(context.Background(), "v3-user|192.0.2.20", time.Hour)
	if err != nil || count != 1 {
		t.Fatalf("v3 active failure count = %d (%v), want 1", count, err)
	}
}

func TestLoginFailureReservationUsesMySQLClock(t *testing.T) {
	admin := storetest.RequireMySQL(t)
	db := storetest.OpenDatabase(t, admin, "cp_reservation_clock")
	repository := controlplane.NewRepository(db)
	if err := repository.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	ctx := context.Background()
	ids, err := repository.ReserveLoginFailureSlots(ctx, time.Hour, 1)
	if err != nil {
		t.Fatalf("reserve slot: %v", err)
	}
	var reserved controlplane.LoginFailure
	if err := db.First(&reserved, ids[0]).Error; err != nil {
		t.Fatalf("load reservation: %v", err)
	}
	var databaseNow time.Time
	if err := db.Raw("SELECT NOW(6)").Scan(&databaseNow).Error; err != nil {
		t.Fatalf("read database time: %v", err)
	}
	if delta := reserved.FailedAt.Sub(databaseNow); delta < -5*time.Second || delta > 5*time.Second {
		t.Fatalf("reservation time differs from MySQL clock by %s", delta)
	}
	if err := repository.CompleteLoginFailureReservation(ctx, ids, []string{"clock-user|192.0.2.21"}, time.Now().Add(-24*time.Hour)); err != nil {
		t.Fatalf("complete reservation: %v", err)
	}
	if err := db.First(&reserved, ids[0]).Error; err != nil {
		t.Fatalf("load completed failure: %v", err)
	}
	if err := db.Raw("SELECT NOW(6)").Scan(&databaseNow).Error; err != nil {
		t.Fatalf("read database time after completion: %v", err)
	}
	if delta := reserved.FailedAt.Sub(databaseNow); delta < -5*time.Second || delta > 5*time.Second {
		t.Fatalf("completed failure time followed caller clock instead of MySQL clock: delta %s", delta)
	}
}
