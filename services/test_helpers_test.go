package services

import (
	"testing"

	"code-common/backend/testdb"
	"code-pipeline/database"
	"code-pipeline/internal/testutil"
)

func setupTestDB(t *testing.T) {
	t.Helper()
	oldDB := database.DB
	t.Cleanup(func() { database.DB = oldDB })

	db := testdb.SetupIsolatedDB(t, "services_test", testutil.PipelineModels()...)
	if db != nil {
		database.DB = db
	}
}
