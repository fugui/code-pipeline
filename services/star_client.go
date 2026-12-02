package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"

	"code-pipeline/models"
	"code-pipeline/utils"
)

// StarQueryRequest Star smartSheet 查询请求体
type StarQueryRequest struct {
	Filters       map[string]interface{} `json:"filters"`
	SearchForm    map[string]interface{} `json:"searchForm"`
	ApplicationID string                 `json:"applicationId"`
	BusinessID    string                 `json:"businessId"`
	BizIsolation  string                 `json:"bizIsolation"`
	IsTreeConvert bool                   `json:"isTreeConvert"`
	TableDefineID string                 `json:"tableDefineId"`
}

// StarCommitterData Star smartSheet 返回的单条 Committer 记录
type StarCommitterData struct {
	Name        string `json:"name"`
	Account     string `json:"account"`
	AppointTime string `json:"appointTime"`
	Role        string `json:"role"`
	Type        string `json:"type"`
	Status      string `json:"status"`
	ID          int    `json:"id"`
}

// StarPageVO Star smartSheet 分页信息
type StarPageVO struct {
	TotalRows  int `json:"totalRows"`
	CurPage    int `json:"curPage"`
	PageSize   int `json:"pageSize"`
	TotalPages int `json:"totalPages"`
}

// StarQueryData Star smartSheet 响应 data 部分
type StarQueryData struct {
	PageVO *StarPageVO         `json:"pageVO"`
	Result []StarCommitterData `json:"result"`
}

// StarQueryResponse Star smartSheet 查询响应顶层结构
type StarQueryResponse struct {
	Code int           `json:"code"`
	Data StarQueryData `json:"data"`
}

// QueryStarCommitterList 查询单页 Star smartSheet Committer 列表
func QueryStarCommitterList(ctx context.Context, pageNumber, pageSize int, contextHeaders map[string]string) (*StarQueryResponse, error) {
	cfg := models.AppConfig.StarSmartSheet

	apiURL := strings.ReplaceAll(cfg.QueryURL, "{PAGE_SIZE}", strconv.Itoa(pageSize))
	apiURL = strings.ReplaceAll(apiURL, "{PAGE_NUMBER}", strconv.Itoa(pageNumber))

	payload := StarQueryRequest{
		Filters:       map[string]interface{}{},
		SearchForm:    map[string]interface{}{},
		ApplicationID: cfg.ApplicationID,
		BusinessID:    cfg.BusinessID,
		BizIsolation:  "",
		IsTreeConvert: true,
		TableDefineID: cfg.TableDefineID,
	}

	reqHeaders := make(map[string]string)
	for k, v := range contextHeaders {
		reqHeaders[k] = v
	}

	body, err := utils.SendHTTPRequest(ctx, "POST", apiURL, payload, utils.HTTPOptions{
		Headers: reqHeaders,
	}, []int{http.StatusOK}, "QueryStarCommitterList")
	if err != nil {
		return nil, fmt.Errorf("请求 Star smartSheet Committer 列表失败: %w", err)
	}

	var resp StarQueryResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		log.Printf("[QueryStarCommitterList] 反序列化响应失败: %v, Body: %s", err, string(body))
		return nil, fmt.Errorf("解析 Star smartSheet 响应格式失败: %w", err)
	}

	return &resp, nil
}

// FetchAllStarCommitters 分页拉取全量 Committer 数据
func FetchAllStarCommitters(ctx context.Context, contextHeaders map[string]string) ([]StarCommitterData, error) {
	pageSize := models.AppConfig.StarSmartSheet.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}
	var all []StarCommitterData
	page := 1
	for {
		resp, err := QueryStarCommitterList(ctx, page, pageSize, contextHeaders)
		if err != nil {
			return nil, err
		}
		all = append(all, resp.Data.Result...)
		if resp.Data.PageVO == nil || page >= resp.Data.PageVO.TotalPages {
			break
		}
		page++
	}
	return all, nil
}

// ExtractEmployeeDigits 从 Star account 中提取 8 位工号数字
// Star account 格式: 首字母 + 8 位工号 (如 x00017108 → 00017108)
func ExtractEmployeeDigits(account string) string {
	if len(account) < 8 {
		return ""
	}
	return account[len(account)-8:]
}

// SyncResult 同步结果摘要
type SyncResult struct {
	New              int `json:"new"`
	Updated          int `json:"updated"`
	Dismissed        int `json:"dismissed"`
	AutoCreatedUsers int `json:"auto_created_users"`
	TotalSynced      int `json:"total_synced"`
}
