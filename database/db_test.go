package database

import (
	commonModels "code-common/backend/models"
	"reflect"
	"testing"

	"code-pipeline/models"
)

func TestOwnModels_ExcludesSharedTablesAndReusesDepartment(t *testing.T) {
	if reflect.TypeOf(models.Department{}) != reflect.TypeOf(commonModels.Department{}) {
		t.Fatalf("models.Department must alias commonModels.Department")
	}

	own := OwnModels()
	if len(own) == 0 {
		t.Fatal("OwnModels returned empty slice")
	}
	forbidden := map[reflect.Type]string{
		reflect.TypeOf(&models.User{}):        "User",
		reflect.TypeOf(&models.Department{}):  "Department",
		reflect.TypeOf(&models.Repository{}):  "Repository",
		reflect.TypeOf(&models.SysAuditLog{}): "SysAuditLog",
	}
	for _, m := range own {
		if name, bad := forbidden[reflect.TypeOf(m)]; bad {
			t.Fatalf("OwnModels must not include shared model %s", name)
		}
	}
}
