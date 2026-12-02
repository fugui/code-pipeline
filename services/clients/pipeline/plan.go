package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"code-pipeline/models"
	"code-pipeline/utils"
)

// FetchRemoteExecutionPlans 从三方系统获取指定流水线的执行计划（定时任务）原始数据列表
func (c *HTTPClient) FetchRemoteExecutionPlans(ctx context.Context, pipelineBusinessID string, headers map[string]string) ([]models.RemoteExecutionPlan, error) {
	apiURLStr := c.cfg.GetExecutionPlanURL
	if apiURLStr == "" {
		return nil, fmt.Errorf("get_execution_plan_url not configured")
	}

	body, err := c.sendRequest(ctx, "GET", apiURLStr, nil, utils.HTTPOptions{
		Headers:     headers,
		QueryParams: map[string]string{"pipelineId": pipelineBusinessID},
	}, []int{http.StatusOK}, "SyncExecutionPlans")
	if err != nil {
		return nil, err
	}

	var remoteResp struct {
		Entities []models.RemoteExecutionPlan `json:"entities"`
	}

	if err := json.Unmarshal(body, &remoteResp); err != nil {
		log.Printf("[SyncExecutionPlans] Failed to parse JSON: %v, Body: %s", err, string(body))
		return nil, fmt.Errorf("failed to parse remote response JSON: %v", err)
	}

	return remoteResp.Entities, nil
}

// CreateExecutionPlanStep 步骤四：创建每日构建的执行计划
func (c *HTTPClient) CreateExecutionPlanStep(ctx context.Context, pipelineBusinessID string, scheme *models.ExecutionScheme, schemeID string, headers map[string]string) (string, error) {
	log.Printf("[SyncCreateScheme] Enter createExecutionPlanStep: pipelineBusinessID=%s, scheme=%+v, schemeID=%s, headers=%v", pipelineBusinessID, scheme, schemeID, headers)
	apiURLStr := c.cfg.CreateExecutionPlanURL
	if apiURLStr == "" {
		return "", fmt.Errorf("create_execution_plan_url not configured")
	}

	tmpl := c.cfg.CreateExecutionPlanBody
	if tmpl == "" {
		return "", fmt.Errorf("create_execution_plan_body not configured")
	}

	if c.store == nil {
		return "", fmt.Errorf("pipeline store is nil")
	}
	pipelineObj, err := c.store.FindPipelineByID(scheme.LocalPipelineID, false)
	if err != nil || pipelineObj == nil {
		return "", fmt.Errorf("failed to fetch pipeline with ID %d: %w", scheme.LocalPipelineID, err)
	}

	formattedEmpID := c.ResolveOperatorIdentifier(ctx)

	dailyTimeStr := scheme.DailyBuildTime
	if dailyTimeStr == "" {
		dailyTimeStr = utils.GetRandomDailyBuildTime()
	}
	stopTime := dailyTimeStr
	if t, err := time.Parse("15:04", dailyTimeStr); err == nil {
		stopTime = t.Add(2 * time.Hour).Format("15:04")
	} else if t, err := time.Parse("15:04:05", dailyTimeStr); err == nil {
		stopTime = t.Add(2 * time.Hour).Format("15:04")
	}

	payload, err := utils.RenderJSONTemplate(tmpl, map[string]string{
		"NAME":             scheme.Name,
		"PIPELINE_ID":      pipelineBusinessID,
		"SCHEME_ID":        schemeID,
		"DAILY_BUILD_TIME": scheme.DailyBuildTime,
		"STOP_TIME":        stopTime,
		"EMPLOYEE_ID":      formattedEmpID,
		"PIPELINE_NAME":    pipelineObj.Name,
		"SERVICE_ID":       pipelineObj.ServiceID,
		"WORKSPACE_ID":     pipelineObj.WorkspaceID,
	})
	if err != nil {
		return "", fmt.Errorf("failed to render create_execution_plan_body template: %w", err)
	}

	log.Printf("[SyncCreateScheme] Step 4: Creating Execution Plan. URL: %s", apiURLStr)

	body, err := c.sendRequest(ctx, "POST", apiURLStr, payload, utils.HTTPOptions{
		Headers: headers,
	}, []int{http.StatusOK, http.StatusCreated}, "CreateExecutionPlanStep")
	if err != nil {
		return "", err
	}

	var createResp struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal(body, &createResp); err != nil {
		return "", fmt.Errorf("failed to parse create execution plan response JSON: %w, response: %s", err, string(body))
	}
	if createResp.Result != "success" {
		return "", fmt.Errorf("create execution plan failed: expected result='success', got result='%s', response: %s", createResp.Result, string(body))
	}

	var executionPlanID string
	for retry := 0; retry < 3; retry++ {
		if retry > 0 {
			time.Sleep(500 * time.Millisecond)
		}

		entities, err := c.FetchRemoteExecutionPlans(ctx, pipelineBusinessID, headers)
		if err != nil {
			log.Printf("[SyncCreateScheme] Step 4: Failed to fetch remote execution plans (retry %d): %v", retry, err)
			continue
		}

		for _, entity := range entities {
			if entity.ScheduleName == scheme.Name {
				executionPlanID = entity.ID
				break
			}
		}

		if executionPlanID != "" {
			break
		}
	}

	if executionPlanID == "" {
		return "", fmt.Errorf("failed to fetch created execution plan ID for name: %s", scheme.Name)
	}

	return executionPlanID, nil
}

// SyncDeleteExecutionPlanRemote 单独删除三方系统中的执行计划（每日构建）
func (c *HTTPClient) SyncDeleteExecutionPlanRemote(ctx context.Context, planID string, headers map[string]string) error {
	if planID == "" {
		return nil
	}
	apiURLStr := c.cfg.GetExecutionPlanURL
	if apiURLStr == "" {
		return fmt.Errorf("get_execution_plan_url not configured")
	}
	deleteURL := apiURLStr
	if strings.HasSuffix(deleteURL, "/get") {
		deleteURL = deleteURL[:len(deleteURL)-3] + "delete"
	}
	_, err := c.sendRequest(ctx, "DELETE", deleteURL, nil, utils.HTTPOptions{
		Headers: headers,
		QueryParams: map[string]string{
			"scheduleId": planID,
		},
	}, []int{http.StatusOK, http.StatusNoContent, http.StatusAccepted}, "SyncDeleteExecutionPlanRemote")
	if err != nil {
		log.Printf("[SyncDeleteExecutionPlan] Failed to delete execution plan %s: %v\n", planID, err)
		return err
	}
	return nil
}
