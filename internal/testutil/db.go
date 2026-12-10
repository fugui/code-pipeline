package testutil

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"testing"

	"code-common/backend/testdb"
	"code-pipeline/models"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// SetupIsolatedTestDB 创建并迁移独立 PostgreSQL 测试库，供各领域包集成测试复用。
func SetupIsolatedTestDB(t *testing.T, prefix string) *gorm.DB {
	t.Helper()
	db := testdb.SetupIsolatedDB(t, prefix, PipelineModels()...)
	if db == nil {
		t.Fatal("isolated test db must not be nil")
	}
	return db
}

// LoadTestConfig 从仓库根目录加载 config.yaml 或 config.yaml.example，并在测试结束时恢复全局 AppConfig。
func LoadTestConfig(t *testing.T) *models.Config {
	t.Helper()
	oldCfg := models.AppConfig
	t.Cleanup(func() { models.AppConfig = oldCfg })

	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("failed to resolve caller path for LoadTestConfig")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(currentFile), "..", ".."))
	primary := filepath.Join(repoRoot, "config.yaml")
	fallback := filepath.Join(repoRoot, "config.yaml.example")
	if err := models.LoadConfig(primary); err != nil {
		if fallbackErr := models.LoadConfig(fallback); fallbackErr != nil {
			t.Fatalf("failed to load test config (%s / %s): %v / %v", primary, fallback, err, fallbackErr)
		}
	}
	cfg := models.AppConfig
	return &cfg
}

// PerformJSONRequest 向 Gin 路由发起测试 HTTP 请求并返回响应记录器。
func PerformJSONRequest(r *gin.Engine, method, path, token string, body []byte) *httptest.ResponseRecorder {
	var bodyReader *bytes.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	} else {
		bodyReader = bytes.NewReader([]byte{})
	}
	req, _ := http.NewRequest(method, path, bodyReader)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}
