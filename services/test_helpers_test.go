package services

import (
	"testing"

	"code-common/backend/testdb"
	"code-pipeline/internal/testutil"

	"gorm.io/gorm"
)

func setupIsolatedTestDB(t *testing.T, prefix string) *gorm.DB {
	t.Helper()
	db := testdb.SetupIsolatedDB(t, prefix, testutil.PipelineModels()...)
	if db == nil {
		t.Fatal("isolated test db must not be nil")
	}
	return db
}
