package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"

	"code-pipeline/services/svcerr"
	"gorm.io/datatypes"
)

// ExecutionReportInput 上报请求输入结构
type ExecutionReportInput struct {
	TaskID            string          `json:"task_id"`
	TaskType          string          `json:"task_type"`
	CodeCheckerTaskID string          `json:"code_checker_task_id"`
	RepoURL           string          `json:"repo_url"`
	Branch            string          `json:"branch"`
	CommitID          string          `json:"commit_id"`
	ExecutionSchemeID string          `json:"execution_scheme_id"`
	PipelineID        string          `json:"pipeline_id"`
	Status            string          `json:"status"`
	StartTime         *time.Time      `json:"start_time"`
	EndTime           *time.Time      `json:"end_time"`
	DurationSec       int64           `json:"duration_sec"`
	TriggerType       string          `json:"trigger_type"`
	TriggerUser       string          `json:"trigger_user"`
	BuildDetails      json.RawMessage `json:"build_details"`
	CodeCheckDetails  json.RawMessage `json:"code_check_details"`
	LogContent        string          `json:"log_content"`
	ExternalLogURL    string          `json:"external_log_url"`
}

// ExecutionReportError 表示执行日志上报专用错误（保留 code: 4001/5000 契约）
type ExecutionReportError struct {
	HTTPStatus int
	Code       int
	Message    string
}

func (e *ExecutionReportError) Error() string {
	return e.Message
}

// DashboardStatsResult 封装构建控制中心统计数据
type DashboardStatsResult struct {
	TotalSchemes     int64                         `json:"total_schemes"`
	TotalRepos       int64                         `json:"total_repos"`
	ActiveSchedulers int64                         `json:"active_schedulers"`
	TotalRuns        int64                         `json:"total_runs"`
	FailedRuns       int64                         `json:"failed_runs"`
	SuccessRate      float64                       `json:"success_rate"`
	RunningCount     int64                         `json:"running_count"`
	PendingCount     int64                         `json:"pending_count"`
	BuildCount       int64                         `json:"build_count"`
	CodeCheckCount   int64                         `json:"code_check_count"`
	AvgDurationSec   int64                         `json:"avg_duration_sec"`
	GatePassRate     float64                       `json:"gate_pass_rate"`
	TopFailedRepos   []repositories.FailedRepoStat `json:"top_failed_repos"`
	RecentRuns       []models.ExecutionReport      `json:"recent_runs"`
}

// ExecutionService 封装三方执行日志上报、落盘与控制中心统计服务
type ExecutionService struct {
	mrExecRepo   repositories.MrExecutionRepository
	pipelineRepo repositories.PipelineRepository
	managedRepo  repositories.ManagedRepoRepository
	codeRepo     repositories.CodeRepoRepository
	cfg          *models.Config
}

// NewExecutionService 构造执行报告领域服务
func NewExecutionService(
	mrExecRepo repositories.MrExecutionRepository,
	pipelineRepo repositories.PipelineRepository,
	managedRepo repositories.ManagedRepoRepository,
	codeRepo repositories.CodeRepoRepository,
	cfg *models.Config,
) *ExecutionService {
	return &ExecutionService{
		mrExecRepo:   mrExecRepo,
		pipelineRepo: pipelineRepo,
		managedRepo:  managedRepo,
		codeRepo:     codeRepo,
		cfg:          cfg,
	}
}

// ReportExecutionLog 校验、落盘并 Upsert 执行报告记录
func (s *ExecutionService) ReportExecutionLog(ctx context.Context, rawData []byte, urlPath string) (*models.ExecutionReport, error) {
	var req ExecutionReportInput
	if err := json.Unmarshal(rawData, &req); err != nil {
		return nil, &ExecutionReportError{
			HTTPStatus: 400,
			Code:       4001,
			Message:    fmt.Sprintf("Invalid request body: %v", err),
		}
	}

	if req.TaskType == "" {
		if strings.HasSuffix(urlPath, "/build-log") {
			req.TaskType = "build"
		} else if strings.HasSuffix(urlPath, "/code-check-log") {
			req.TaskType = "code_check"
		} else {
			req.TaskType = "build"
		}
	}

	if req.TaskID == "" {
		return nil, &ExecutionReportError{HTTPStatus: 400, Code: 4001, Message: "Invalid request body: missing required field 'task_id'"}
	}
	if req.RepoURL == "" {
		return nil, &ExecutionReportError{HTTPStatus: 400, Code: 4001, Message: "Invalid request body: missing required field 'repo_url'"}
	}
	if req.Branch == "" {
		return nil, &ExecutionReportError{HTTPStatus: 400, Code: 4001, Message: "Invalid request body: missing required field 'branch'"}
	}
	if req.Status == "" {
		return nil, &ExecutionReportError{HTTPStatus: 400, Code: 4001, Message: "Invalid request body: missing required field 'status'"}
	}

	s.saveExecutionReportToFile(rawData, &req)

	repoName := strings.TrimSuffix(path.Base(req.RepoURL), ".git")

	var buildDetailsJSON datatypes.JSON
	if len(req.BuildDetails) > 0 {
		buildDetailsJSON = datatypes.JSON(req.BuildDetails)
	}
	var codeCheckDetailsJSON datatypes.JSON
	if len(req.CodeCheckDetails) > 0 {
		codeCheckDetailsJSON = datatypes.JSON(req.CodeCheckDetails)
	}

	now := time.Now()
	startTime := req.StartTime
	if startTime == nil {
		startTime = &now
	}

	existing, err := s.mrExecRepo.FindExecutionReportByTaskID(ctx, req.TaskID)
	if err != nil {
		if !errors.Is(err, repositories.ErrNotFound) {
			return nil, &ExecutionReportError{
				HTTPStatus: 500,
				Code:       5000,
				Message:    fmt.Sprintf("Failed to save execution log report: %v", err),
			}
		}
		report := &models.ExecutionReport{
			TaskID:            req.TaskID,
			TaskType:          req.TaskType,
			CodeCheckerTaskID: req.CodeCheckerTaskID,
			RepoURL:           req.RepoURL,
			RepoName:          repoName,
			Branch:            req.Branch,
			CommitID:          req.CommitID,
			ExecutionSchemeID: req.ExecutionSchemeID,
			PipelineID:        req.PipelineID,
			Status:            req.Status,
			StartTime:         startTime,
			EndTime:           req.EndTime,
			DurationSec:       req.DurationSec,
			TriggerType:       req.TriggerType,
			TriggerUser:       req.TriggerUser,
			BuildDetails:      buildDetailsJSON,
			CodeCheckDetails:  codeCheckDetailsJSON,
			LogContent:        req.LogContent,
			ExternalLogURL:    req.ExternalLogURL,
		}
		if createErr := s.mrExecRepo.CreateExecutionReport(ctx, report); createErr != nil {
			return nil, &ExecutionReportError{
				HTTPStatus: 500,
				Code:       5000,
				Message:    fmt.Sprintf("Failed to save execution log report: %v", createErr),
			}
		}
		return report, nil
	}

	updates := map[string]interface{}{
		"task_type":            req.TaskType,
		"code_checker_task_id": req.CodeCheckerTaskID,
		"repo_url":             req.RepoURL,
		"repo_name":            repoName,
		"branch":               req.Branch,
		"commit_id":            req.CommitID,
		"execution_scheme_id":  req.ExecutionSchemeID,
		"pipeline_id":          req.PipelineID,
		"status":               req.Status,
		"duration_sec":         req.DurationSec,
		"trigger_type":         req.TriggerType,
		"trigger_user":         req.TriggerUser,
		"log_content":          req.LogContent,
		"external_log_url":     req.ExternalLogURL,
		"updated_at":           now,
	}
	if req.StartTime != nil {
		updates["start_time"] = req.StartTime
	}
	if req.EndTime != nil {
		updates["end_time"] = req.EndTime
	}
	if len(req.BuildDetails) > 0 {
		updates["build_details"] = buildDetailsJSON
	}
	if len(req.CodeCheckDetails) > 0 {
		updates["code_check_details"] = codeCheckDetailsJSON
	}

	if updErr := s.mrExecRepo.UpdateExecutionReportFields(ctx, existing.ID, updates); updErr != nil {
		return nil, &ExecutionReportError{
			HTTPStatus: 500,
			Code:       5000,
			Message:    fmt.Sprintf("Failed to update execution log report: %v", updErr),
		}
	}
	reloaded, reloadErr := s.mrExecRepo.FindExecutionReportByID(ctx, existing.ID)
	if reloadErr != nil {
		log.Printf("[ExecutionReport] Warning: failed to reload updated report %d: %v", existing.ID, reloadErr)
		return existing, nil
	}
	return reloaded, nil
}

// GetDashboardStats 聚合构建控制中心统计指标
func (s *ExecutionService) GetDashboardStats(ctx context.Context) (*DashboardStatsResult, error) {
	totalSchemes, err := s.pipelineRepo.CountAllSchemes(ctx)
	if err != nil {
		log.Printf("[DashboardStats] Warning: count schemes failed: %v", err)
	}

	totalRepos, err := s.managedRepo.CountAll(ctx)
	if err != nil {
		log.Printf("[DashboardStats] Warning: count managed repos failed: %v", err)
	}
	if totalRepos == 0 {
		if repoCount, cErr := s.codeRepo.CountAll(ctx); cErr == nil {
			totalRepos = repoCount
		}
	}

	activeSchedulers, err := s.pipelineRepo.CountActiveSchedulerSchemes(ctx)
	if err != nil {
		log.Printf("[DashboardStats] Warning: count active schedulers failed: %v", err)
	}

	execData, err := s.mrExecRepo.GetExecutionDashboardData(ctx)
	if err != nil {
		return nil, svcerr.WrapServiceError(500, "Failed to query dashboard stats", err)
	}

	var totalGateChecks, gatePassedCount int64
	for _, r := range execData.CodeCheckReports {
		if r.TaskType != "code_check" && r.CodeCheckerTaskID == "" && (len(r.CodeCheckDetails) == 0 || string(r.CodeCheckDetails) == "null" || string(r.CodeCheckDetails) == "{}") {
			continue
		}
		totalGateChecks++
		isPassed := false
		if len(r.CodeCheckDetails) > 0 && string(r.CodeCheckDetails) != "null" && string(r.CodeCheckDetails) != "{}" {
			var details map[string]interface{}
			if unmarshalErr := json.Unmarshal(r.CodeCheckDetails, &details); unmarshalErr == nil {
				if gs, ok := details["gate_status"].(string); ok && gs != "" {
					gsLower := strings.ToLower(gs)
					if gsLower == "passed" || gsLower == "success" || gsLower == "ok" || gsLower == "pass" || gsLower == "true" {
						isPassed = true
					}
				} else if r.Status == "success" {
					isPassed = true
				}
			} else if r.Status == "success" {
				isPassed = true
			}
		} else if r.Status == "success" {
			isPassed = true
		}
		if isPassed {
			gatePassedCount++
		}
	}

	gatePassRate := 1.0
	if totalGateChecks > 0 {
		gatePassRate = float64(gatePassedCount) / float64(totalGateChecks)
	}

	successRate := 0.0
	if execData.TotalRuns > 0 {
		successRate = float64(execData.SuccessfulRuns) / float64(execData.TotalRuns)
	}

	return &DashboardStatsResult{
		TotalSchemes:     totalSchemes,
		TotalRepos:       totalRepos,
		ActiveSchedulers: activeSchedulers,
		TotalRuns:        execData.TotalRuns,
		FailedRuns:       execData.FailedRuns,
		SuccessRate:      successRate,
		RunningCount:     execData.RunningCount,
		PendingCount:     execData.PendingCount,
		BuildCount:       execData.BuildCount,
		CodeCheckCount:   execData.CodeCheckCount,
		AvgDurationSec:   int64(execData.AvgDuration),
		GatePassRate:     gatePassRate,
		TopFailedRepos:   execData.TopFailedRepos,
		RecentRuns:       execData.RecentRuns,
	}, nil
}

func sanitizeFilename(name string) string {
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.ReplaceAll(name, "\\", "_")
	name = strings.ReplaceAll(name, "..", "_")
	if name == "" {
		return "unknown_task"
	}
	return name
}

func (s *ExecutionService) saveExecutionReportToFile(rawData []byte, req *ExecutionReportInput) {
	baseDir := "logs"
	if s.cfg != nil && strings.TrimSpace(s.cfg.Server.ExecutionLogDir) != "" {
		baseDir = strings.TrimSpace(s.cfg.Server.ExecutionLogDir)
	}
	logDir := filepath.Join(baseDir, "build_logs")
	if err := os.MkdirAll(logDir, 0755); err != nil {
		log.Printf("[ExecutionReport] Failed to create log directory %s: %v", logDir, err)
		return
	}

	var prettyJSON bytes.Buffer
	if err := json.Indent(&prettyJSON, rawData, "", "  "); err != nil {
		prettyJSON.Write(rawData)
	}

	filename := filepath.Join(logDir, fmt.Sprintf("%s.log", sanitizeFilename(req.TaskID)))
	f, err := os.OpenFile(filename, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		log.Printf("[ExecutionReport] Failed to open log file %s: %v", filename, err)
		return
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil {
			log.Printf("[ExecutionReport] Failed to close log file %s: %v", filename, closeErr)
		}
	}()

	timestamp := time.Now().Format("2006-01-02 15:04:05")
	entry := fmt.Sprintf("\n=================== Execution Report [%s] ===================\n"+
		"Report Time : %s\n"+
		"Task ID     : %s\n"+
		"Task Type   : %s\n"+
		"Status      : %s\n"+
		"Repo URL    : %s\n"+
		"Branch      : %s\n"+
		"Commit ID   : %s\n"+
		"------------------- Raw Request Payload (JSON) -------------------\n"+
		"%s\n"+
		"=================================================================\n",
		timestamp, timestamp, req.TaskID, req.TaskType, req.Status, req.RepoURL, req.Branch, req.CommitID, prettyJSON.String())

	if _, writeErr := f.WriteString(entry); writeErr != nil {
		log.Printf("[ExecutionReport] Failed to write log to %s: %v", filename, writeErr)
	}

	summaryLogPath := filepath.Join(baseDir, "execution_reports.log")
	sf, err := os.OpenFile(summaryLogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err == nil {
		defer func() {
			if closeErr := sf.Close(); closeErr != nil {
				log.Printf("[ExecutionReport] Failed to close summary log %s: %v", summaryLogPath, closeErr)
			}
		}()
		summaryEntry := fmt.Sprintf("[%s] TaskID=%s Type=%s Status=%s Repo=%s Branch=%s LogFile=%s\n",
			timestamp, req.TaskID, req.TaskType, req.Status, req.RepoURL, req.Branch, filename)
		if _, writeErr := sf.WriteString(summaryEntry); writeErr != nil {
			log.Printf("[ExecutionReport] Failed to write summary log %s: %v", summaryLogPath, writeErr)
		}
	} else {
		log.Printf("[ExecutionReport] Failed to open summary log %s: %v", summaryLogPath, err)
	}
}
